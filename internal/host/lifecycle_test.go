// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

func TestLifecycle(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	var unhealthy atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unhealthy.Load() {
			w.WriteHeader(503)
		}
	}))
	defer srv.Close()
	d := &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}
	r := &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	m := SiteManager{l, func() []Check { return nil }, func() error { return nil }, func() (candidateEngine, error) { return d, nil }, r, false, siteTools{}}
	ctx := t.Context()
	const domain = "live.test"
	const repo = "ghcr.io/team/app"
	image := repo + "@sha256:" + strings.Repeat("a", 64)
	_, err = m.Create(site.Spec{Domain: domain, Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	if m.Lifecycle(ctx, domain, "start", 0) == nil || m.Lifecycle(ctx, domain, "restart", 0) == nil {
		t.Fatal("allowed unregistered release")
	}
	must(t, m.Authorize(domain, repo))
	c, err := m.Launch(ctx, domain, image, 0)
	must(t, err)
	must(t, m.Activate(ctx, domain, c.ID, "local", 0))
	status := func(state, health string, revision int64) site.Site {
		t.Helper()
		s, err := m.Status(domain)
		must(t, err)
		if s.Live.State != state || s.Live.Health != health || s.Revision != revision || s.Active.Image != image {
			t.Fatalf("unexpected status %+v", s)
		}
		return s
	}
	status("running", "healthy", 1)
	unhealthy.Store(true)
	status("running", "unhealthy", 1)
	unhealthy.Store(false)
	d.inspectErr = errors.New("inspect failed")
	status("unknown", "", 1)
	if m.Lifecycle(ctx, domain, "stop", 1) == nil || m.Logs(ctx, domain, 1, false, &bytes.Buffer{}) == nil {
		t.Fatal("ignored failed inspection")
	}
	d.inspectErr = nil
	if m.Lifecycle(ctx, domain, "stop", 2) == nil || d.stopped {
		t.Fatal("ignored stale revision")
	}
	d.stopErr = errors.New("stop interrupted")
	if m.Lifecycle(ctx, domain, "stop", 1) == nil || r.file.Targets[domain] != "" || m.Lifecycle(ctx, domain, "restart", 1) == nil {
		t.Fatal("lost pending stop")
	}
	d.stopErr = nil
	disableDuringRepair(t, m, r.file.File, 1)
	must(t, m.Reconcile(ctx))
	must(t, m.Lifecycle(ctx, domain, "stop", 0))
	if !status("stopped", "", 1).Stopped || m.Lifecycle(ctx, domain, "restart", 0) == nil {
		t.Fatal("ignored stopped state")
	}
	bad, cancel := context.WithCancel(ctx)
	defer cancel()
	r.reject = cancel
	if m.Lifecycle(bad, domain, "start", 1) == nil || !d.stopped || r.file.Targets[domain] != "" {
		t.Fatal("failed start leaked a route")
	}
	must(t, m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
		_, err := db.BeginPower(s, false)
		return err
	}))
	disableDuringRepair(t, m, r.file.File, 1)
	must(t, m.Reconcile(ctx))
	must(t, m.Lifecycle(ctx, domain, "start", 1))
	if status("running", "healthy", 1).Stopped || r.file.Targets[domain] == "" {
		t.Fatal("did not restore site")
	}
	next, err := m.Launch(ctx, domain, image, 1)
	must(t, err)
	var buf bytes.Buffer
	must(t, m.Logs(ctx, domain, 3, false, &buf))
	if buf.String() != c.ID || m.Lifecycle(ctx, domain, "restart", 1) == nil {
		t.Fatal("ignored open candidate or showed its logs")
	}
	must(t, m.Discard(domain, next.ID))
	d.startErr = errors.New("start failed")
	if m.Lifecycle(ctx, domain, "restart", 1) == nil || status("running", "healthy", 1).Active.ID != c.ID {
		t.Fatal("lost live release on failed restart")
	}
	d.startErr = nil
	must(t, m.Lifecycle(ctx, domain, "restart", 0))
	s := status("running", "healthy", 2)
	if s.Active.ID == c.ID || s.Active.ReleaseID != c.ReleaseID {
		t.Fatal("restart must replace instance and keep image")
	}
	if m.Rollback(ctx, domain, 2) == nil {
		t.Fatal("rolled back to identical image")
	}
	must(t, m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
		c, err := db.BeginCandidate(s, image, "", 2)
		if err != nil {
			return err
		}
		if err = db.AdvanceCandidate(&c, "creating", "linux/"+runtime.GOARCH, "verified-id"); err != nil {
			return err
		}
		c.ContainerID = "interrupted"
		return db.AdvanceCandidate(&c, "starting", "", "")
	}))
	must(t, m.Reconcile(ctx))
	s = status("running", "healthy", 2)
	if s.Candidate.Step != "failed" || s.Candidate.Open() {
		t.Fatal("left interrupted candidate")
	}
	buf.Reset()
	must(t, m.Logs(ctx, domain, 1, false, &buf))
	if !strings.Contains(buf.String(), "interrupted") {
		t.Fatal("failure missing from logs")
	}
	must(t, l.inspect())
}

func TestManagementLogs(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	d := &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}
	m := SiteManager{l, func() []Check { return nil }, func() error { return nil }, func() (candidateEngine, error) { return d, nil }, &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}, false, siteTools{}}
	ctx := t.Context()
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	read := func(domain string, limit int) (management.LogPage, time.Time) {
		t.Helper()
		s, err := m.recorded(domain)
		must(t, err)
		page, before, err := m.ManagementLogs(ctx, s.ID, day, day.Add(time.Hour), limit)
		must(t, err)
		return page, before
	}
	_, err = m.Create(site.Spec{Domain: "files.test", Type: "static", Health: "/"})
	must(t, err)
	if page, _ := read("files.test", 10); page.Status != "container_only" || page.Lines == nil || len(page.Lines) != 0 || d.logCall != nil {
		t.Fatalf("%+v", page)
	}
	const domain = "live.test"
	_, err = m.Create(site.Spec{Domain: domain, Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	if page, _ := read(domain, 10); page.Status != "not_deployed" || d.logCall != nil {
		t.Fatalf("%+v", page)
	}
	must(t, m.Authorize(domain, "ghcr.io/team/app"))
	c, err := m.Launch(ctx, domain, "ghcr.io/team/app@sha256:"+strings.Repeat("a", 64), 0)
	must(t, err)
	must(t, m.Activate(ctx, domain, c.ID, "local", 0))
	d.logLines = []engine.LogLine{{Time: day.Add(time.Minute), Text: "booted"}, {Time: day.Add(2 * time.Minute), Stderr: true, Text: "[redacted]"}}
	page, before := read(domain, 10)
	if page.Status != "ok" || page.Truncated || !before.IsZero() || len(page.Lines) != 2 ||
		page.Lines[0] != (management.LogLine{Time: "2026-12-20T00:01:00Z", Stream: "out", Text: "booted"}) || page.Lines[1].Stream != "err" {
		t.Fatalf("%+v", page)
	}
	if !slices.Equal(d.logCall, []any{c.ID, day, day.Add(time.Hour), 10, management.LogBytes}) {
		t.Fatal(d.logCall)
	}
	// Older lines remain; a byte-capped page is flagged.
	d.logMore = true
	if page, before = read(domain, 10); !page.Truncated || !before.Equal(day.Add(time.Minute)) {
		t.Fatalf("%+v %v", page, before)
	}
	if page, _ = read(domain, 2); page.Truncated {
		t.Fatalf("%+v", page)
	}
	d.missing = true
	if page, _ = read(domain, 10); page.Status != "missing" || len(page.Lines) != 0 {
		t.Fatalf("%+v", page)
	}
	if _, _, err = m.ManagementLogs(ctx, uuid.NewString(), day, day.Add(time.Hour), 10); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	s, err := m.recorded(domain)
	must(t, err)
	for _, bad := range [][2]any{{0, day.Add(time.Hour)}, {10001, day.Add(time.Hour)}, {10, day}} {
		if _, _, err = m.ManagementLogs(ctx, s.ID, day, bad[1].(time.Time), bad[0].(int)); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}
