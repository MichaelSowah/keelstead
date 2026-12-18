// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

func TestStaticStageIsPrivateAndIndependent(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	l.sites, err = filepath.EvalSymlinks(l.sites)
	must(t, err)
	routes := &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	m := SiteManager{host: l, supported: func() error { return nil }, router: routes}
	ctx := t.Context()
	const source = "prod.test"
	const target = "staging.test"
	prod, err := m.Create(site.Spec{Domain: source, Type: "static", Health: "/", SPA: true})
	must(t, err)
	src, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	publish := func(domain, body string, rev int64) site.Candidate {
		must(t, os.WriteFile(filepath.Join(src, "index.html"), []byte(body), 0600))
		c, err := m.Prepare(ctx, domain, "static", src, rev, false)
		must(t, err)
		must(t, m.Activate(ctx, domain, c.ID, "local", rev))
		return c
	}
	live := publish(source, "production", 0)
	before := routes.file
	if _, err = m.CloneBaseline(source, "public.example.com", 1, ""); err == nil {
		t.Fatal("accepted public staging name")
	}
	b, err := m.CloneBaseline(source, target, 1, "")
	must(t, err)
	// Force an interrupted copy. The binding survives without an exposed route.
	dir, err := static.Directory(l.publicRoot(), prod.ID, live.Digest)
	must(t, err)
	original := filepath.Join(dir, "public", "index.html")
	must(t, os.Rename(original, original+".moved"))
	if _, err = m.AllocateStaging(ctx, source, target, b.ID); err == nil {
		t.Fatal("copied damaged source")
	}
	empty, err := m.Status(target)
	must(t, err)
	if empty.Revision != 0 || empty.Candidate.ID != "" || !equal(before, routes.file) {
		t.Fatal("published damaged source")
	}
	must(t, os.Rename(original+".moved", original))
	st, err := m.AllocateStaging(ctx, source, target, b.ID)
	must(t, err)
	retry, err := m.AllocateStaging(ctx, source, target, b.ID)
	must(t, err)
	if st.ID != empty.ID || retry.Candidate.ID != st.Candidate.ID || !st.Candidate.Open() || st.Candidate.Digest != live.Digest || !equal(before, routes.file) {
		t.Fatal(st)
	}
	copied, err := static.Directory(l.publicRoot(), st.ID, live.Digest)
	must(t, err)
	a, err := os.Stat(original)
	must(t, err)
	z, err := os.Stat(filepath.Join(copied, "public", "index.html"))
	must(t, err)
	if os.SameFile(a, z) {
		t.Fatal("shared file")
	}
	if m.Activate(ctx, target, st.Candidate.ID, "public", 0) == nil {
		t.Fatal("exposed stage")
	}
	must(t, m.Activate(ctx, target, st.Candidate.ID, "local", 0))
	edited := publish(target, "stage only", 1)
	p, err := m.Status(source)
	must(t, err)
	if p.Revision != 1 || p.Active.Digest != live.Digest {
		t.Fatal("changed production")
	}
	st, err = m.AllocateStaging(ctx, source, target, b.ID)
	must(t, err)
	if st.Active.Digest != edited.Digest || st.Revision != 2 {
		t.Fatal("retry overwrote stage")
	}
	if m.Delete(ctx, source, Confirmation(p)) == nil {
		t.Fatal("orphaned stage")
	}
	publish(source, "hotfix", 1)
	if _, err = m.CloneBaseline(source, target, 0, b.ID); err == nil {
		t.Fatal("ignored hotfix")
	}
	must(t, m.Delete(ctx, target, Confirmation(st)))
	p, err = m.Status(source)
	must(t, err)
	if p.Revision != 2 || p.Live.Health != "healthy" {
		t.Fatal(p)
	}
}
