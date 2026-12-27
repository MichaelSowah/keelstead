// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// A real Caddy writes both formats, and goes on writing while old lines go.
func TestCaddyLogLines(t *testing.T) {
	if os.Getenv("KEELSTEAD_TEST_CADDY") != "1" {
		t.Skip("requires isolated loopback and Caddy")
	}
	// The server's own time zone must not matter.
	t.Setenv("TZ", "Pacific/Kiritimati")
	t.Setenv("HOME", t.TempDir())
	for _, format := range []string{"json", "console"} {
		t.Run(format, func(t *testing.T) {
			s := site.Site{Spec: site.Spec{Domain: "shop.test", Type: "docker", Health: "/"}, ID: uuid.NewString(), Revision: 1, Mode: "local", Active: site.Candidate{Port: 32000},
				Route: &site.Route{Rules: &site.Routing{Format: 1, Logs: &site.AccessLog{Format: format, Days: 7}}}}
			cfg, err := routing.Render([]site.Site{s})
			must(t, err)
			log := routing.AccessLog(s.ID)
			must(t, os.MkdirAll(filepath.Dir(log), 0755))
			path := filepath.Join(t.TempDir(), "Caddyfile")
			must(t, os.WriteFile(path, cfg.File, 0644))
			cmd := exec.Command("caddy", "run", "--config", path, "--adapter", "caddyfile")
			var out bytes.Buffer
			cmd.Stderr = &out
			must(t, cmd.Start())
			defer func() { cmd.Process.Kill(); cmd.Wait() }()
			client := http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, "tcp", "127.0.0.1:8443")
				}}}
			ask := func(name string, lines int) string {
				t.Helper()
				var raw []byte
				for range 80 {
					req, _ := http.NewRequest("GET", "https://shop.test:8443/"+name+`?ts=1`, nil)
					req.Header.Set("User-Agent", `"ts":1.0`)
					if resp, err := client.Do(req); err == nil {
						io.Copy(io.Discard, resp.Body)
						resp.Body.Close()
						for range 20 {
							if raw, err = os.ReadFile(log); err == nil && strings.Count(string(raw), "/"+name) >= lines {
								return string(raw)
							}
							time.Sleep(10 * time.Millisecond)
						}
					}
					time.Sleep(100 * time.Millisecond)
				}
				t.Fatalf("no line for %s: %s\n%s", name, raw, out.String())
				return ""
			}
			first := ask("first", 1)
			at, ok := lineTime([]byte(first))
			if !ok || time.Since(at).Abs() > time.Minute {
				t.Fatalf("time %v %v: %q", at, ok, first)
			}
			c, err := openAccessLogs(filepath.Dir(log), uint32(os.Geteuid()), time.Now())
			must(t, err)
			defer c.dir.Close()
			l := inventory.SiteLogs{SiteID: s.ID, Days: 7, Writing: true}
			must(t, c.blankOld(l))
			if raw, err := os.ReadFile(log); err != nil || !bytes.HasPrefix(raw, []byte(first)) {
				t.Fatal("changed a new line", err)
			}
			c.now = time.Now().AddDate(0, 0, 8)
			must(t, c.blankOld(l))
			if raw, err := os.ReadFile(log); err != nil || len(raw) < len(first) || strings.TrimSpace(string(raw)) != "" {
				t.Fatalf("kept an old line: %q", raw)
			}
			after := ask("second", 1)
			if strings.Contains(after, "/first") || strings.ContainsRune(after, 0) || len(after) <= len(first) {
				t.Fatalf("%q", after)
			}
		})
	}
}
