// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

func TestCIScopeAndLostReply(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := initFirst(l, o)
	must(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	d := &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}
	r := &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	m := SiteManager{l, func() []Check { return nil }, func() error { return nil }, func() (candidateEngine, error) { return d, nil }, r, false, siteTools{}}
	const domain = "ci.test"
	const repo = "ghcr.io/demo/api"
	spec := site.Spec{Domain: domain, Type: "go", Port: 8080, Health: "/health"}
	_, err = m.Create(spec)
	must(t, err)
	if _, err = m.BindCI(domain, "local", "actor"); err == nil {
		t.Fatal("unapproved site")
	}
	must(t, m.Authorize(domain, repo))
	g, err := m.BindCI(domain, "local", "actor")
	must(t, err)
	must(t, m.writeSite(domain, func(db *inventory.Store, prod site.Site) error {
		sibling, e := db.RegisterStaging(prod, "ci-stage.test")
		if e != nil {
			return e
		}
		return db.Authorize(sibling, repo)
	}))
	other := g
	other.Domain = "ci-stage.test"
	if _, err = m.CIStatus(other); err == nil {
		t.Fatal("grant reached sibling environment")
	}
	image := repo + "@sha256:" + strings.Repeat("a", 64)
	ctx := t.Context()
	for _, disconnect := range []int{0, 1, 2} {
		gate, e := waitLock(ctx, l.data)
		must(t, e)
		checks := 0
		wait := WithWaitReporter(ctx, func(reason string) error {
			if reason != "" {
				must(t, gate.Close())
			} else {
				checks++
			}
			if checks == disconnect {
				return context.Canceled
			}
			return nil
		})
		_, e = m.DeployCI(wait, g, image, 0)
		gate.Close()
		if !errors.Is(e, context.Canceled) || d.pulls != 0 {
			t.Fatal(disconnect, e, d.pulls)
		}
		history, e := m.CIHistory(domain)
		must(t, e)
		if len(history) != 0 {
			t.Fatal("deployment intent after disconnect", history)
		}
		ticketsAt(t, l.data, 0)
	}

	reject := func(grant Grant, img string, n int64) {
		t.Helper()
		before := d.pulls
		if _, e := m.DeployCI(ctx, grant, img, n); e == nil || d.pulls != before {
			t.Fatal("unexpected deployment")
		}
	}
	reject(g, "ghcr.io/demo/other"+strings.TrimPrefix(image, repo), 0)
	reject(g, repo+":latest", 0)
	reject(g, image, 1)
	bad := g
	bad.Mode = "public"
	reject(bad, image, 0)
	result, err := m.DeployCI(ctx, g, image, 0)
	must(t, err)
	if result.Revision != 1 || result.Job == "" || result.Image != image {
		t.Fatal(result)
	}
	after, err := m.CIStatus(g)
	must(t, err)
	// The address tells the workflow that it has the key of this site.
	if result != after || after.Domain != domain {
		t.Fatal("readback after lost acknowledgement", after)
	}
	reject(g, image, 0)
	entries, err := m.CIHistory(domain)
	must(t, err)
	if len(entries) != 1 || entries[0].Revision != 1 || entries[0].Job != result.Job || entries[0].Actor != "actor" || entries[0].Switch != "complete" {
		t.Fatal(entries)
	}
	c, err := m.Launch(ctx, domain, image, 1)
	must(t, err)
	reject(g, image, 1)
	must(t, m.Discard(domain, c.ID))
	s, err := m.Status(domain)
	must(t, err)
	must(t, m.Delete(ctx, domain, Confirmation(s)))
	_, err = m.Create(spec)
	must(t, err)
	must(t, m.Authorize(domain, repo))
	reject(g, image, 0)
	if _, err = m.CIStatus(g); err == nil {
		t.Fatal("inherited CI identity")
	}
}
