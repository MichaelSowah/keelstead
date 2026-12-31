// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

func TestDirectLifecycle(t *testing.T) {
	l, o, _ := sandbox(t)
	// macOS temporary directories may include a symlinked /var prefix.
	_, err := initFirst(l, o)
	must(t, err)
	l.sites, err = filepath.EvalSymlinks(l.sites)
	must(t, err)
	r := &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	m := SiteManager{host: l, supported: func() error { return nil }, router: r}
	ctx := t.Context()
	const domain = "web.test"
	spec := site.Spec{Domain: domain, Type: "static", Health: "/", SPA: true}
	s, err := m.Create(spec)
	must(t, err)
	if m.Authorize(domain, "ghcr.io/test/service") == nil || m.Lifecycle(ctx, domain, "stop", 0) == nil {
		t.Fatal("accepted container operation")
	}
	if _, err = m.CreateDatabase(ctx, domain, site.DatabaseChoice{Name: "app"}); err == nil {
		t.Fatal("accepted database")
	}
	if _, err = m.ChangeSettings(domain, map[string]site.Setting{"A": {Value: "B"}}); err == nil {
		t.Fatal("accepted settings")
	}
	src, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	stage := func(version string, rev int64) site.Candidate {
		must(t, os.WriteFile(src+"/index.html", []byte(version), 0600))
		c, e := m.Prepare(ctx, domain, "static", src, rev, false)
		must(t, e)
		duplicate, e := m.Prepare(ctx, domain, "static", src, rev, false)
		must(t, e)
		if c != duplicate {
			t.Fatal("changed candidate on retry")
		}
		return c
	}
	a := stage("first", 0)
	must(t, m.Activate(ctx, domain, a.ID, "local", 0))
	before := r.file
	b := stage("second", 1)
	baseline, err := m.CloneBaseline(domain, "STAGE.test.", 1, "")
	must(t, err)
	if baseline.Target != "stage.test" || baseline.Digest != a.Digest || baseline.DeploymentID != a.ID || !equal(r.file, before) {
		t.Fatal("clone used a private candidate or changed routing")
	}
	interrupted, cancel := context.WithCancel(ctx)
	defer cancel()
	r.reject = cancel
	r.failRestore = true
	if m.Activate(interrupted, domain, b.ID, "local", 1) == nil {
		t.Fatal("accepted failed HTTPS check")
	}
	if _, err = m.CloneBaseline(domain, "stage.test", 0, baseline.ID); err == nil {
		t.Fatal("checked baseline during interrupted switch")
	}
	r.failRestore = false
	must(t, m.Reconcile(ctx))
	if !equal(r.file, before) {
		t.Fatal("failed to restore startup file")
	}
	again, err := m.CloneBaseline(domain, "stage.test", 0, baseline.ID)
	must(t, err)
	if again != baseline {
		t.Fatal("failed switch changed baseline")
	}
	r.reloads = 0
	must(t, m.Activate(ctx, domain, b.ID, "local", 1))
	must(t, m.Rollback(ctx, domain, 2))
	if r.reloads != 0 {
		t.Fatal("static update or rollback reloaded", r.reloads)
	}
	if _, err = m.CloneBaseline(domain, "stage.test", 0, baseline.ID); err == nil {
		t.Fatal("rollback to the same digest revived a stale baseline")
	}
	s, err = m.Status(domain)
	must(t, err)
	if s.Revision != 3 || s.Active.Digest != a.Digest || s.Live.Health != "healthy" {
		t.Fatal(s)
	}
	path, err := static.Directory(l.publicRoot(), s.ID, b.Digest)
	must(t, err)
	must(t, os.Remove(path+"/public/index.html"))
	if m.Rollback(ctx, domain, 3) == nil {
		t.Fatal("incomplete rollback target accepted")
	}
	c := stage("third", 3)
	must(t, m.Discard(domain, c.ID))
	s, err = m.Status(domain)
	must(t, err)
	must(t, m.Delete(ctx, domain, Confirmation(s)))
	if string(r.file.File) != routing.Bootstrap {
		t.Fatal("route survived retirement")
	}
	_, err = static.Verify(ctx, l.publicRoot(), s.ID, a.Digest, "")
	must(t, err)
	proxy, err := m.Create(site.Spec{Domain: domain, Type: "proxy", Health: "/"})
	must(t, err)
	if proxy.ID == s.ID {
		t.Fatal("reused archived identity")
	}
	const url = "http://127.0.0.1:15000"
	if _, err = m.Prepare(ctx, domain, "proxy", url, 0, true); err == nil {
		t.Fatal("unapproved proxy")
	}
	_, err = m.AuthorizeOrigin(ctx, domain, url, false)
	must(t, err)
	c, err = m.Prepare(ctx, domain, "proxy", url, 0, true)
	must(t, err)
	if c.ID != "" || c.Digest == "" {
		t.Fatal(c)
	}
}

// Leave only the durable evidence available after an interrupted deploy.
// Reopen SQLite for each reconcile and rollback.
func TestDirectSwitchJournal(t *testing.T) {
	for _, kind := range []string{"static", "proxy"} {
		for _, phase := range []string{"before marker", "after marker", "committed"} {
			t.Run(kind+"/"+phase, func(t *testing.T) {
				m, _ := backupFixture(t)
				ctx := t.Context()
				const name = "journal.test"
				_, err := m.Create(site.Spec{Domain: name, Type: kind, Health: "/"})
				must(t, err)
				prepare := func(body string, rev int64) site.Candidate {
					src, err := filepath.EvalSymlinks(t.TempDir())
					must(t, err)
					if kind == "static" {
						must(t, os.WriteFile(src+"/index.html", []byte(body), 0600))
					} else {
						src = localUpstream(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) }))
						_, err = m.AuthorizeOrigin(ctx, name, src, false)
						must(t, err)
					}
					c, err := m.Prepare(ctx, name, kind, src, rev, false)
					must(t, err)
					return c
				}
				first := prepare("one", 0)
				must(t, m.Activate(ctx, name, first.ID, "local", 0))
				second := prepare("two", 1)
				routes := m.router.(*testRoutes)
				must(t, m.writeSite(name, func(db *inventory.Store, s site.Site) error {
					before, after, _, e := configs(db, s, "local")
					if e != nil {
						return e
					}
					pending, e := db.BeginRoute(s, "local", "site.activate")
					if e != nil || phase == "before marker" {
						return e
					}
					if e = routes.Install(ctx, before, after, false); e != nil {
						return e
					}
					if phase == "committed" {
						return db.CommitRoute(pending)
					}
					return nil
				}))
				must(t, m.Reconcile(ctx))
				must(t, m.Reconcile(ctx))
				s, err := m.recorded(name)
				must(t, err)
				routes.reloads = 0
				if phase != "committed" {
					if s.Active.ID != first.ID || s.Revision != 1 {
						t.Fatal("lost committed route")
					}
					must(t, m.Activate(ctx, name, second.ID, "local", 1))
				} else if s.Active.ID != second.ID || s.Revision != 2 {
					t.Fatal("reverted a committed deployment")
				}
				must(t, m.Rollback(ctx, name, 2))
				s, err = m.recorded(name)
				must(t, err)
				if s.Active.Digest != first.Digest || routes.file.Targets[name] != first.Digest+"-3.live" || routes.reloads != 0 {
					t.Fatal("rollback failed after reconciliation")
				}
			})
		}
	}
}
