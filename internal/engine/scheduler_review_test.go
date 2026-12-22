// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

func TestSchedulerForceTarget(t *testing.T) {
	s := site.Site{Spec: site.Spec{Type: "docker", Port: 8080}, ID: "prod", ApplicationID: "prod", EnvironmentName: "production", Revision: 1, ServerID: "host", Active: site.Candidate{ID: "live", Image: "digest", ImageID: "verified"}}
	p := site.Process{Role: "scheduler", Enabled: true, Generation: "gen", Args: []string{"php", "artisan", "schedule:work"}, GraceSeconds: 3}
	opts := processOptions(s, p, site.Environment{}, "bridge")
	var exited atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc := json.NewEncoder(w)
		switch {
		case r.Method != "GET":
			t.Errorf("unexpected mutation: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		case strings.HasSuffix(r.URL.Path, "/containers/"+opts.Name+"/json"), strings.HasSuffix(r.URL.Path, "/containers/original/json"):
			_ = enc.Encode(container.InspectResponse{ID: "original", Name: "/" + opts.Name, Image: s.Active.ImageID, Config: opts.Config, HostConfig: opts.HostConfig, State: &container.State{Running: !exited.Load(), Pid: 128, Status: "exited"}})
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_ = enc.Encode([]container.Summary{{ID: "original", Labels: opts.Config.Labels}})
		case strings.HasSuffix(r.URL.Path, "/containers/original/top"):
			if r.URL.Query().Get("ps_args") != "-eo pid,comm" {
				t.Error("unsafe process columns", r.URL)
			}
			_ = enc.Encode(client.ContainerTopResult{Titles: []string{"PID", "COMMAND"}, Processes: [][]string{{"128", "docker-init"}, {"129", "php8.4"}, {"130", "php --secret"}, {"131", "bad\x1b[31m"}}})
		default:
			t.Errorf("unexpected inspection %s", r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	api, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.48"))
	if err != nil {
		t.Fatal(err)
	}
	d := Docker{api: api}
	defer d.Close()
	ctx := t.Context()
	if _, err = d.ReviewScheduler(ctx, s, p); err == nil || !strings.Contains(err.Error(), "retry the operation first") {
		t.Fatal(err)
	}
	p.Draining = true
	for _, other := range []site.Process{{Role: "worker", Args: p.Args, Draining: true}, {Role: "scheduler", Args: []string{"/app/bin/scheduler"}, Draining: true}} {
		if _, err = d.ReviewScheduler(ctx, s, other); err == nil {
			t.Fatal("wrong command accepted")
		}
	}
	target, err := d.ReviewScheduler(ctx, s, p)
	if err != nil || target.Legacy || !target.Draining || target.ID != "original" || len(target.Processes) != 4 || target.Processes[1] != (SchedulerProcess{129, "php8.4"}) || target.Processes[2].Executable != "[unavailable]" || target.Processes[3].Executable != "[unavailable]" {
		t.Fatal(target, err)
	}
	if err = d.ForceScheduler(ctx, s, p, "other"); err == nil {
		t.Fatal("wrong ID accepted")
	}
	exited.Store(true)
	if _, err = d.ReviewScheduler(ctx, s, p); err == nil || !strings.Contains(err.Error(), "site reconcile") {
		t.Fatal(err)
	}
	if err = d.ForceScheduler(ctx, s, p, target.ID); err == nil || !strings.Contains(err.Error(), "site reconcile") {
		t.Fatal(err)
	}
}

func TestRejectAmbiguousSchedulerList(t *testing.T) {
	for _, top := range []client.ContainerTopResult{
		{Titles: []string{"PID", "COMMAND"}},
		{Titles: []string{"PID", "ARGS"}, Processes: [][]string{{"128", "php"}}},
		{Titles: []string{"PID", "COMMAND"}, Processes: [][]string{{"bad", "php"}}},
		{Titles: []string{"PID", "COMMAND"}, Processes: [][]string{{"128", "php", "secret"}}},
	} {
		if _, err := schedulerProcesses(top); err == nil {
			t.Fatal(top)
		}
	}
}
