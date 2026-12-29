// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/engine"

	"github.com/keelstead/keelstead/internal/site"
)

type testDocker struct {
	imageID                 string
	commandCode             int
	commandErr              error
	pulls, creates, removes int
	local                   map[string]string
	registry                error
	stopped                 bool
	stopErr, inspectErr     error
	started                 time.Time
	port                    uint16
	startErr, removeErr     error
	cancel                  context.CancelFunc
	missing                 bool
	logLines                []engine.LogLine
	logMore                 bool
	logCall                 []any
	logErr                  error
	workerLines             map[int][]engine.LogLine
	folderErr               error
	checked, swept          []string
	command                 site.Site
	used                    []engine.UsedFolder
	usedErr                 error
}

func (d *testDocker) UsedFolders(context.Context) ([]engine.UsedFolder, error) {
	return d.used, d.usedErr
}

func (d *testDocker) CheckFolder(_ context.Context, s site.Site) (string, error) {
	d.checked = append(d.checked, s.Candidate.Folder)
	return "/app/" + s.Candidate.Folder, d.folderErr
}
func (d *testDocker) WorkingDir(context.Context, site.Site) string { return "/app" }
func (d *testDocker) SweepFolderChecks(_ context.Context, server string, _ func(string) bool) error {
	d.swept = append(d.swept, server)
	return nil
}

func (d *testDocker) LogPage(_ context.Context, s site.Site, since, until time.Time, limit, budget int, mask []string) ([]engine.LogLine, bool, error) {
	d.logCall = []any{s.Candidate.ID, since, until, limit, budget}
	return d.logLines, d.logMore, nil
}

func (d *testDocker) LogRows(_ context.Context, _ site.Site, p *site.Process, since, until time.Time, _ []string, each func(engine.LogLine) error) error {
	lines := d.logLines
	if p != nil {
		lines = d.workerLines[p.Slot]
	}
	for _, l := range lines {
		if l.Time.Before(since) || !l.Time.Before(until) {
			continue
		}
		if err := each(l); err != nil {
			return err
		}
	}
	return d.logErr
}

func (*testDocker) CheckNewBridges(context.Context, int) error                        { return nil }
func (*testDocker) CheckBridge(context.Context, site.Site, []site.Process, int) error { return nil }

func (d *testDocker) Inspect(ctx context.Context, s site.Site) (site.Runtime, error) {
	if d.inspectErr != nil {
		return site.Runtime{}, d.inspectErr
	}
	if d.missing {
		return site.Runtime{State: "missing"}, nil
	}
	if d.stopped {
		return site.Runtime{State: "stopped"}, nil
	}
	return site.Runtime{State: "running", StartedAt: d.started}, nil
}
func (d *testDocker) Stop(ctx context.Context, s site.Site) error {
	if d.stopErr != nil {
		return d.stopErr
	}
	d.stopped = true
	return nil
}
func (d *testDocker) Logs(ctx context.Context, s site.Site, tail int, follow bool, out io.Writer, mask []string) error {
	_, err := io.WriteString(out, s.Candidate.ID)
	return err
}

func (d *testDocker) Runtime(context.Context, site.Site) (string, error) { return "test", nil }
func (d *testDocker) Command(_ context.Context, s site.Site, _ site.Environment, _ []string, _ io.Writer) (int, error) {
	d.command = s
	return 17, nil
}
func (d *testDocker) Close() error { return nil }
func (d *testDocker) Pull(context.Context, string) (string, error) {
	d.pulls++
	if d.registry != nil {
		return "", d.registry
	}
	if d.imageID != "" {
		return d.imageID, nil
	}
	return "verified-id", nil
}
func (d *testDocker) LocalImage(_ context.Context, image, recorded string) error {
	if d.local[image] != recorded {
		return errors.New("not the recorded image")
	}
	return nil
}
func (d *testDocker) Create(context.Context, site.Site, site.Environment) (string, error) {
	d.creates++
	return "container", nil
}
func (d *testDocker) Start(context.Context, site.Site) error {
	if d.cancel != nil {
		d.cancel()
	}
	if d.startErr == nil {
		d.stopped = false
	}
	return d.startErr
}
func (d *testDocker) Binding(context.Context, site.Site) (uint16, error) { return d.port, nil }
func (d *testDocker) Remove(ctx context.Context, s site.Site) error {
	if ctx.Err() != nil || (s.Candidate.ContainerID != "" && s.Candidate.ContainerID != "container" && s.Candidate.ContainerID != "interrupted") {
		return errors.New("wrong cleanup target or context")
	}
	d.removes++
	return d.removeErr
}

func TestPrivateCandidate(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := initFirst(l, o)
	must(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	docker := &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}
	var unhealthy error
	m := SiteManager{l, func() []Check { return []Check{{"Caddy", unhealthy}} }, func() error { return nil }, func() (candidateEngine, error) { return docker, nil }, nil, false, siteTools{}}
	const name = "hello.example"
	const repo = "ghcr.io/team/app"
	image := repo + "@sha256:" + strings.Repeat("a", 64)
	ctx := t.Context()
	_, err = m.Create(site.Spec{Domain: name, Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	reject := func(image string, n int64) {
		t.Helper()
		if _, err := m.Launch(ctx, name, image, n); err == nil {
			t.Fatal("expected refusal")
		}
	}
	reject(image, 0)
	must(t, m.Authorize(name, repo))
	must(t, m.Authorize(name, repo))
	if m.Authorize(name, repo+"2") == nil {
		t.Fatal("replaced approval")
	}
	reject(strings.Replace(image, repo, repo+"2", 1), 0)
	reject(image, 1)
	unhealthy = errors.New("inactive")
	reject(image, 0)
	unhealthy = nil
	guard, err := lock(l.data)
	must(t, err)
	stop, cancelWait := context.WithCancel(ctx)
	cancelWait()
	if _, err = m.Launch(stop, name, image, 0); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	must(t, guard.Close())
	if docker.pulls != 0 {
		t.Fatal("pull before approval")
	}
	c, err := m.Launch(ctx, name, image, 0)
	must(t, err)
	s, err := m.Status(name)
	must(t, err)
	if c.ID == "" || c.ReleaseID == "" || c.Port != docker.port || s.Candidate != c || s.State() != "private-ready" || s.Revision != 0 {
		t.Fatal("bad ready state", s)
	}
	_, err = m.Launch(ctx, name, image, 0)
	must(t, err)
	reject(image[:len(image)-1]+"b", 0)
	if m.Discard(name, "other") == nil || docker.pulls != 1 || docker.creates != 1 || docker.removes != 0 {
		t.Fatal("changed ready candidate")
	}
	must(t, m.Discard(name, c.ID))
	canceled, cancel := context.WithCancel(ctx)
	defer cancel()
	docker.cancel = cancel
	if _, err = m.Launch(canceled, name, image, 0); !errors.Is(err, context.Canceled) {
		t.Fatal("probe cancellation lost", err)
	}
	s, err = m.Status(name)
	must(t, err)
	if s.Candidate.Step != "failed" || s.Candidate.Failure != "readiness failed" || s.Candidate.ReleaseID != c.ReleaseID || docker.removes != 2 {
		t.Fatal("bad failure state", s.Candidate)
	}
	docker.cancel = nil
	docker.startErr = errors.New("test start error")
	docker.removeErr = errors.New("test cleanup error")
	reject(image, 0)
	s, err = m.Status(name)
	must(t, err)
	if s.Candidate.Step != "removing" {
		t.Fatal("lost interrupted cleanup")
	}
	reject(image, 0)
	docker.removeErr = nil
	must(t, m.Discard(name, s.Candidate.ID))
	must(t, l.inspect())
}

func (d *testDocker) CommandExit(context.Context, site.Site) (int, error) {
	return d.commandCode, d.commandErr
}
