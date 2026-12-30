// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"archive/tar"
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
		{"", "php artisan", ""}, {"artisan", "php glueful", ""}, {"artisan", "php", ""}, {"", "/app/bin/worker", ""}, {"php", "php", "php_missing"}, {"artisan", "php artisan", "artisan_missing"},
		{"worker", "/app/bin/worker", "definition_missing"}, {"mounted", "node worker.js", ""}, {"node", "node worker.js", "definition_missing"}, {"not-executable", "php", unverified},
		{"default", "php", ""}, {"multi", "php", ""}, {"loop", "php", unverified}, {"dangling", "php", unverified},
		{"tmpfs", "php", unverified}, {"uploads", "php", unverified}, {"mounted-path", "php", unverified},
		{"owner", "php", ""}, {"group", "php", ""}, {"root", "php", unverified}, {"earlier", "php", unverified},
		{"symlink", "php artisan", unverified}, {"mounted", "php artisan", unverified}, {"sibling", "php", "image_unverified"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			s := site.Site{ID: "site", ServerID: "host", Spec: site.Spec{Port: 8080}, Active: site.Candidate{ID: "job", ContainerID: "container", Image: "image", ImageID: "verified", Port: 32768}}
			s.Candidate = s.Active
			opts := createOptions(s, "bridge-id", "32768")
			opts.Config.WorkingDir = "/app"
			opts.Config.Env = []string{"PATH=/bin"}
			c := container.InspectResponse{ID: "container", Image: "verified", State: &container.State{Running: true}, Config: opts.Config, HostConfig: opts.HostConfig, NetworkSettings: &container.NetworkSettings{Ports: opts.HostConfig.PortBindings}}
			switch tc.fault {
			case "default":
				c.Config.Env = nil
			case "tmpfs", "mounted-path", "earlier", "dangling", "loop":
				c.Config.Env = []string{"PATH=/first:/bin"}
				if tc.fault == "tmpfs" {
					c.HostConfig.Tmpfs["/first"] = "rw"
				}
				if tc.fault == "mounted-path" {
					c.Mounts = []container.MountPoint{{Destination: "/first"}}
				}
			case "uploads":
				c.Config.Env = []string{"PATH=/uploads/bin:/bin"}
			}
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
					case "/usr", "/usr/local", "/usr/local/sbin", "/usr/local/bin", "/first", "/etc", "/etc/alternatives", "/bin", "/app", "/app/bin":
						mode |= os.ModeDir
					case "/usr/local/sbin/php", "/gone":
						w.WriteHeader(http.StatusNotFound)
						return
					case "/first/php":
						switch tc.fault {
						case "loop":
							link = "php"
						case "dangling":
							link = "/gone"
						default:
							mode = 0644
						}
					case "/etc/alternatives/php":
						link = "../../bin/php8"
					case "/bin/php8", "/usr/local/bin/php":
					case "/app/bin/worker", "/bin/php", "/app/artisan", "/bin/node":
						if path == "/bin/php" {
							switch tc.fault {
							case "multi":
								link = "/etc/alternatives/php"
							case "owner", "group", "root":
								mode = 0750
							}
						}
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
				case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/archive"):
					h := tar.Header{Name: "php", Mode: 0750}
					if tc.fault == "owner" {
						h.Uid = 65532
					}
					if tc.fault == "group" {
						h.Gid = 65532
					}
					w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString([]byte(`{"mode":488}`)))
					tw := tar.NewWriter(w)
					_ = tw.WriteHeader(&h)
					_ = tw.Close()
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
			if got := d.CheckDefinition(t.Context(), s, strings.Fields(tc.command)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
