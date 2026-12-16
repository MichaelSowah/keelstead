// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package host

import (
	"bytes"
	"context"
	"os"
	"runtime"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// TestDockerPrivateFailure is opt-in. It uses a temporary host inventory,
// but pulls and starts a real application through the local Docker socket.
func TestDockerPrivateFailure(t *testing.T) {
	if os.Getenv("KEELSTEAD_TEST_DOCKER") != "1" || runtime.GOARCH != "amd64" {
		t.Skip("requires an explicitly selected Ubuntu AMD64 Docker test host")
	}
	const repo = "docker.io/nginx/nginx-unprivileged"
	const image = repo + "@sha256:71d2ce6de87c7c4ead9f956db54d6002bf9eb4c60041ad49e4dc7c6fc659a2bc"
	const domain = "failed-readiness.keelstead.test"
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	m := Sites()
	m.host = l
	_, err = m.Create(site.Spec{Domain: domain, Type: "docker", Port: 8080, Health: "/keelstead-intentionally-missing"})
	must(t, err)
	must(t, m.Authorize(domain, repo))
	_, launchErr := m.Launch(t.Context(), domain, image, 0)
	item, err := m.Status(domain)
	must(t, err)
	if item.Candidate.Open() {
		must(t, m.Discard(domain, item.Candidate.ID))
	}
	c := item.Candidate
	if launchErr == nil || c.Failure != "readiness failed" || c.Step != "failed" || c.ContainerID == "" || item.Revision != 0 {
		t.Fatalf("expected failed readiness and cleanup, step=%s err=%v", c.Step, launchErr)
	}
	t.Logf("Rejected %s and removed candidate %s", launchErr, c.ID)
}

// Exercise a real failed replacement without publishing the fixture. Only
// the route installer is simulated. The candidate probes a known 404.
func TestDockerReplacementFailure(t *testing.T) {
	if os.Getenv("KEELSTEAD_TEST_DOCKER") != "1" || runtime.GOARCH != "amd64" {
		t.Skip("requires disposable Docker host")
	}
	const repo = "docker.io/nginx/nginx-unprivileged"
	const first = repo + "@sha256:71d2ce6de87c7c4ead9f956db54d6002bf9eb4c60041ad49e4dc7c6fc659a2bc"
	const third = repo + "@sha256:82588f87a1acd25da9027aeb66b3e5d04a1f905713bb1090fcd3b0e8530f22db"
	const domain = "replacement.keelstead.test"
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	m := Sites()
	m.host = l
	m.router = &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	_, err = m.Create(site.Spec{Domain: domain, Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	must(t, m.Authorize(domain, repo))
	ctx := t.Context()
	a, err := m.Launch(ctx, domain, first, 0)
	must(t, err)
	defer func() {
		s, err := m.recorded(domain)
		must(t, err)
		d, err := m.connect()
		must(t, err)
		defer d.Close()
		if s.Candidate.Open() {
			must(t, d.Remove(context.Background(), s))
		}
		if s.Revision > 0 {
			s.Candidate = s.Active
			must(t, d.Remove(context.Background(), s))
		}
	}()
	must(t, m.Activate(ctx, domain, a.ID, "local", 0))
	err = m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
		d, err := m.connect()
		if err != nil {
			return err
		}
		defer d.Close()
		s.Candidate, err = db.BeginCandidate(s, third, 1)
		if err != nil {
			return err
		}
		s.Health = "/keelstead-intentionally-missing"
		_, err = m.launch(ctx, db, d, s)
		return err
	})
	if err == nil {
		t.Fatal("unexpected successful replacement")
	}
	t.Log(err)
	s, err := m.Status(domain)
	must(t, err)
	if s.Revision != 1 || s.Active.ID != a.ID || s.Live.Health != "healthy" || s.Candidate.Step != "failed" || s.Candidate.Failure != "readiness failed" {
		t.Fatalf("unexpected state %+v", s)
	}
	var logs bytes.Buffer
	must(t, m.Logs(ctx, domain, 1, false, &logs))
	if !bytes.Contains(logs.Bytes(), []byte("readiness failed")) {
		t.Fatal("missing failure reason")
	}
}
