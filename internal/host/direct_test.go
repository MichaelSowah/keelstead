// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

func TestDirectLifecycle(t *testing.T) {
	l, o, _ := sandbox(t)
	// macOS temporary directories may include a symlinked /var prefix.
	_, err := l.initialize(o, testMount)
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
	if _, err = m.Database(ctx, domain, "app", true); err == nil {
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
	must(t, m.Activate(ctx, domain, b.ID, "local", 1))
	must(t, m.Rollback(ctx, domain, 2))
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
	_, err = static.Verify(ctx, l.publicRoot(), s.ID, a.Digest)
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
