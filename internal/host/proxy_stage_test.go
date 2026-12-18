// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// Use only bound local test servers in the proxy port range.
func testUpstream(t *testing.T, hits *atomic.Int32, status *atomic.Int32, staging bool) string {
	t.Helper()
	return localUpstream(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if (r.Header.Get("X-Keelstead-Environment") == "staging") != staging || (r.Header.Get("X-Keelstead-Integrations") == "disabled") != staging {
			t.Error("unexpected integration markers")
		}
		if r.URL.Path != "/ready" {
			w.WriteHeader(404)
			return
		}
		w.WriteHeader(int(status.Load()))
	}))
}

func localUpstream(t *testing.T, handler http.Handler) string {
	t.Helper()
	for port := 17000; port <= 19999; port++ {
		l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			continue
		}
		server := httptest.NewUnstartedServer(handler)
		server.Listener.Close()
		server.Listener = l
		server.Start()
		t.Cleanup(server.Close)
		return server.URL
	}
	t.Fatal("no free local fixture port")
	return ""
}

func TestProxyStaging(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	routes := &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	m := SiteManager{host: l, supported: func() error { return nil }, router: routes}
	ctx := t.Context()
	const source = "api.example.org"
	const target = "preview.test"
	_, err = m.Create(site.Spec{Domain: source, Type: "proxy", Health: "/ready"})
	must(t, err)
	var liveHits, stageHits, status atomic.Int32
	status.Store(200)
	live := testUpstream(t, &liveHits, &status, false)
	a := testUpstream(t, &stageHits, &status, true)
	b := testUpstream(t, &stageHits, &status, true)
	approve := func(domain, url string, test bool) error {
		_, err := m.AuthorizeOrigin(ctx, domain, url, test)
		return err
	}
	deploy := func(domain, url, mode string, rev int64) {
		t.Helper()
		c, e := m.Prepare(ctx, domain, "proxy", url, rev, false)
		must(t, e)
		must(t, m.Activate(ctx, domain, c.ID, mode, rev))
	}
	must(t, approve(source, live, false))
	deploy(source, live, "public", 0)
	baseline, err := m.CloneBaseline(source, target, 1, "")
	must(t, err)
	stage, err := m.AllocateStaging(ctx, source, target, baseline.ID)
	must(t, err)
	if stage.Health != "/ready" || stage.Candidate.ID != "" || stage.Active.Origin.URL != "" {
		t.Fatal("stage inherited live route")
	}
	before := routes.file
	liveCount := liveHits.Load()
	if approve(source, a, true) == nil || approve(target, a, false) == nil || approve(target, live, true) == nil {
		t.Fatal("wrong upstream approval")
	}
	if _, e := m.Prepare(ctx, target, "proxy", live, 0, false); e == nil {
		t.Fatal("inherited upstream")
	}
	must(t, approve(target, a, true))
	must(t, approve(target, a, true))
	if approve(source, a, false) == nil {
		t.Fatal("production reused test service")
	}
	if _, e := m.Prepare(ctx, target, "proxy", a, 0, true); e != nil || stageHits.Load() != 0 {
		t.Fatal("dry run contacted service", e)
	}
	status.Store(503)
	if _, e := m.Prepare(ctx, target, "proxy", a, 0, false); e == nil {
		t.Fatal("unhealthy service")
	}
	status.Store(200)
	c, err := m.Prepare(ctx, target, "proxy", a, 0, false)
	must(t, err)
	if m.Activate(ctx, target, c.ID, "public", 0) == nil {
		t.Fatal("public stage")
	}
	status.Store(503)
	if m.Activate(ctx, target, c.ID, "local", 0) == nil || !equal(before, routes.file) {
		t.Fatal("switched to a failed service")
	}
	status.Store(200)
	must(t, m.Activate(ctx, target, c.ID, "local", 0))
	must(t, approve(target, b, true))
	routes.reloads = 0
	deploy(target, b, "local", 1)
	must(t, m.Rollback(ctx, target, 2))
	if routes.reloads != 0 {
		t.Fatal("proxy update or rollback reloaded", routes.reloads)
	}
	st, err := m.Status(target)
	must(t, err)
	if st.Active.Origin.URL != a || st.Mode != "local" || st.Revision != 3 || liveHits.Load() != liveCount {
		t.Fatal("unexpected rollback or production request")
	}
	if !strings.Contains(string(routes.file.File), "https://preview.test:8443") || routes.file.Targets[target] != st.Active.Digest+"-3.live" {
		t.Fatal("wrong stage target")
	}
	c, err = m.Prepare(ctx, target, "proxy", b, 3, false)
	must(t, err)
	deploy(source, live, "public", 1)
	before = routes.file
	if m.Activate(ctx, target, c.ID, "local", 3) == nil || !equal(before, routes.file) {
		t.Fatal("accepted stale stage")
	}
	must(t, m.Discard(target, c.ID))
	st, err = m.Status(target)
	must(t, err)
	must(t, m.Delete(ctx, target, Confirmation(st)))
	must(t, approve(source, a, false))
}

func TestProxyStageAddressIsolation(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }}
	src, err := m.Create(site.Spec{Domain: "origin.example.org", Type: "proxy", Health: "/"})
	must(t, err)
	// Synthetic pins only. No network requests in this test.
	live := site.Origin{URL: "https://live.example.org", Address: "11.22.33.44:443"}
	must(t, m.writeSite(src.Domain, func(db *inventory.Store, prod site.Site) error {
		must(t, db.ApproveOrigin(prod, live))
		_, e := db.StageArtifact(prod, site.Candidate{Origin: live, Digest: live.Digest("/")})
		must(t, e)
		prod, e = db.Site(prod.Domain)
		must(t, e)
		p, e := db.BeginRoute(prod, "public", "site.activate")
		must(t, e)
		must(t, db.CommitRoute(p))
		must(t, db.FinishRoute(p.ID, true))
		prod, e = db.Site(prod.Domain)
		must(t, e)
		b, e := db.CloneBaseline(prod, "stage.test", 1, "")
		must(t, e)
		st, e := db.AllocateStaging(prod, b.Target, b.ID)
		must(t, e)
		updated := site.Origin{URL: live.URL, Address: "11.22.33.45:443"}
		must(t, db.ApproveOrigin(prod, updated))
		for _, bad := range []site.Origin{
			{URL: "https://alias.example.org", Address: live.Address},
			{URL: "https://alias.example.org", Address: updated.Address},
			{URL: live.URL, Address: "11.22.33.46:443"},
			{URL: "https://" + prod.Domain, Address: "11.22.33.46:443"},
		} {
			if db.ApproveOrigin(st, bad) == nil {
				t.Fatal("accepted shared endpoint", bad)
			}
		}
		test := site.Origin{URL: "https://fixture.example.org", Address: "11.22.33.46:443"}
		must(t, db.ApproveOrigin(st, test))
		if db.ApproveOrigin(prod, site.Origin{URL: live.URL, Address: test.Address}) == nil {
			t.Fatal("rebound production to staging")
		}
		return nil
	}))
	if _, err = m.Create(site.Spec{Domain: "fixture.example.org", Type: "static", Health: "/"}); err == nil {
		t.Fatal("registered stage target as managed site")
	}
}
