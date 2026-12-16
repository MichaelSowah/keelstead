// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

func restoreFixture(t *testing.T, src SiteManager, id string, data []byte) (SiteManager, func(string) (RestorePlan, error)) {
	t.Helper()
	target, _ := backupFixture(t)
	target.connect = src.connect
	target.services = func() []Check { return nil }
	path := filepath.Join(t.TempDir(), "restore.tar")
	must(t, os.WriteFile(path, data, 0600))
	key := read(t, src.host.key())
	return target, func(token string) (RestorePlan, error) {
		return target.Restore(t.Context(), id, path, token, bytes.NewReader(key))
	}
}

func TestFreshStaticRestore(t *testing.T) {
	src, identity := backupFixture(t)
	ctx := t.Context()
	s, err := src.Create(site.Spec{Type: "static", Domain: "www.example.com", Health: "/", SPA: true})
	must(t, err)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	for i, index := range []string{"first", "second"} {
		must(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte(index), 0600))
		c, e := src.Prepare(ctx, s.Domain, "static", dir, int64(i), false)
		must(t, e)
		must(t, src.Activate(ctx, s.Domain, c.ID, "public", int64(i)))
	}
	r, _, data := openBackup(t, src, identity, "")
	target, try := restoreFixture(t, src, r.ID, data)
	pristine := read(t, target.host.database())
	plan, err := try("")
	must(t, err)
	if plan.Source == plan.Target || len(plan.Sites) != 1 || plan.Sites[0].Mode != "local" || !plan.Sites[0].Recovery || plan.Sites[0].Domain != s.ID+".restore.test" {
		t.Fatal("wrong restore identity")
	}
	if _, err = try("stale"); err == nil || !bytes.Equal(pristine, read(t, target.host.database())) {
		t.Fatal("unexpected preview writes")
	}
	_, err = try(plan.Confirmation)
	must(t, err)
	must(t, target.host.inspect())
	failed, again := restoreFixture(t, src, r.ID, data)
	preview, err := again("")
	must(t, err)
	failed.router.(*testRoutes).file.File = []byte("external edit")
	if _, err = again(preview.Confirmation); err == nil {
		t.Fatal("overwrote unmanaged routes")
	}
	if _, err = failed.Create(site.Spec{Domain: "other.test", Type: "static", Health: "/"}); err == nil {
		t.Fatal("write after partial restore")
	}
	if _, err = again(preview.Confirmation); err == nil {
		t.Fatal("replayed incomplete restore")
	}
	must(t, target.Rollback(ctx, plan.Sites[0].Domain, 2))
	if _, err = try(plan.Confirmation); err == nil {
		t.Fatal("overwrote existing inventory")
	}
	if _, err = src.recorded(s.Domain); err != nil {
		t.Fatal("source changed")
	}
}

func TestFreshContainerRestore(t *testing.T) {
	for _, kind := range []string{"go", "docker", "php"} {
		t.Run(kind, func(t *testing.T) {
			runtime := map[string]string{"go": "go1.26.0", "php": "FrankenPHP v1.0.0 PHP 8.5.1 extensions Core,json,pdo_pgsql"}[kind]
			m, d, _, identity := stagingWithIdentity(t, kind, runtime)
			s, err := m.recorded(stageSource)
			must(t, err)
			must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error { return db.EnableProcess(s, schedulerProcess()) }))
			receipt, _, data := openBackup(t, m, identity, "")
			previouslyPulled := d.pulls
			target, run := restoreFixture(t, m, receipt.ID, data)
			plan, err := run("")
			must(t, err)
			if d.pulls != previouslyPulled {
				t.Fatal("preview attempted to access the registry")
			}
			before := d.creates
			d.imageID = "replacement-local-id"
			_, err = run(plan.Confirmation)
			must(t, err)
			recovered, err := target.recorded(stageSource)
			must(t, err)
			if !recovered.Isolated() || recovered.ServerID == s.ServerID || recovered.Active.ImageID != d.imageID || recovered.Active.Image != sourceImage || d.creates != before+1 || !slices.Contains(d.env.Values, "SCHEDULER_ENABLED=false") {
				t.Fatal("private restore failed")
			}
			if err = target.SetProcess(t.Context(), stageSource, schedulerProcess()); err == nil {
				t.Fatal("started production scheduler in recovery")
			}
			must(t, target.Reconcile(t.Context()))
			// A new recovery set must use the replacement identity.
			next, err := target.Backup(t.Context(), "", "test")
			must(t, err)
			if next.ServerID != recovered.ServerID || next.Scope != "host" {
				t.Fatal("backup used stale server identity")
			}
		})
	}
}

func TestRestoreKeyAndIsolation(t *testing.T) {
	src, id := backupFixture(t)
	_, err := src.Create(site.Spec{Domain: "sample.test", Type: "go", Port: 8080, Health: "/"})
	must(t, err)
	_, err = src.ChangeSettings("sample.test", map[string]site.Setting{"TEST": {Value: "private-fixture", Secret: true}, "APP_ENV": {Value: "production"}, "MAIL_HOST": {Value: "external"}})
	must(t, err)
	r, _, data := openBackup(t, src, id, "")
	target, run := restoreFixture(t, src, r.ID, data)
	path := filepath.Join(t.TempDir(), "private.tar")
	must(t, os.WriteFile(path, data, 0600))
	if _, err = target.Restore(context.Background(), r.ID, path, "", bytes.NewReader(read(t, target.host.key()))); err == nil {
		t.Fatal("accepted target key for source")
	}
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	must(t, target.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.Site("sample.test")
		if e != nil {
			return e
		}
		settings, e := db.Settings(s, s.Config, read(t, target.host.key()))
		if e != nil {
			return e
		}
		if settings["TEST"].Value != "private-fixture" || settings["APP_ENV"].Value != "production" {
			t.Fatal("lost source records")
		}
		env, e := target.environment(db, s, s.Config)
		if e != nil {
			return e
		}
		if !slices.Contains(env.Values, "APP_ENV=staging") || slices.Contains(env.Values, "MAIL_HOST=external") {
			t.Fatal("live adapter restored")
		}
		return nil
	}))
	for _, bad := range [][]byte{data[:len(data)-10], append(bytes.Clone(data), 0)} {
		_, fn := restoreFixture(t, src, r.ID, bad)
		if _, err = fn(""); err == nil {
			t.Fatal("damaged recovery set accepted")
		}
	}
	siteOnly, _, payload := openBackup(t, src, id, "sample.test")
	_, fn := restoreFixture(t, src, siteOnly.ID, payload)
	if _, err = fn(""); err == nil {
		t.Fatal("accepted site archive as host backup")
	}
}

func TestFreshProxyRestore(t *testing.T) {
	src, id := backupFixture(t)
	ctx := t.Context()
	var ready atomic.Bool
	var isolated atomic.Bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ready.Load() {
			w.WriteHeader(503)
			return
		}
		if r.Header.Get("X-Keelstead-Environment") == "staging" && r.Header.Get("X-Keelstead-Integrations") == "disabled" {
			isolated.Store(true)
		}
	})
	url := localUpstream(t, handler)
	ready.Store(true)
	const name = "proxy.test"
	_, err := src.Create(site.Spec{Domain: name, Type: "proxy", Health: "/"})
	must(t, err)
	_, err = src.AuthorizeOrigin(ctx, name, url, false)
	must(t, err)
	c, err := src.Prepare(ctx, name, "proxy", url, 0, false)
	must(t, err)
	must(t, src.Activate(ctx, name, c.ID, "local", 0))
	r, _, data := openBackup(t, src, id, "")
	_, restore := restoreFixture(t, src, r.ID, data)
	ready.Store(false)
	if _, err = restore(""); err == nil {
		t.Fatal("accepted offline upstream")
	}
	ready.Store(true)
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	if !isolated.Load() {
		t.Fatal("missing recovery headers")
	}
}

type restoreRouter struct {
	*testRoutes
	steps []routing.Config
}

func (r *restoreRouter) Install(ctx context.Context, from, to routing.Config, recovering bool) error {
	r.steps = append(r.steps, to)
	return r.testRoutes.Install(ctx, from, to, recovering)
}

func TestFreshRoutesPrepareOneBackendPerSwitch(t *testing.T) {
	initial, err := routing.Render(nil)
	must(t, err)
	final := routing.Config{File: []byte("local sites"), Targets: map[string]string{"a.test": "13001-1.live", "b.test": "13002-1.live"}}
	routes := &restoreRouter{testRoutes: &testRoutes{file: initial}}
	m := SiteManager{router: routes}
	undo, err := m.restoreRoutes(t.Context(), initial, final)
	must(t, err)
	must(t, undo(t.Context()))
	if len(routes.steps) != 6 {
		t.Fatal("expected individual backend changes and one reload each way")
	}
	for i, n := range []int{1, 2, 2, 2, 1, 0} {
		step := routes.steps[i]
		if len(step.Targets) != n || i == 2 && !equal(step, final) || i != 2 && !bytes.Equal(step.File, initial.File) {
			t.Fatalf("unexpected step %d: %+v", i, step)
		}
	}
	if !equal(routes.file, initial) {
		t.Fatal("bootstrap not restored")
	}
}
