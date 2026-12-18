// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

// Exercise the SDK's actual exec request, hijacked stream and exit check.
func TestNodeRuntime(t *testing.T) {
	s := site.Site{ID: "site", ServerID: "host", Spec: site.Spec{Type: "node", Port: 8080},
		Candidate: site.Candidate{ID: "job", ContainerID: "app", Image: "image", ImageID: "verified", Port: 32000}}
	opts := createOptions(s, "net", "32000")
	for _, tc := range []struct {
		name, entry, stdout, want string
	}{
		{"direct", "/usr/local/bin/node", "v26.15.1\n", "Node.js v26.15.1"},
		{"tini", "/sbin/tini", "v24.0.0\n", "Node.js v24.0.0"},
		{"init", "/sbin/docker-init", "v26.0.0\n", "Node.js v26.0.0"},
		{"missing", "", "", ""}, {"nonzero", "", "v26.1.1", ""},
		{"timeout", "", "", ""}, {"unsupported", "", "v25.1.0", ""},
		{"partial", "", "v26.1", ""}, {"prerelease", "", "v26.0.0-rc.1", ""},
		{"malformed", "", "v24.01.0", ""}, {"multiple", "", "v26.1.0\nv24.0.0", ""},
		{"oversized", "", "v26.0.0" + strings.Repeat(" ", 33000), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				enc := json.NewEncoder(w)
				switch {
				case strings.HasSuffix(r.URL.Path, "/containers/app/json"):
					_ = enc.Encode(container.InspectResponse{ID: "app", Path: tc.entry, Config: opts.Config,
						HostConfig: opts.HostConfig, State: &container.State{Running: true}, Image: "verified",
						NetworkSettings: &container.NetworkSettings{Ports: opts.HostConfig.PortBindings}})
				case strings.HasSuffix(r.URL.Path, "/containers/app/exec"):
					var req struct {
						Cmd                           []string
						User                          string
						AttachStdout, Privileged, Tty bool
					}
					if json.NewDecoder(r.Body).Decode(&req) != nil || !slices.Equal(req.Cmd, []string{"/usr/local/bin/node", "--version"}) ||
						req.User != "65532:65532" || !req.AttachStdout || req.Privileged || req.Tty {
						t.Error("wrong Node.js probe")
					}
					if tc.name == "missing" {
						w.WriteHeader(404)
						return
					}
					_ = enc.Encode(map[string]string{"Id": "probe"})
				case strings.HasSuffix(r.URL.Path, "/exec/probe/start"):
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					defer conn.Close()
					io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
					if tc.name == "timeout" {
						_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
						_, _ = io.Copy(io.Discard, conn)
						return
					}
					header := binary.BigEndian.AppendUint32([]byte{byte(stdcopy.Stdout), 0, 0, 0}, uint32(len(tc.stdout)))
					_, _ = conn.Write(append(header, tc.stdout...))
				case strings.HasSuffix(r.URL.Path, "/exec/probe/json"):
					exit := 0
					if tc.name == "nonzero" {
						exit = 1
					}
					_ = enc.Encode(map[string]int{"ExitCode": exit})
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					w.WriteHeader(400)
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
			if tc.name == "timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 150*time.Millisecond)
				defer cancel()
			}
			start := time.Now()
			got, err := d.Runtime(ctx, s)
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("got %q (%v), want %q", got, err, tc.want)
			}
			if tc.name == "timeout" && (time.Since(start) < 100*time.Millisecond || time.Since(start) > time.Second) {
				t.Fatal("did not respect probe deadline")
			}
		})
	}
}

func TestNodeIsolatedNetworks(t *testing.T) {
	for _, recovery := range []bool{false, true} {
		s := site.Site{Spec: site.Spec{Type: "node", Port: 8080}, Recovery: recovery, EnvironmentName: "staging", Candidate: site.Candidate{ID: "7cd0d875-d5e3-49a2-8046-43b72f4f7c92"}}
		if recovery {
			s.EnvironmentName = "production"
		}
		bridge, err := bridgeName(s)
		web := createOptions(s, "net", "32222")
		if err != nil || !strings.HasPrefix(bridge, "ks-app-s") || web.Config.Labels["dev.keelstead.environment"] != "staging" || len(web.HostConfig.DNS) != 1 || web.HostConfig.DNS[0] != loopback {
			t.Fatal("missing isolated bridge or DNS policy", bridge, err)
		}
		command := commandOptions(s, site.Environment{Postgres: true}, []string{"node", "migrate.js"})
		if command.HostConfig.NetworkMode != "none" || len(command.HostConfig.PortBindings) != 0 {
			t.Fatal("networked one-off")
		}
	}
}
