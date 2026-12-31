// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/management"
)

// A static site has everything that Caddy does for a site: names, certificates,
// another main name, routing settings, protection and the cache policy. New
// versions and going back keep all of it and load nothing. So do its staging
// copy and its backup.
func TestStaticSiteSettings(t *testing.T) {
	x := newStaticCheckLab(t)
	ctx := t.Context()
	x.tools.points = pointsHere
	x.tools.lookup = func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("no answer") }
	s := x.setUp(t, "one.test", twoPages("one"))
	lab := &draftLab{routeLab: &routeLab{testRoutes: x.routes}}
	x.router = lab
	m := x.SiteManager

	// Domains and certificates.
	s = lab.done(t, m, s, management.AddNames, named("serve", "www.one.test"))
	s = lab.done(t, m, s, management.EditNames, named("redirect", "www.one.test"))
	s = lab.done(t, m, s, management.InstallCertificate, entered(t, "one.test", "www.one.test"))
	if len(s.Route.Names) != 1 || s.Route.Names[0].Serves || len(s.Route.Certificates) != 1 || len(lab.files) != 1 {
		t.Fatalf("%+v %v", s.Route, lab.files)
	}
	s = lab.done(t, m, s, management.AutomaticCertificate, management.Selection{All: true})
	p, _, err := m.ManagementDeployment(ctx, s.ID, management.ChangeMainName, named("", "www.one.test"))
	must(t, err)
	if p.Restarts || p.MovesAddress {
		t.Fatalf("%+v", p)
	}
	s = lab.done(t, m, s, management.ChangeMainName, named("", "www.one.test"))
	if s.Domain != "www.one.test" || s.Revision != 2 || x.published(t, s, "index.html") != "one" {
		t.Fatalf("%+v", s)
	}

	// Routing, protection and cache.
	want := fullDocument(lab.state(t, m, s.ID).Document)
	want.HTTPS = true // A login needs it.
	draft, err := save(t, m, s.ID, 0, want)
	must(t, err)
	s = applyDeployment(t, m, s, management.RoutingApply, management.Selection{RoutingDraft: draft.Number})
	s = applyDeployment(t, m, s, management.SaveProtection, traffic(protection(t, m, s.ID), func(t *management.Traffic) {
		t.Basic, t.Names, t.Filter = true, []string{"ann"}, true
	}, siteLogin("ann", "one")))
	now := cached(t, m, s.ID)
	if now.Container {
		t.Fatalf("%+v", now)
	}
	if _, err = reviewCache(t, m, s, caching(now, "1 week", "php artisan cache:clear")); err == nil {
		t.Fatal("a site without a container took a clear command")
	}
	s = applyDeployment(t, m, s, management.SaveCache, caching(now, "1 week", "", "/downloads/"))
	settings := func(where string, id string) {
		t.Helper()
		d := lab.state(t, m, id).Document
		if v := protection(t, m, id).Saved; !v.Basic || !v.Filter || !slices.Equal(v.Names, []string{"ann"}) {
			t.Errorf("%s: %+v", where, v)
		}
		if v := cached(t, m, id).Saved; v.Lifetime != "1 week" || !slices.Equal(v.Excluded, []string{"/downloads/"}) {
			t.Errorf("%s: %+v", where, v)
		}
		if len(d.Rules) != len(want.Rules) || !d.Forward || d.Compression != "gzip" {
			t.Errorf("%s: %+v", where, d)
		}
	}
	settings("saved", s.ID)

	// Versions leave all of it alone.
	loads := lab.reloads
	s = x.deploy(t, s, twoPages("two"))
	must(t, m.Rollback(ctx, s.Domain, 3))
	s = byID(t, m, s.ID)
	if lab.reloads != loads || s.Revision != 4 || x.published(t, s, "index.html") != "one" {
		t.Fatal(lab.reloads-loads, "reloads", s.Revision)
	}
	settings("another version", s.ID)

	st := x.opened(t, x.staged(t, s))
	settings("staging", st.ID)
	if x.published(t, st, "index.html") != "one" {
		t.Fatal("staging has other files")
	}

	r, _, data := openBackup(t, m, x.key, s.Domain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	restore := func(token string) (ImportPlan, error) {
		return m.RestoreSite(ctx, r.ID, path, "copy.test", token, bytes.NewReader(read(t, m.host.key())))
	}
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	restored, err := m.recorded("copy.test")
	must(t, err)
	settings("restored", restored.ID)
	if restored.Active.Static != s.Active.Static || x.published(t, restored, "index.html") != "one" {
		t.Fatalf("%+v", restored.Active)
	}
}

// The Files page shows what visitors get and changes nothing there. Logs has
// the visits, and says why there is no output of an application.
func TestStaticFilesAndLogs(t *testing.T) {
	x := newStaticCheckLab(t)
	ctx := t.Context()
	useFiles(x.setupHost)
	x.disks().base = context.Background()
	t.Cleanup(func() { x.disks().pending.Wait() })
	s := x.setUp(t, "one.test", map[string]string{"dist/index.html": "one", "dist/.well-known/a.txt": "known", "dist/assets/a.js": "x", "package.json": "{}"})
	ask := func(verb string, in management.DiskInput, out any) error {
		t.Helper()
		a, err := x.ManagementDisk(ctx, s.ID, verb, in)
		if err == nil && out != nil {
			raw, e := json.Marshal(a.Value)
			must(t, e)
			err = json.Unmarshal(raw, out)
		}
		return err
	}
	var state management.DiskState
	must(t, ask(management.DiskPlaces, management.DiskInput{}, &state))
	if len(state.Places) != 1 || state.Places[0].Kind != "release" || state.Places[0].Writable || state.Image || state.UploadsOff {
		t.Fatalf("%+v", state)
	}
	var page management.DiskPage
	must(t, ask(management.DiskList, management.DiskInput{ID: state.Places[0].ID}, &page))
	names := map[string]string{}
	for _, i := range page.Items {
		names[i.Name] = i.ID
	}
	if len(names) != 3 || names["index.html"] == "" || names["assets"] == "" || names[".well-known"] == "" {
		t.Fatal(names)
	}
	refusedDisk(t, ask(management.DiskRename, management.DiskInput{ID: names["index.html"], Name: "x"}, nil), "read_only")
	refusedDisk(t, ask(management.DiskTrash, management.DiskInput{IDs: []string{names["index.html"]}}, nil), "read_only")
	refusedDisk(t, ask(management.DiskCreate, management.DiskInput{To: state.Places[0].ID, Name: "x", Kind: "folder"}, nil), "read_only")

	owner, real := logOwner, openJournal
	logOwner = func() (uint32, error) { return uint32(os.Geteuid()), nil }
	openJournal = func(context.Context, time.Time, time.Time, bool) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("")), nil
	}
	t.Cleanup(func() { logOwner, openJournal = owner, real })
	old, _, err := x.ManagementLogs(ctx, s.ID, time.Now().Add(-time.Hour), time.Now(), 100)
	if err != nil || old.Status != "container_only" {
		t.Fatalf("%+v %v", old, err)
	}
	search := func(source string) management.LogRows {
		t.Helper()
		now := time.Now().UTC()
		rows, _, err := x.ManagementLogSearch(ctx, s.ID, management.LogQuery{Source: source, Day: now.Format(time.DateOnly), Lines: 100}, now, now)
		must(t, err)
		return rows
	}
	if got := search(management.ApplicationLogs); got.Status != "container_only" {
		t.Fatalf("%+v", got)
	}
	must(t, os.MkdirAll(x.host.accessLogs(), 0750))
	must(t, os.WriteFile(x.host.accessLogs()+"/keelstead-"+s.ID+".log", []byte(request(time.Now(), "/assets/a.js", 200)), 0640))
	for _, source := range []string{management.AccessLogs, management.AllLogs} {
		if got := search(source); got.Status != "ok" || len(got.Rows) != 1 || got.Rows[0].Status != "200" {
			t.Errorf("%s: %+v", source, got)
		}
	}
}

// What needs something that runs is refused, and says so in words.
func TestStaticSiteRefusals(t *testing.T) {
	x := newStaticCheckLab(t)
	s := x.setUp(t, "one.test", twoPages("one"))
	for op, in := range map[string]management.Selection{
		"restart": {}, "memory": {Memory: 512}, "uploads-enable": {}, "approve-repository": {Repository: stageRepo},
		"database-create": {}, management.SaveCommands: {}, "env-set": {}, management.SaveFolders: {}, management.AddSFTP: {},
	} {
		if _, _, err := x.ManagementDeployment(t.Context(), s.ID, op, in); err == nil || strings.Contains(err.Error(), "runtime error") {
			t.Errorf("%s: %v", op, err)
		}
	}
	if _, _, err := x.ManagementDeployment(t.Context(), s.ID, "runtime", management.Selection{Health: "/up"}); refusedAs(err) != "invalid" {
		t.Error(err)
	}
	if now := byID(t, x.SiteManager, s.ID); now.Active != s.Active || now.Config != s.Config {
		t.Fatalf("%+v", now)
	}
}
