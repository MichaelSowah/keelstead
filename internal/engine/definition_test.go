// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

func TestProcessDefinitionImage(t *testing.T) {
	for _, tc := range []struct{ fault, command, want string }{
		{"", "php", ""}, {"", "/app/bin/worker", ""}, {"php", "php", "php_missing"}, {"artisan", "php", "artisan_missing"},
		{"worker", "/app/bin/worker", "definition_missing"}, {"not-executable", "php", "php_missing"},
		{"symlink", "php", "artisan_missing"}, {"mounted", "php", "artisan_missing"}, {"sibling", "php", "image_unverified"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			s := site.Site{ID: "site", ServerID: "host", Spec: site.Spec{Port: 8080}, Active: site.Candidate{ID: "job", ContainerID: "container", Image: "image", ImageID: "verified", Port: 32768}}
			s.Candidate = s.Active
			opts := createOptions(s, "bridge-id", "32768")
			opts.Config.WorkingDir = "/app"
			opts.Config.Env = []string{"PATH=/bin"}
			c := container.InspectResponse{ID: "container", Image: "verified", State: &container.State{Running: true}, Config: opts.Config, HostConfig: opts.HostConfig, NetworkSettings: &container.NetworkSettings{Ports: opts.HostConfig.PortBindings}}
			if tc.fault == "sibling" {
				c.Image = "other"
			}
			if tc.fault == "mounted" {
				c.Mounts = []container.MountPoint{{Destination: "/app"}}
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/containers/container/json"):
					_ = json.NewEncoder(w).Encode(c)
				case r.Method == "HEAD" && strings.HasSuffix(r.URL.Path, "/containers/container/archive"):
					path := r.URL.Query().Get("path")
					mode := os.FileMode(0755)
					link := ""
					switch path {
					case "/bin", "/app", "/app/bin":
						mode |= os.ModeDir
					case "/app/bin/worker", "/bin/php", "/app/artisan":
						if strings.HasSuffix(path, "/"+tc.fault) {
							w.WriteHeader(http.StatusNotFound)
							return
						}
						if tc.fault == "not-executable" {
							mode = 0644
						}
						if tc.fault == "symlink" && path == "/app/artisan" {
							link = "/uploads/artisan"
						}
					default:
						t.Errorf("unexpected stat %s", path)
					}
					data, _ := json.Marshal(map[string]any{"mode": mode, "linkTarget": link})
					w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString(data))
				default:
					t.Errorf("unexpected engine operation %s", r.Method)
					w.WriteHeader(400)
				}
			}))
			defer srv.Close()
			api, e := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.48"))
			if e != nil {
				t.Fatal(e)
			}
			d := Docker{api: api}
			defer d.Close()
			if got := d.CheckDefinition(t.Context(), s, []string{tc.command}); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
