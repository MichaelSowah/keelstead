// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package host

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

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

// The air-gapped recovery drill uses already pinned fixture images. The
// registry and production inventory are deliberately outside the test.
type cachedFixture struct{ candidateEngine }

func (c cachedFixture) Pull(ctx context.Context, image string) (string, error) {
	if err := site.Image(image); err != nil {
		return "", err
	}
	b, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", image).Output()
	return strings.TrimSpace(string(b)), err
}

func recoveryManager(t *testing.T, repo string) (SiteManager, site.Site) {
	t.Helper()
	if os.Getenv("KEELSTEAD_TEST_RECOVERY") != "1" || runtime.GOARCH != "amd64" {
		t.Skip("requires disposable Linux Docker host with cached fixtures")
	}
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	m := Sites()
	m.host = l
	m.services = func() []Check { return nil }
	m.router = &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	connect := m.connect
	m.connect = func() (candidateEngine, error) { d, e := connect(); return cachedFixture{d}, e }
	s, err := m.Create(site.Spec{Domain: "recovery.test", Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	must(t, m.Authorize(s.Domain, repo))
	must(t, m.EnableUploads(s.Domain))
	must(t, m.SetMemory(s.Domain, 384))
	s, err = m.recorded(s.Domain)
	must(t, err)
	if !s.Uploads || s.MemoryLimit() != 384 {
		t.Fatal("missing policy")
	}
	return m, s
}

func TestLiveCommandRecovery(t *testing.T) {
	const repo = "127.0.0.1:5015/keelstead/php85"
	const image = repo + "@sha256:884dc8e010734135a409bc1a9e0a8de1823850562bd24d04fe698bd1c24e4493"
	m, s := recoveryManager(t, repo)
	// Use synthetic credentials and the normal socket mount. Only the isolated
	// SQLite file receives SQL. No provisioner or host PostgreSQL changes.
	must(t, m.writeSite(s.Domain, func(db *inventory.Store, s site.Site) error {
		key, e := os.ReadFile(m.host.key())
		if e != nil {
			return e
		}
		s.Database, e = db.PlanDatabase(s, "fixture", key)
		if e != nil {
			return e
		}
		return db.FinishDatabase(s)
	}))
	dir, err := m.host.uploadDir(s, false, 65532)
	must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	o := RunOptions{Migration: true, MigrationID: "seed", BackupConfirmed: true, Image: image, Args: []string{"php", "-r", `
 $db=new SQLite3("/uploads/test.db");
 $db->exec("create table if not exists sentinel (id integer)");
 touch("/uploads/started");
 for ($i=0;$i<300 && !file_exists("/uploads/continue");$i++) usleep(100000);
 if (!file_exists("/uploads/continue")) exit(9);
 $db->exec("insert into sentinel values (1)");
 `}}
	done := make(chan error, 1)
	go func() { _, err := m.Run(ctx, s.Domain, o, io.Discard); done <- err }()
	resume := func() { must(t, os.WriteFile(dir+"/continue", nil, 0644)); must(t, os.Chmod(dir+"/continue", 0644)) }
	defer func() {
		resume()
		for range 20 {
			if m.Reconcile(context.Background()) == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	for range 100 {
		if _, err = os.Stat(dir + "/started"); err == nil {
			break
		}
		select {
		case err = <-done:
			t.Fatal("command stopped early", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
	must(t, err)
	cancel()
	if err = <-done; err == nil {
		t.Fatal("missed interruption")
	}
	for range 2 {
		err = m.Reconcile(t.Context())
		if err == nil || !strings.Contains(err.Error(), "still running") {
			t.Fatal("expected live command", err)
		}
	}
	resume()
	for range 60 {
		time.Sleep(100 * time.Millisecond)
		err = m.Reconcile(t.Context())
		if err == nil {
			break
		}
	}
	must(t, err)
	code, err := m.Run(t.Context(), s.Domain, o, io.Discard)
	must(t, err)
	h, err := m.Migrations(s.Domain)
	must(t, err)
	if len(h) != 1 || h[0].Step != "exit-0" || code != 0 {
		t.Fatal("migration result", h, code)
	}
	code, err = m.Run(t.Context(), s.Domain, RunOptions{Image: image, Args: []string{"php", "-r", `$db=new SQLite3("/uploads/test.db");exit($db->querySingle("select count(*) from sentinel")==1?0:1);`}}, io.Discard)
	must(t, err)
	if code != 0 {
		t.Fatal("migration count", code)
	}
}

func TestLiveUploadReplacement(t *testing.T) {
	const repo = "docker.io/nginx/nginx-unprivileged"
	const a = repo + "@sha256:71d2ce6de87c7c4ead9f956db54d6002bf9eb4c60041ad49e4dc7c6fc659a2bc"
	const b = repo + "@sha256:82588f87a1acd25da9027aeb66b3e5d04a1f905713bb1090fcd3b0e8530f22db"
	m, s := recoveryManager(t, repo)
	ctx := t.Context()
	defer func() {
		current, e := m.recorded(s.Domain)
		must(t, e)
		d, e := m.connect()
		must(t, e)
		defer d.Close()
		if current.Candidate.Open() {
			must(t, d.Remove(context.Background(), current))
		}
		if current.Active.ID != "" {
			current.Candidate = current.Active
			must(t, d.Remove(context.Background(), current))
		}
	}()
	for i, image := range []string{a, b} {
		c, e := m.Launch(ctx, s.Domain, image, int64(i))
		must(t, e)
		must(t, m.Activate(ctx, s.Domain, c.ID, "local", int64(i)))
		limit, e := exec.Command("docker", "inspect", "--format", "{{.HostConfig.Memory}}", c.ContainerID).Output()
		must(t, e)
		if strings.TrimSpace(string(limit)) != "402653184" {
			t.Fatal("wrong memory limit")
		}
		code, e := m.Run(ctx, s.Domain, RunOptions{Args: []string{"sh", "-c", "echo upload >> /uploads/file"}}, io.Discard)
		must(t, e)
		if code != 0 {
			t.Fatal("write", code)
		}
	}
	must(t, m.Rollback(ctx, s.Domain, 2))
	dir, e := m.host.uploadDir(s, false, 65532)
	must(t, e)
	if string(read(t, dir+"/file")) != "upload\nupload\n" {
		t.Fatal("lost data")
	}
	current, e := m.Status(s.Domain)
	must(t, e)
	if current.Revision != 3 || current.Live.Health != "healthy" || current.Active.Image != a {
		t.Fatal(errors.New("unexpected rollback state"))
	}
}
