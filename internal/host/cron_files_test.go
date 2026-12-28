// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// filesCron starts jobs as cronEngine does. Everything else about them is asked
// of the real engine, whose Docker shows the containers of cronEngine.
type filesCron struct {
	*cronEngine
	real *engine.Docker
	made sync.Map // The container of each run.
}

func (d *filesCron) StartCommand(ctx context.Context, s site.Site, env site.Environment, run engine.CommandRun) error {
	if run.Use == cronUse {
		list, err := s.Candidate.SavedContents()
		if err != nil {
			return err
		}
		c := container.InspectResponse{ID: "id-" + run.ID, Name: "/keelstead-" + run.ID, Image: s.Candidate.ImageID, HostConfig: &container.HostConfig{ReadonlyRootfs: true},
			Config: &container.Config{WorkingDir: site.ProjectFolder, Env: list.Values, Labels: map[string]string{"dev.keelstead.server": s.ServerID, "dev.keelstead.site": s.ID, "dev.keelstead.candidate": run.ID, "dev.keelstead.command": run.Use}}}
		for _, m := range list.Mounts {
			c.HostConfig.Mounts = append(c.HostConfig.Mounts, mount.Mount{Type: mount.TypeBind, Source: m.Source, Target: m.Target, ReadOnly: !m.Writable})
			c.Mounts = append(c.Mounts, container.MountPoint{Type: mount.TypeBind, Source: m.Source, Destination: m.Target, RW: m.Writable})
		}
		d.made.Store(run.ID, c)
	}
	return d.cronEngine.StartCommand(ctx, s, env, run)
}

func (d *filesCron) InspectCommand(ctx context.Context, s site.Site, run engine.CommandRun) (engine.CommandResult, error) {
	return d.real.InspectCommand(ctx, s, run)
}

func (d *filesCron) WaitCommand(ctx context.Context, s site.Site, run engine.CommandRun) (engine.CommandResult, error) {
	return d.real.WaitCommand(ctx, s, run)
}

func (d *filesCron) StopCommand(ctx context.Context, s site.Site, run engine.CommandRun) (engine.CommandResult, error) {
	return d.real.StopCommand(ctx, s, run)
}

func (d *filesCron) CommandOutput(ctx context.Context, s site.Site, run engine.CommandRun, mask []string) (string, bool, error) {
	return d.real.CommandOutput(ctx, s, run, mask)
}

func (d *filesCron) RemoveCommand(ctx context.Context, s site.Site, run engine.CommandRun) error {
	return d.real.RemoveCommand(ctx, s, run)
}

func (d *filesCron) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Api-Version", "1.52")
	_, rest, ok := strings.Cut(r.URL.Path, "/containers/")
	if !ok {
		return // The first question of a client.
	}
	key, op, _ := strings.Cut(rest, "/")
	id := strings.TrimPrefix(strings.TrimPrefix(key, "keelstead-"), "id-")
	b, state := d.box(id)
	found, _ := d.made.Load(id)
	c, ok := found.(container.InspectResponse)
	if b == nil || !ok {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "missing"})
		return
	}
	switch {
	case r.Method == http.MethodDelete:
		_ = d.cronEngine.RemoveCommand(r.Context(), site.Site{ID: b.site}, b.CommandRun)
		w.WriteHeader(http.StatusNoContent)
	case op == "json":
		c.State = &container.State{Status: "running", Running: true, StartedAt: state.Started.UTC().Format(time.RFC3339Nano)}
		if state.State == engine.CommandDone {
			c.State = &container.State{Status: "exited", ExitCode: state.Code, StartedAt: c.State.StartedAt, FinishedAt: state.Finished.UTC().Format(time.RFC3339Nano)}
		}
		_ = json.NewEncoder(w).Encode(c)
	case op == "wait":
		select {
		case <-b.over:
		case <-r.Context().Done():
		}
		_, state = d.box(id)
		_ = json.NewEncoder(w).Encode(map[string]any{"StatusCode": state.Code})
	case op == "stop":
		d.end(id, 143)
		w.WriteHeader(http.StatusNoContent)
	}
}

// A job runs in the version that is online while another one waits with other
// files. Whoever settles, follows or stops it only knows the site.
func TestCronBesideWaitingVersion(t *testing.T) {
	lab := newFilesLab(t)
	one, two := commitOf(t, lab.SiteManager, "one"), commitOf(t, lab.SiteManager, "two")
	lab.deploy(one)
	h := cronLabOn(t, lab.setupHost, lab.now())
	d := &filesCron{cronEngine: h.engine}
	dir, err := os.MkdirTemp("/tmp", "ks")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, "docker"))
	must(t, err)
	srv := &http.Server{Handler: d}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	d.real, err = engine.Open("unix://" + l.Addr().String())
	must(t, err)
	h.connect = func() (candidateEngine, error) { return d, nil }
	h.engine.seen = func(s site.Site, _ engine.CommandRun, _ site.Environment) {
		if s.Candidate.Tree != s.Active.Tree || s.Candidate.Tree.Files != one.Tree.Files {
			t.Error("started another version", s.Candidate.Tree)
		}
	}
	job := h.job(t, "Reports", true)
	if _, err = lab.launch(two); err != nil {
		t.Fatal(err)
	}
	if s := lab.now(); s.Candidate.Step != "ready" || s.Candidate.Tree.Files != two.Tree.Files || s.Active.Tree.Files != one.Tree.Files {
		t.Fatal(s.Candidate, s.Active)
	}
	due := minute0
	start := func() activity.Run {
		t.Helper()
		due = due.Add(time.Minute)
		r, err := h.start(t, job, due, false)
		if err != nil || r.State != "running" {
			t.Fatal(r, err)
		}
		return r
	}
	last := func(want string) {
		t.Helper()
		if got, _, _ := strings.Cut(h.history(t, job), ","); got != want || len(h.engine.jobs) != 0 {
			t.Fatal(got, len(h.engine.jobs))
		}
	}
	// Settle.
	r := start()
	h.engine.end(r.ID, 0)
	open, err := h.openRuns(t.Context(), d, h.site.ID)
	if err != nil || len(open) != 0 {
		t.Fatal(open, err)
	}
	last("ok")
	// Follow.
	r = start()
	time.AfterFunc(20*time.Millisecond, func() { h.engine.end(r.ID, 0) })
	must(t, h.followCron(t.Context(), r))
	last("ok")
	// Stop.
	r = start()
	_, err = h.ManagementCronStop(t.Context(), h.site.ID, job)
	must(t, err)
	last("stopped operator")
	// Pause, as every deployment does.
	r = start()
	time.AfterFunc(20*time.Millisecond, func() { h.engine.end(r.ID, 0) })
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		return h.pauseCron(t.Context(), db, lab.now())
	}))
	last("ok")
	must(t, h.withInventory(true, func(*inventory.Store, inventory.Server) error { return nil }))
	// The one that waits goes online while a job runs, and a rollback stops one.
	r = start()
	time.AfterFunc(20*time.Millisecond, func() { h.engine.end(r.ID, 0) })
	s := lab.now()
	must(t, h.Activate(t.Context(), s.Domain, s.Candidate.ID, "local", s.Revision))
	last("ok")
	h.engine.seen = nil
	start()
	must(t, h.Rollback(t.Context(), s.Domain, 2))
	last("stopped rollback")
}
