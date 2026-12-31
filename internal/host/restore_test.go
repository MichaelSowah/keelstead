// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// restoreFixture offers a newly installed server as the target.
func restoreFixture(t *testing.T, src SiteManager, id string, data []byte) (SiteManager, func(string) (RestorePlan, error)) {
	t.Helper()
	target, _ := newServer(t)
	return target.withRestore(t, src, id, data)
}

func (target SiteManager) withRestore(t *testing.T, src SiteManager, id string, data []byte) (SiteManager, func(string) (RestorePlan, error)) {
	t.Helper()
	target.connect = src.connect
	target.services = func() []Check { return nil }
	path := filepath.Join(t.TempDir(), "restore.tar")
	must(t, os.WriteFile(path, data, 0600))
	key := read(t, src.host.key())
	return target, func(token string) (RestorePlan, error) {
		return target.Restore(t.Context(), id, path, token, bytes.NewReader(key))
	}
}

// A stopped static site comes back without a version, as every other type, and
// the plan says which files must come again.
func TestRestoreOneStoppedStaticSite(t *testing.T) {
	src := newStaticCheckLab(t)
	s, err := src.Create(site.Spec{Type: "static", Domain: "www.example.com", Health: "/"})
	must(t, err)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("home"), 0600))
	c, err := src.Prepare(t.Context(), s.Domain, "static", dir, 0, false)
	must(t, err)
	must(t, src.Activate(t.Context(), s.Domain, c.ID, "public", 0))
	must(t, src.Lifecycle(t.Context(), s.Domain, "stop", 1))
	r, _, data := openBackup(t, src.SiteManager, src.key, s.Domain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	target := newStaticCheckLab(t)
	restore := func(confirm string) (ImportPlan, error) {
		return target.RestoreSite(t.Context(), r.ID, path, "copy.test", confirm, bytes.NewReader(read(t, src.host.key())))
	}
	plan, err := restore("")
	must(t, err)
	if plan.NoFiles != "the same finished files again with keelstead site deploy --dir" {
		t.Fatalf("%q", plan.NoFiles)
	}
	_, err = restore(plan.Confirmation)
	must(t, err)
	back, err := target.recorded("copy.test")
	must(t, err)
	if back.Revision != 0 {
		t.Fatal(back)
	}
	// Files that no version names would only be cleaned up again.
	if _, err = os.Stat(filepath.Join(target.host.publicRoot(), back.ID)); !os.IsNotExist(err) {
		t.Fatal("published files without a version", err)
	}
}

func TestSendAgain(t *testing.T) {
	still := func(origin, name, revision string) site.Site {
		s := site.Site{Spec: site.Spec{Type: "static"}, Revision: 1, Stopped: true}
		s.Active.Static = site.Static{Origin: origin, Name: name, Revision: revision}
		return s
	}
	for want, s := range map[string]site.Site{
		`the finished files of "docs.zip" again with keelstead site deploy --dir`:                  still("zip", "docs.zip", ""),
		"the finished files of commit 1234567 of team/docs again with keelstead site deploy --dir": still("github", "team/docs", "1234567890"),
		"its edited files from the folder static of this archive with keelstead site deploy --dir": still(site.EditedOrigin, "", ""),
		"the same finished files again with keelstead site deploy --dir":                           still("", "", ""),
	} {
		if got := sendAgain(s); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	s := still("zip", "docs.zip", "")
	if s.Stopped = false; sendAgain(s) != "" {
		t.Error("a running site keeps its files")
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
	name := plan.Sites[0].Domain
	cp, e := target.Cutover(ctx, name, "")
	must(t, e)
	if cp.Domain != s.Domain || cp.Confirmation == "" {
		t.Fatal(cp)
	}
	if _, e = target.Cutover(ctx, name, "wrong"); e == nil {
		t.Fatal("accepted stale token")
	}
	failure, cancel := context.WithCancel(ctx)
	defer cancel()
	target.router.(*testRoutes).reject = cancel
	if _, e = target.Cutover(failure, name, cp.Confirmation); e == nil {
		t.Fatal("ignored HTTPS failure")
	}
	kept, e := target.recorded(name)
	must(t, e)
	if !kept.Recovery || kept.Candidate.Open() || kept.Mode != "local" {
		t.Fatal("private rollback failed")
	}
	cp, e = target.Cutover(ctx, name, "")
	must(t, e)
	_, e = target.Cutover(ctx, name, cp.Confirmation)
	must(t, e)
	live, e := target.recorded(s.Domain)
	must(t, e)
	if live.Isolated() || live.ID != s.ID || live.Mode != "public" || live.Revision != 4 {
		t.Fatal("wrong cutover")
	}
	if _, e = target.Cutover(ctx, name, cp.Confirmation); e == nil {
		t.Fatal("replayed cutover")
	}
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
			if kind == "go" {
				must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error { return db.EnableProcess(s, worker()) }))
				must(t, m.UpgradeWorkers(t.Context()))
			}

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
	_, err = src.Create(site.Spec{Domain: "linked.test", Type: "go", Port: 8080, Health: "/"})
	must(t, err)
	_, err = src.ChangeSettings("linked.test", map[string]site.Setting{"MY_HOST": {Link: "DB_HOST", Secret: true}})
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
		env, e := target.environment(db, s, site.Candidate{Config: s.Config})
		if e != nil {
			return e
		}
		if !slices.Contains(env.Values, "APP_ENV=staging") || slices.Contains(env.Values, "MAIL_HOST=external") {
			t.Fatal("live adapter restored")
		}
		// A link stays a link. Without its database the site does not start with
		// half of its variables.
		if s, e = db.Site("linked.test"); e != nil {
			return e
		}
		if settings, e = db.Settings(s, s.Config, read(t, target.host.key())); e != nil {
			return e
		}
		if v := settings["MY_HOST"]; v.Link != "DB_HOST" || v.Value != "" || !v.Secret {
			t.Fatalf("%+v", v)
		}
		if _, e = target.environment(db, s, site.Candidate{Config: s.Config}); e == nil || !strings.Contains(e.Error(), "does not have") {
			t.Fatal(e)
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

func TestRestoreCommittedProxyAfterSourceChanges(t *testing.T) {
	for _, change := range []string{"unchanged", "promoted", "route-only hotfix"} {
		t.Run(change, func(t *testing.T) {
			m, key := backupFixture(t)
			ctx := t.Context()
			upstream := func() string {
				return localUpstream(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
			}
			a, b, c, d := upstream(), upstream(), upstream(), upstream()
			deploy := func(name, url string, n int64) {
				_, err := m.AuthorizeOrigin(ctx, name, url, name == stageTarget)
				must(t, err)
				cand, err := m.Prepare(ctx, name, "proxy", url, n, false)
				must(t, err)
				must(t, m.Activate(ctx, name, cand.ID, "local", n))
			}
			_, err := m.Create(site.Spec{Domain: stageSource, Type: "proxy", Health: "/"})
			must(t, err)
			deploy(stageSource, a, 0)
			base, err := m.CloneBaseline(stageSource, stageTarget, 1, "")
			must(t, err)
			_, err = m.AllocateStaging(ctx, stageSource, stageTarget, base.ID)
			must(t, err)
			deploy(stageTarget, b, 0)
			_, err = m.AuthorizeOrigin(ctx, stageSource, c, false)
			must(t, err)
			req := previewPromotion(t, m, PromotionRequest{Production: stageSource, Stage: stageTarget, StageRevision: 1, Baseline: base.ID, Upstream: c, Version: "review"})
			switch change {
			case "promoted":
				_, err = m.Promote(ctx, req, io.Discard)
				must(t, err)
			case "route-only hotfix":
				deploy(stageSource, d, 1)
				if _, err = m.Promote(ctx, req, io.Discard); err == nil || !strings.Contains(err.Error(), "stale") {
					t.Fatalf("stale review: %v", err)
				}
				if _, err = os.Stat(m.host.backups()); !os.IsNotExist(err) {
					t.Fatal("unexpected backup")
				}
				t.Log("stale promotion blocked before backup")
			}
			_, err = m.Create(site.Spec{Domain: "neighbor.test", Type: "static", Health: "/"})
			must(t, err)
			dir, err := filepath.EvalSymlinks(t.TempDir())
			must(t, err)
			must(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("neighbor"), 0600))
			candidate, err := m.Prepare(ctx, "neighbor.test", "static", dir, 0, false)
			must(t, err)
			must(t, m.Activate(ctx, "neighbor.test", candidate.ID, "local", 0))
			r, _, data := openBackup(t, m, key, "")
			t.Log("verified host archive")
			restored, apply := restoreFixture(t, m, r.ID, data)
			p, err := apply("")
			if err != nil {
				t.Fatal("restore preview", err)
			}
			if len(p.Sites) != 3 {
				t.Fatal("missing site")
			}
			_, err = apply(p.Confirmation)
			must(t, err)
			st, err := restored.recorded(stageTarget)
			must(t, err)
			if st.Active.Origin.URL != b || !st.Isolated() {
				t.Fatal("staging pin changed")
			}
			if change != "unchanged" {
				if _, e := restored.Promote(ctx, req, io.Discard); e == nil {
					t.Fatal("stale promotion accepted after recovery")
				}
			}
			_, err = restored.recorded("neighbor.test")
			must(t, err)
		})
	}
}

type restoreStarts struct {
	*stageDocker
	starts int
}

func (d *restoreStarts) Start(ctx context.Context, s site.Site) error {
	d.starts++
	return d.stageDocker.Start(ctx, s)
}
func TestRestoreStoppedUntilExplicitStart(t *testing.T) {
	m, d, _, key := stagingWithIdentity(t, "go", "go1.26.0")
	must(t, m.Lifecycle(t.Context(), stageSource, "stop", 1))
	r, _, data := openBackup(t, m, key, "")
	observer := &restoreStarts{stageDocker: d}
	m.connect = func() (candidateEngine, error) { return observer, nil }
	target, apply := restoreFixture(t, m, r.ID, data)
	p, err := apply("")
	must(t, err)
	_, err = apply(p.Confirmation)
	must(t, err)
	s, err := target.recorded(stageSource)
	must(t, err)
	must(t, target.Reconcile(t.Context()))
	if !s.Stopped || observer.starts != 0 || !d.stopped {
		t.Fatalf("stopped flag=%t, Docker starts during restore=%d", s.Stopped, observer.starts)
	}

	d.runtime = "go1.25.0"
	if target.Lifecycle(t.Context(), stageSource, "start", 1) == nil || !d.stopped {
		t.Fatal("failed to roll back runtime mismatch")
	}
	d.runtime = "go1.26.0"
	must(t, target.Lifecycle(t.Context(), stageSource, "start", 1))
	if d.stopped || observer.starts != 2 {
		t.Fatal("expected an explicit start")
	}
}

func TestContainerCutover(t *testing.T) {
	ctx := t.Context()
	m, d, _, id := stagingWithIdentity(t, "go", "go1.26.0")
	const domain = "checkout.example.org"
	s, err := m.Create(site.Spec{Domain: domain, Type: "go", Health: "/", Port: 8080})
	must(t, err)
	must(t, m.Authorize(domain, stageRepo))
	c, err := m.Launch(ctx, domain, sourceImage, 0)
	must(t, err)
	must(t, m.Activate(ctx, domain, c.ID, "public", 0))
	r, _, data := openBackup(t, m, id, "")
	target, restore := restoreFixture(t, m, r.ID, data)
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	private := s.ID + ".restore.test"
	if _, err = target.Cutover(ctx, private, ""); err == nil {
		t.Fatal("live copy allowed")
	}
	must(t, target.Lifecycle(ctx, private, "stop", 1))
	preview, err := target.Cutover(ctx, private, "")
	must(t, err)
	if preview.Domain != domain {
		t.Fatal(preview)
	}
	if _, err = target.Cutover(ctx, private, "stale"); err == nil {
		t.Fatal("accepted changed plan")
	}
	_, err = target.Cutover(ctx, private, preview.Confirmation)
	must(t, err)
	live, err := target.recorded(domain)
	must(t, err)
	if live.Recovery || live.Stopped || live.Mode != "public" || live.Active.Image != sourceImage || live.Revision != 2 || d.last.Isolated() || d.last.Domain != domain {
		t.Fatal("wrong production policy")
	}
	must(t, target.Reconcile(ctx))
	if _, err = target.Cutover(ctx, stageTarget, ""); err == nil {
		t.Fatal("staging cutover")
	}
}

func TestSingleSiteRecovery(t *testing.T) {
	ctx := t.Context()
	for _, kind := range []string{"static", "go"} {
		t.Run(kind, func(t *testing.T) {
			src, id := backupFixture(t)
			name := "shop.example.com"
			if kind == "go" {
				m, _, _, identity := stagingWithIdentity(t, "go", "go1.26.0")
				src, id, name = m, identity, stageSource
			} else {
				_, err := src.Create(site.Spec{Type: "static", Domain: name, Health: "/"})
				must(t, err)
				dir, err := filepath.EvalSymlinks(t.TempDir())
				must(t, err)
				must(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("hello"), 0600))
				c, e := src.Prepare(ctx, name, "static", dir, 0, false)
				must(t, e)
				must(t, src.Activate(ctx, name, c.ID, "public", 0))
			}
			r, _, data := openBackup(t, src, id, name)
			target, _ := backupFixture(t)
			target.services = func() []Check { return nil }
			target.connect = src.connect
			_, err := target.Create(site.Spec{Type: "static", Domain: "keep.test", Health: "/"})
			must(t, err)
			path := filepath.Join(t.TempDir(), "site.tar")
			must(t, os.WriteFile(path, data, 0600))
			key := read(t, src.host.key())
			run := func(name, confirm string, key []byte) (ImportPlan, error) {
				return target.RestoreSite(ctx, r.ID, path, name, confirm, bytes.NewReader(key))
			}
			if _, e := run("keep.test", "", key); e == nil {
				t.Fatal("existing site")
			}
			if _, e := run("live.example.org", "", key); e == nil {
				t.Fatal("direct publication")
			}
			if kind == "go" {
				if _, e := run("copy.test", "", make([]byte, 32)); e == nil {
					t.Fatal("wrong key")
				}
			}
			before := read(t, target.host.database())
			plan, e := run("copy.test", "", key)
			must(t, e)
			if _, e = run("different.test", plan.Confirmation, key); e == nil {
				t.Fatal("retargeted plan")
			}
			if !bytes.Equal(before, read(t, target.host.database())) {
				t.Fatal("preview changed inventory")
			}
			original := inventoryUUID(t, target)
			_, e = run("copy.test", plan.Confirmation, key)
			must(t, e)
			if inventoryUUID(t, target) != original {
				t.Fatal("site import changed host inventory identity")
			}
			live, e := target.recorded("copy.test")
			must(t, e)
			if live.ID == r.Scope || !live.Recovery || live.Mode != "local" || live.Revision != 1 {
				t.Fatal(live)
			}
			if kind == "go" {
				must(t, target.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
					settings, e := db.Settings(live, live.Config, read(t, target.host.key()))
					if settings["LIVE_ONLY"].Value != "production-test" {
						t.Fatal("setting lost")
					}
					return e
				}))
			}
			_, e = target.recorded("keep.test")
			must(t, e)
			if _, e = run("copy.test", plan.Confirmation, key); e == nil {
				t.Fatal("replayed")
			}
		})
	}
}
