// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/netip"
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
		s.Candidate, err = db.BeginCandidate(s, third, "", 1)
		if err != nil {
			return err
		}
		s.Health = "/keelstead-intentionally-missing"
		_, err = m.launch(ctx, db, d, s, "")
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
	t.Logf("migration %.8s result %s", h[0].Job, h[0].Step)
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
	defer cleanupRecovery(t, m, s)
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
	data := read(t, dir+"/file")
	t.Logf("post-rollback SHA256=%x", sha256.Sum256(data))
	if string(data) != "upload\nupload\n" {
		t.Fatal("lost data")
	}
	current, e := m.Status(s.Domain)
	must(t, e)
	if current.Revision != 3 || current.Live.Health != "healthy" || current.Active.Image != a {
		t.Fatal("unexpected rollback state")
	}
}

func cleanupRecovery(t *testing.T, m SiteManager, s site.Site) {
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

}
func TestLivePHPMemory(t *testing.T) {
	const repo = "127.0.0.1:5015/keelstead/php85"
	const image = repo + "@sha256:884dc8e010734135a409bc1a9e0a8de1823850562bd24d04fe698bd1c24e4493"
	m, s := recoveryManager(t, repo)
	defer cleanupRecovery(t, m, s)
	ctx := t.Context()
	must(t, m.SetMemory(s.Domain, 256))
	first, err := m.Launch(ctx, s.Domain, image, 0)
	must(t, err)
	must(t, m.Activate(ctx, s.Domain, first.ID, "local", 0))
	must(t, m.SetMemory(s.Domain, 384))
	next, err := m.Launch(ctx, s.Domain, image, 1)
	must(t, err)
	for c, limit := range map[site.Candidate]string{first: "268435456", next: "402653184"} {
		b, e := exec.Command("docker", "inspect", "--format", "{{.HostConfig.Memory}}", c.ContainerID).Output()
		must(t, e)
		if strings.TrimSpace(string(b)) != limit {
			t.Fatal("wrong memory", string(b))
		}
	}
	results := make(chan error, 32)
	for i := range 32 {
		port := []uint16{first.Port, next.Port}[i%2]
		go func() { results <- s.CheckHTTP(ctx, port) }()
	}
	for range 32 {
		must(t, <-results)
	}
	must(t, m.Activate(ctx, s.Domain, next.ID, "local", 1))
	must(t, m.SetMemory(s.Domain, 65536))
	if _, err = m.Launch(ctx, s.Domain, image, 2); err == nil || !strings.Contains(err.Error(), "insufficient host memory") {
		t.Fatal("missed budget", err)
	}
	current, e := m.Status(s.Domain)
	must(t, e)
	if current.Revision != 2 || current.Live.Health != "healthy" {
		t.Fatal("live release disturbed")
	}
}

// This drill deliberately needs a managed test machine. Only Docker and the
// network policy are shared with the real host. Inventory and routes are private.
func TestDockerBridgeCapacity(t *testing.T) {
	if os.Getenv("KEELSTEAD_TEST_CAPACITY") != "1" || runtime.GOARCH != "amd64" {
		t.Skip("requires an idle test host with cached AMD64 NGINX fixtures")
	}
	const repo = "docker.io/nginx/nginx-unprivileged"
	const image = repo + "@sha256:71d2ce6de87c7c4ead9f956db54d6002bf9eb4c60041ad49e4dc7c6fc659a2bc"
	const replacement = repo + "@sha256:82588f87a1acd25da9027aeb66b3e5d04a1f905713bb1090fcd3b0e8530f22db"
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	m := Sites()
	m.host = l
	m.router = &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	connect := m.connect
	m.connect = func() (candidateEngine, error) { d, e := connect(); return cachedFixture{d}, e }
	ctx := t.Context()
	var prefixes []netip.Prefix
	check := func(c site.Candidate) {
		t.Helper()
		data, e := exec.CommandContext(ctx, "docker", "network", "inspect", "--format", "{{(index .IPAM.Config 0).Subnet}}", "keelstead-"+c.ID).Output()
		must(t, e)
		subnet, e := netip.ParsePrefix(strings.TrimSpace(string(data)))
		must(t, e)
		if subnet.Bits() != 26 {
			t.Fatal("unexpected prefix length", subnet)
		}
		for _, other := range prefixes {
			if subnet.Overlaps(other) {
				t.Fatal("overlap", other, subnet)
			}
		}
		prefixes = append(prefixes, subnet)
	}
	for i := range 32 {
		name := fmt.Sprintf("capacity-%02d.test", i)
		s, e := m.Create(site.Spec{Domain: name, Type: "docker", Port: 8080, Health: "/"})
		must(t, e)
		defer cleanupRecovery(t, m, s)
		must(t, m.Authorize(name, repo))
		must(t, m.SetMemory(name, 128))
		c, e := m.Launch(ctx, name, image, 0)
		must(t, e)
		check(c)
		must(t, m.Activate(ctx, name, c.ID, "local", 0))
		if (i+1)%8 == 0 {
			t.Log("ready", i+1)
		}
	}
	next, e := m.Launch(ctx, "capacity-00.test", replacement, 1)
	must(t, e)
	check(next)
	verify := func() {
		items, e := m.List()
		must(t, e)
		if len(items) != 32 {
			t.Fatal("missing sites")
		}
		for _, s := range items {
			if s.Live.Health != "healthy" {
				t.Fatal("unhealthy site", s.Domain, s.Live.State)
			}
		}
	}
	verify()
	must(t, m.Activate(ctx, "capacity-00.test", next.ID, "local", 1))
	verify()
	t.Log("all 32 sites healthy before and after replacement on 33 distinct bridges")
}

// TestLiveRecoveryCutover uses real Docker and HTTP readiness with a simulated
// edge. It never advertises the fixture domain or requests a public certificate.
func TestLiveRecoveryCutover(t *testing.T) {
	image := os.Getenv("KEELSTEAD_TEST_CUTOVER_IMAGE")
	if image == "" || runtime.GOARCH != "amd64" {
		t.Skip("requires a disposable Docker host and approved digest on port 8080")
	}
	repo, _, ok := strings.Cut(image, "@sha256:")
	if !ok {
		t.Fatal("expected pinned image")
	}
	ctx := t.Context()
	src, identity := backupFixture(t)
	target, _ := backupFixture(t)
	real := Sites()
	for _, m := range []*SiteManager{&src, &target} {
		m.connect = real.connect
		m.services = real.services
		t.Cleanup(func() {
			sites, e := m.List()
			if e != nil {
				t.Error(e)
				return
			}
			d, e := m.connect()
			if e != nil {
				t.Error(e)
				return
			}
			defer d.Close()
			for _, s := range sites {
				if s.Candidate.Open() {
					if e = d.Remove(context.Background(), s); e != nil {
						t.Error(e)
					}
				}
				if s.Revision > 0 {
					s.Candidate = s.Active
					if e = d.Remove(context.Background(), s); e != nil {
						t.Error(e)
					}
				}
			}
		})
	}
	const name = "restore-demo.example.org"
	_, err := src.Create(site.Spec{Type: "docker", Domain: name, Health: "/", Port: 8080})
	must(t, err)
	must(t, src.Authorize(name, repo))
	c, err := src.Launch(ctx, name, image, 0)
	must(t, err)
	must(t, src.Activate(ctx, name, c.ID, "public", 0))
	r, _, plain := openBackup(t, src, identity, name)
	must(t, src.Lifecycle(ctx, name, "stop", 1))
	path := t.TempDir() + "/site.tar"
	must(t, os.WriteFile(path, plain, 0600))
	restore := func(token string) (ImportPlan, error) {
		return target.RestoreSite(ctx, r.ID, path, "copy.test", token, bytes.NewReader(read(t, src.host.key())))
	}
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	before, err := target.Status("copy.test")
	must(t, err)
	if !before.Isolated() || before.Live.Health != "healthy" {
		t.Fatal("expected healthy private app")
	}
	must(t, target.Lifecycle(ctx, "copy.test", "stop", 1))
	p, err := target.Cutover(ctx, "copy.test", "")
	must(t, err)
	_, err = target.Cutover(ctx, "copy.test", p.Confirmation)
	must(t, err)
	after, err := target.Status(name)
	must(t, err)
	if after.Active.Image != image || after.Active.ContainerID == before.Active.ContainerID || after.Recovery || after.Mode != "public" || after.Live.Health != "healthy" {
		t.Fatal("unexpected public deployment")
	}
	must(t, target.Reconcile(ctx))
}
