// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

func TestRunningWorkerRestartHealth(t *testing.T) {
	s := site.Site{Spec: site.Spec{Type: "go", Port: 8080}, ID: "site", ApplicationID: "site", EnvironmentName: "production", Revision: 1, ServerID: "host", Active: site.Candidate{ID: "live", Image: "digest", ImageID: "verified"}}
	p := site.Process{Role: "worker", Generation: "command", Args: []string{"/probe"}, GraceSeconds: 30}
	opts := processOptions(s, p, site.Environment{}, "bridge")
	const loop = "repeated restarts within two minutes"
	for _, tc := range []struct {
		name        string
		restarts    int
		age, uptime time.Duration
		exits       int
		want        string
	}{
		{"two recent crashes", 2, time.Minute, 15 * time.Second, 0, loop},
		{"older worker crashing every twenty seconds", 40, time.Hour, 10 * time.Second, 2, loop},
		{"only one recent exit", 40, time.Hour, 10 * time.Second, 1, "running"},
		{"missing event history", 40, time.Hour, 10 * time.Second, 0, "recent restart history unavailable"},
		{"paused", 0, time.Minute, time.Minute, 0, "paused"},
		{"single restart", 1, time.Minute, 10 * time.Second, 0, "running"},
		{"stable again", 40, time.Hour, 3 * time.Minute, 0, "running"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			c := container.InspectResponse{ID: "container-id", Image: "verified", Name: "/" + opts.Name, Config: opts.Config, HostConfig: opts.HostConfig, Created: now.Add(-tc.age).Format(time.RFC3339Nano), RestartCount: tc.restarts, State: &container.State{Running: true, StartedAt: now.Add(-tc.uptime).Format(time.RFC3339Nano)}}
			c.State.Paused = tc.want == "paused"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				enc := json.NewEncoder(w)
				switch {
				case strings.HasSuffix(r.URL.Path, "/containers/"+opts.Name+"/json"):
					_ = enc.Encode(c)
				case strings.HasSuffix(r.URL.Path, "/containers/json"):
					q := r.URL.Query()
					if q.Get("all") == "" || !strings.Contains(q.Get("filters"), "dev.keelstead.site=site") || !strings.Contains(q.Get("filters"), "dev.keelstead.role=worker") {
						t.Errorf("unscoped worker lookup %v", q)
					}
					_ = enc.Encode([]container.Summary{{ID: c.ID, Labels: c.Config.Labels}})

				case strings.HasSuffix(r.URL.Path, "/events"):
					q := r.URL.Query()
					if q.Get("since") == "" || q.Get("until") == "" || !strings.Contains(q.Get("filters"), c.ID) {
						t.Errorf("unbounded events query %v", q)
					}
					send := func(id string, age time.Duration) {
						_ = enc.Encode(events.Message{Type: events.ContainerEventType, Action: events.ActionDie, Actor: events.Actor{ID: id}, TimeNano: now.Add(-age).UnixNano()})
					}
					send(c.ID, 5*time.Minute)
					send("different-worker", 25*time.Second)
					for i := 0; i < tc.exits; i++ {
						send(c.ID, tc.uptime+time.Duration(i)*20*time.Second)
					}
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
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
			if state, err := d.InspectProcessHealth(t.Context(), s, p); err != nil || state != tc.want {
				t.Fatalf("doctor got %q (%v), want %q", state, err, tc.want)
			}
			if tc.want == "paused" {
				if _, err := d.InspectProcess(t.Context(), s, p); err == nil {
					t.Fatal("paused lifecycle accepted")
				}
				return
			}
			if state, err := d.InspectProcess(t.Context(), s, p); err != nil || state != "running" {
				t.Fatal("changed lifecycle state", state, err)
			}
		})
	}
}

func TestRemoveExitedWorkerNeverSignalsOrForces(t *testing.T) {
	s := site.Site{Spec: site.Spec{Type: "go", Port: 8080}, ID: "prod", ApplicationID: "prod", EnvironmentName: "production", Revision: 1, ServerID: "host", Active: site.Candidate{ID: "deployment", Image: "digest", ImageID: "verified"}}
	p := site.Process{Role: "worker", Generation: "gen", Args: []string{"work"}, GraceSeconds: 30, Draining: true, ContainerID: "original", DeploymentID: s.Active.ID}
	opts := processOptions(s, p, site.Environment{}, "bridge")
	for _, running := range []bool{true, false} {
		var removed atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			enc := json.NewEncoder(w)
			switch {
			case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/containers/"+opts.Name+"/json"):
				if removed.Load() {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				c := container.InspectResponse{ID: p.ContainerID, Image: s.Active.ImageID, Name: "/" + opts.Name, Config: opts.Config, HostConfig: opts.HostConfig, State: &container.State{Status: "exited", Running: running}}
				_ = enc.Encode(c)
			case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/containers/json"):
				var items []container.Summary
				if !removed.Load() {
					items = append(items, container.Summary{ID: p.ContainerID, Labels: opts.Config.Labels})
				}
				_ = enc.Encode(items)
			case !running && r.Method == "DELETE" && strings.HasSuffix(r.URL.Path, "/containers/original") && r.URL.Query().Get("force") == "":
				removed.Store(true)
				w.WriteHeader(http.StatusNoContent)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL)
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
		err = d.RemoveExitedWorker(t.Context(), s, p)
		if (err != nil) != running || removed.Load() == running {
			t.Fatalf("running=%t removed=%t err=%v", running, removed.Load(), err)
		}
	}
}
