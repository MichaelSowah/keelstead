// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

func TestNodeCandidate(t *testing.T) {
	ctx := t.Context()
	m, key := backupFixture(t)
	m.services = func() []Check { return nil }
	must(t, m.UpgradeWorkers(ctx))
	r, _, _ := openBackup(t, m, key, "")
	_, err := m.UpgradeInventory(ctx, r.ID, nil, acceptUpgrade)
	must(t, err)
	// Only the fixture inserts a Node site. Real registration stays disabled.
	_, err = m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/health", Port: 8080})
	must(t, err)
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	_, err = db.Exec("UPDATE sites SET type='node' WHERE domain=?", stageSource)
	must(t, err)
	must(t, db.Close())
	var unhealthy atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unhealthy.Load() || r.URL.Path != "/health" || r.Host != stageSource {
			w.WriteHeader(503)
		}
	}))
	defer srv.Close()
	d := &stageDocker{testDocker: &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}, runtime: "Node.js v24.24.0"}
	m.connect = func() (candidateEngine, error) { return d, nil }
	reject := func(image string, expected int64) {
		t.Helper()
		if _, err := m.Launch(ctx, stageSource, image, expected); err == nil || d.pulls != 0 {
			t.Fatal("unapproved image or stale revision reached the engine")
		}
	}
	reject(sourceImage, 0)
	must(t, m.Authorize(stageSource, stageRepo))
	reject(stageRepo+":latest", 0)
	reject(strings.Replace(sourceImage, stageRepo, stageRepo+"2", 1), 0)
	reject(sourceImage, 1)
	first, err := m.Launch(ctx, stageSource, sourceImage, 0)
	must(t, err)
	must(t, m.Activate(ctx, stageSource, first.ID, "local", 0))
	routes := m.router.(*testRoutes)
	reloads := routes.reloads
	next := stageRepo + "@sha256:" + strings.Repeat("b", 64)
	for i, cause := range []error{errors.New("unsupported major"), context.DeadlineExceeded, nil} {
		d.runtimeErr = cause
		unhealthy.Store(cause == nil)
		attempt, cancel := context.WithTimeout(ctx, time.Second)
		_, err := m.Launch(attempt, stageSource, next, 1)
		cancel()
		want := "runtime check failed"
		if cause == nil {
			want = "readiness failed"
		}
		if err == nil || !strings.Contains(err.Error(), want) || d.removes != i+1 {
			t.Fatalf("expected %s and cleanup: %v, removes=%d", want, err, d.removes)
		}
		s, err := m.recorded(stageSource)
		must(t, err)
		if s.Active.ID != first.ID || s.Active.Runtime != "Node.js v24.24.0" || s.Revision != 1 || s.Candidate.Step != "failed" || routes.reloads != reloads {
			t.Fatalf("failed launch affected current site: %+v", s)
		}
	}
	unhealthy.Store(false)
	d.runtime = "Node.js v26.15.1"
	c, err := m.Launch(ctx, stageSource, next, 1)
	must(t, err)
	s, err := m.recorded(stageSource)
	must(t, err)
	if c.Runtime != d.runtime || c.Step != "ready" || s.Candidate != c || s.Active.ID != first.ID || s.Revision != 1 {
		t.Fatal("new runtime did not persist on the private candidate")
	}
}
