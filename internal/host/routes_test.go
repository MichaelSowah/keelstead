// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

type testRoutes struct {
	file        routing.Config
	checks      int
	reloads     int
	reject      context.CancelFunc
	failRestore bool
	down        bool
}

func (r *testRoutes) Install(ctx context.Context, from, to routing.Config, recovering bool) error {
	if recovering && r.failRestore {
		return errors.New("restore interrupted")
	}
	if !equal(r.file, from) && !(recovering && equal(r.file, to)) {
		return errors.New("unexpected config")
	}
	if !bytes.Equal(from.File, to.File) {
		r.reloads++
	}
	r.file = to
	return nil
}
func (r *testRoutes) Verify(ctx context.Context, s site.Site) error {
	if r.reject != nil {
		r.reject()
		r.reject = nil
		return errors.New("wrong revision")
	}
	if r.down && s.Domain == "demo.test" {
		return errors.New("backend unavailable")
	}
	return nil
}

func TestActivationRecoveryAndRollback(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	d := &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}
	routes := &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	m := SiteManager{l, func() []Check { return nil }, func() error { return nil }, func() (candidateEngine, error) { return d, nil }, routes, false, siteTools{}}
	const domain = "demo.test"
	const repo = "ghcr.io/team/demo"
	a := repo + "@sha256:" + strings.Repeat("a", 64)
	b := repo + "@sha256:" + strings.Repeat("b", 64)
	ctx := t.Context()
	_, err = m.Create(site.Spec{Domain: domain, Type: "docker", Health: "/", Port: 8080})
	must(t, err)
	must(t, m.Authorize(domain, repo))
	c, err := m.Launch(ctx, domain, a, 0)
	must(t, err)
	if m.Activate(ctx, domain, c.ID, "public", 0) == nil || m.Activate(ctx, domain, "stale", "local", 0) == nil {
		t.Fatal("ignored target guard")
	}
	must(t, m.Activate(ctx, domain, c.ID, "local", 0))
	first := routes.file
	if m.Discard(domain, c.ID) == nil || m.Rollback(ctx, domain, 1) == nil {
		t.Fatal("discarded live or rolled back first release")
	}
	check := func(rev int64, image string) {
		t.Helper()
		s, err := m.Status(domain)
		must(t, err)
		if s.Active.Image != image || s.Revision != rev || s.Mode != "local" {
			t.Fatalf("unexpected active state: %+v", s)
		}
		list, err := m.List()
		must(t, err)
		if len(list) != 1 || list[0] != s {
			t.Fatal("status and list disagree")
		}
	}
	check(1, a)
	next, err := m.Launch(ctx, domain, b, 1)
	must(t, err)
	if m.Activate(ctx, domain, next.ID, "local", 0) == nil {
		t.Fatal("ignored stale revision")
	}
	for _, interrupt := range []bool{false, true} {
		bad, cancel := context.WithCancel(ctx)
		routes.down = true
		routes.reject = cancel
		routes.failRestore = interrupt
		err = m.Activate(bad, domain, next.ID, "local", 1)
		cancel()
		if err == nil {
			t.Fatal("verification failure ignored")
		}
		if interrupt {
			if m.Discard(domain, next.ID) == nil {
				t.Fatal("allowed removal during uncertain switch")
			}
			routes.failRestore = false
			must(t, m.Reconcile(ctx))
		}
		check(1, a)
		if !equal(first, routes.file) || d.removes != 0 {
			t.Fatal("failed switch affected original release")
		}
	}
	routes.down = false
	d.removeErr = errors.New("interrupted drain")
	if m.Activate(ctx, domain, next.ID, "local", 1) == nil {
		t.Fatal("missed interrupted drain")
	}
	check(2, b)
	routes.down = true
	d.removeErr = nil
	must(t, m.Reconcile(ctx))
	must(t, m.Reconcile(ctx))
	routes.down = false
	if m.Rollback(ctx, domain, 1) == nil {
		t.Fatal("stale rollback accepted")
	}
	d.imageID = "different-store"
	must(t, m.Rollback(ctx, domain, 2))
	check(3, a)
	s, err := m.Status(domain)
	must(t, err)
	must(t, m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		old, _, e := db.Deployment(s, 1)
		if e != nil {
			return e
		}
		if old.ImageID != c.ImageID || s.Active.ImageID != "different-store" {
			t.Fatal("local image identity leaked between deployments")
		}
		return nil
	}))
	if s.Active.ID == c.ID || s.Active.ReleaseID != c.ReleaseID || s.Candidate.Open() {
		t.Fatal("rollback did not reuse release in new instance")
	}
	must(t, l.inspect())
}

func equal(a, b routing.Config) bool {
	return bytes.Equal(a.File, b.File) && maps.Equal(a.Targets, b.Targets)
}

func TestFailedRepairLeavesNeighborWritable(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	d := &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}
	routes := &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	m := SiteManager{l, func() []Check { return nil }, func() error { return nil }, func() (candidateEngine, error) { return d, nil }, routes, false, siteTools{}}
	const domain = "demo.test"
	const repo = "ghcr.io/team/demo"
	a := repo + "@sha256:" + strings.Repeat("a", 64)
	b := repo + "@sha256:" + strings.Repeat("b", 64)
	ctx := t.Context()
	_, err = m.Create(site.Spec{Domain: domain, Type: "docker", Health: "/", Port: 8080})
	must(t, err)
	must(t, m.Authorize(domain, repo))
	c, err := m.Launch(ctx, domain, a, 0)
	must(t, err)
	if m.Activate(ctx, domain, c.ID, "public", 0) == nil || m.Activate(ctx, domain, "stale", "local", 0) == nil {
		t.Fatal("ignored target guard")
	}
	must(t, m.Activate(ctx, domain, c.ID, "local", 0))
	_, err = m.Create(site.Spec{Domain: "other.test", Type: "docker", Health: "/", Port: 8080})
	must(t, err)
	must(t, m.Authorize("other.test", repo))
	neighbor, err := m.Launch(ctx, "other.test", a, 0)
	must(t, err)
	must(t, m.Activate(ctx, "other.test", neighbor.ID, "local", 0))
	first := routes.file
	routes.down = true
	next, err := m.Launch(ctx, domain, b, 1)
	must(t, err)
	attempt, cancel := context.WithCancel(ctx)
	defer cancel()
	routes.reject = cancel
	if m.Activate(attempt, domain, next.ID, "local", 1) == nil || !equal(first, routes.file) {
		t.Fatal("unexpected activation or wrong target")
	}
	replacement, err := m.Launch(ctx, "other.test", b, 1)
	must(t, err)
	must(t, m.Activate(ctx, "other.test", replacement.ID, "local", 1))
	must(t, m.Reconcile(ctx))
	must(t, m.Reconcile(ctx))
	routes.down = false
	must(t, m.Activate(ctx, domain, next.ID, "local", 1))
}

func (r *testRoutes) Check(_ context.Context, expected routing.Config, _ site.Site) error {
	r.checks++
	if !equal(expected, r.file) {
		return errors.New("unexpected route")
	}
	return nil
}

func (r *testRoutes) Restore(ctx context.Context, from, to routing.Config, s site.Site) error {
	if err := r.Install(ctx, from, to, true); err != nil {
		return err
	}
	if bytes.Equal(from.File, to.File) {
		return r.Confirm(ctx, to, s)
	}
	return r.Check(ctx, to, s)
}

func (r *testRoutes) Confirm(ctx context.Context, expected routing.Config, s site.Site) error {
	if err := r.Check(ctx, expected, s); err != nil {
		return err
	}
	r.reloads++
	return nil
}

// Exit the helper without deferred cleanup at each durable switch boundary.
// A file stands in for Caddy's active target across the process boundary.
func TestAbruptRouteInterruption(t *testing.T) {
	if os.Getenv("KEELSTEAD_ROUTE_CHILD") == "1" {
		var dirs [5]string
		must(t, json.Unmarshal([]byte(os.Getenv("KEELSTEAD_ROUTE_DIRS")), &dirs))
		l := layout{dirs[0], dirs[1], dirs[2], dirs[3], dirs[4]}
		m := SiteManager{host: l, supported: func() error { return nil }}
		must(t, m.writeSite("demo.test", func(db *inventory.Store, s site.Site) error {
			p, e := db.BeginRoute(s, "local", "site.activate")
			if e != nil {
				return e
			}
			_, after, _, e := configs(db, s, p.Mode)
			if e != nil {
				return e
			}
			b, e := json.Marshal(after)
			if e != nil {
				return e
			}
			if e = os.WriteFile(l.data+"/target", b, 0600); e != nil {
				return e
			}
			if os.Getenv("KEELSTEAD_ROUTE_STEP") == "draining" {
				if e = db.CommitRoute(p); e != nil {
					return e
				}
			}
			os.Exit(77)
			return nil
		}))
		t.Fatal("child did not exit")
	}
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	d := &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}
	r := &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	m := SiteManager{l, func() []Check { return nil }, func() error { return nil }, func() (candidateEngine, error) { return d, nil }, r, false, siteTools{}}
	const repo = "ghcr.io/example/demo"
	const domain = "demo.test"
	_, err = m.Create(site.Spec{Domain: domain, Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	must(t, m.Authorize(domain, repo))
	ctx := t.Context()
	first, err := m.Launch(ctx, domain, repo+"@sha256:"+strings.Repeat("a", 64), 0)
	must(t, err)
	must(t, m.Activate(ctx, domain, first.ID, "local", 0))
	old := r.file
	_, err = m.Launch(ctx, domain, repo+"@sha256:"+strings.Repeat("b", 64), 1)
	must(t, err)
	r.down = true
	dirs, err := json.Marshal([]string{l.config, l.data, l.logs, l.run, l.sites})
	must(t, err)
	for i, step := range []string{"switching", "draining"} {
		child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAbruptRouteInterruption$")
		child.Env = append(os.Environ(), "KEELSTEAD_ROUTE_CHILD=1", "KEELSTEAD_ROUTE_DIRS="+string(dirs), "KEELSTEAD_ROUTE_STEP="+step)
		out, e := child.CombinedOutput()
		if child.ProcessState == nil || child.ProcessState.ExitCode() != 77 {
			t.Fatalf("helper: %v %s", e, out)
		}
		var observed routing.Config
		must(t, json.Unmarshal(read(t, l.data+"/target"), &observed))
		if equal(old, observed) {
			t.Fatal("target did not switch")
		}
		r.file = observed
		disableDuringRepair(t, m, r.file.File, 1-i)
		must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			pending, e := db.PendingRoute()
			if e != nil {
				return e
			}
			if pending.Step != step {
				t.Fatal(pending.Step)
			}
			return nil
		}))
		must(t, m.Reconcile(ctx))
		must(t, m.Reconcile(ctx))
		s, e := m.recorded(domain)
		must(t, e)
		if s.Revision != int64(i+1) || d.removes != i || equal(r.file, old) != (i == 0) {
			t.Fatal("wrong recovery at", step)
		}
	}
}
