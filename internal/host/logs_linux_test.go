// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// The guest has a real Caddy as a service, a real journal and a real Docker, and
// no network. scripts/acceptance/protection/logs.sh starts it.
func logGuest(t *testing.T) {
	t.Helper()
	if os.Getenv("KEELSTEAD_TEST_LOGS") != "1" {
		t.Skip("needs the log lab")
	}
}

func shell(t *testing.T, script string) string {
	t.Helper()
	out, err := exec.Command("bash", "-ec", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return string(out)
}

func rowsBetween(t *testing.T, r *siteReader, source string, since time.Time) []logRow {
	t.Helper()
	sources, _ := r.sources(source)
	var out []logRow
	for row, err := range merged(t.Context(), sources, logWindow{since: since, until: time.Now()}) {
		must(t, err)
		out = append(out, row)
	}
	page := &newestRows{limit: 10000, budget: management.LogBytes}
	for _, read := range sources {
		must(t, read(t.Context(), logWindow{since: since, until: time.Now(), done: page.done, late: func(time.Time) bool { return false }},
			func(row logRow) error { page.add(row); return nil }))
	}
	if rows, before := page.result(); !before.IsZero() || len(rows) < len(out) {
		t.Fatal("a page and an export differ:", len(rows), len(out))
	}
	return out
}

func TestRealCaddyLogs(t *testing.T) {
	logGuest(t)
	online := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "hello") }))
	defer online.Close()
	gone := httptest.NewServer(nil)
	gone.Close()
	made := func(mode, name, other string, srv *httptest.Server) site.Site {
		s := site.Site{ID: uuid.NewString(), Spec: site.Spec{Domain: name, Type: "docker", Port: 8080, Health: "/"}, Mode: mode, Revision: 1}
		s.Active = site.Candidate{ID: uuid.NewString(), ContainerID: "x", Port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port), Image: sourceImage}
		s.Route = &site.Route{Rules: site.NewRouting(true), Names: []site.Name{{Name: other, Serves: true}}, Code: 301}
		return s
	}
	shop, near, down := made("local", "shop.test", "www.shop.test", online), made("local", "my.shop.test", "x.shop.test", online), made("local", "down.test", "www.down.test", gone)
	// Nobody signs a certificate for these two here, and Caddy says so.
	open, beside := made("public", "shop.example.com", "www.shop.example.com", online), made("public", "my.shop.example.com", "x.shop.example.com", online)
	down.Route.Rules.Logs.Format = "console"
	sites := []site.Site{shop, near, down, open, beside}
	cfg, err := routing.Render(sites)
	must(t, err)
	must(t, os.MkdirAll("/etc/caddy", 0755))
	must(t, os.WriteFile("/etc/caddy/Caddyfile", cfg.File, 0644))
	for name, target := range cfg.Targets {
		folder := strings.TrimSpace(shell(t, `grep -o '"/[^"]*/`+name+`"' /etc/caddy/Caddyfile | head -1 | tr -d '"'`))
		must(t, os.MkdirAll(folder, 0755))
		must(t, os.WriteFile(filepath.Join(folder, target), nil, 0644))
	}
	shell(t, "chmod -R a+rX /etc/caddy")
	started := time.Now().Add(-time.Second)
	shell(t, "systemctl restart caddy")
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", "127.0.0.1:8443")
	}}}
	ask := func(address string, status int) {
		t.Helper()
		for range 50 {
			resp, err := client.Get(address)
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode != status {
					t.Fatal(address, resp.StatusCode)
				}
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatal(address)
	}
	ask("https://shop.test:8443/password-reset?token=private", 200)
	ask("https://my.shop.test:8443/neighbor", 200)
	ask("https://down.test:8443/store?token=private", 502)
	var raw string
	for range 60 {
		if raw = shell(t, "journalctl -u caddy.service -o cat"); strings.Contains(raw, "[shop.example.com]") && strings.Contains(raw, "[my.shop.example.com]") && strings.Contains(raw, "will retry") {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	reader := func(s site.Site) *siteReader {
		return &siteReader{m: SiteManager{host: production}, site: s, names: namesOf(s.ID, sites), hidden: strings.NewReplacer(),
			files: []inventory.SiteLogs{{SiteID: s.ID, Days: 14, Writing: true}, {SiteID: s.ID, Errors: true, Days: 14, Writing: true}}}
	}
	show := func(rows []logRow) string {
		var b strings.Builder
		for _, r := range rows {
			fmt.Fprintln(&b, r.at.Format(time.RFC3339Nano), r.source, r.status, r.text)
		}
		return b.String()
	}
	access := rowsBetween(t, reader(shop), management.AccessLogs, started)
	if len(access) != 1 || access[0].status != "200" || !strings.HasPrefix(access[0].text, "127.0.0.1 GET /password-reset · 5 B · ") {
		t.Error(show(access))
	}
	access = rowsBetween(t, reader(down), management.AccessLogs, started)
	if len(access) != 1 || access[0].status != "502" || !strings.HasPrefix(access[0].text, "127.0.0.1 GET /store · 0 B · ") {
		t.Error(show(access), shell(t, "cat "+routing.AccessLog(down.ID)))
	}
	failed := rowsBetween(t, reader(down), management.ErrorLogs, started)
	if len(failed) != 1 || failed[0].status != "502" || !strings.Contains(failed[0].text, "GET /store · ") || !strings.Contains(failed[0].text, "refused") {
		t.Error(show(failed))
	}
	for _, s := range sites {
		lines := show(rowsBetween(t, reader(s), management.CaddyLogs, started))
		t.Logf("%s\n%s", s.Domain, lines)
		// Of the lines with a name in what is shown, each has its own.
		wrong := map[string]string{open.ID: "my.shop", beside.ID: "[shop.example.com]"}[s.ID]
		if lines == "" || wrong != "" && (strings.Contains(lines, wrong) || !strings.Contains(lines, "will retry")) || strings.Contains(lines, "private") {
			t.Errorf("%s: %s", s.Domain, lines)
		}
	}
	if t.Failed() {
		t.Log(raw)
	}
	// The user caddy may put anything into its folder.
	path := routing.AccessLog(shop.ID)
	shell(t, "systemctl stop caddy; rm "+path+"; runuser -u caddy -- ln -s /etc/shadow "+path)
	sources, _ := reader(shop).sources(management.AccessLogs)
	if err = sources[0](t.Context(), logWindow{until: time.Now()}, func(logRow) error { return nil }); err == nil {
		t.Error("followed a link")
	}
}

func TestRealContainerLogs(t *testing.T) {
	logGuest(t)
	id := strings.TrimSpace(shell(t, `cd /root; tar -c say | docker import - say:1 >/dev/null; docker run -d --network=none --log-driver=local --log-opt=max-size=5m --log-opt=max-file=2 say:1 /say`))
	shell(t, "docker wait "+id)
	d, err := engine.Local()
	must(t, err)
	defer d.Close()
	s := site.Site{Candidate: site.Candidate{ContainerID: id}}
	read := func(since, until time.Time, each func(engine.LogLine) error) error {
		return d.LogRows(t.Context(), s, nil, since, until, []string{"hidden-value"}, each)
	}
	var lines []engine.LogLine
	must(t, read(time.Time{}, time.Now(), func(l engine.LogLine) error { lines = append(lines, l); return nil }))
	var text bytes.Buffer
	for _, l := range lines {
		fmt.Fprintln(&text, l.Stderr, l.Text)
	}
	if len(lines) != 1002 || lines[0].Text != "line 0" || !strings.Contains(text.String(), "true failed\n") || !strings.Contains(text.String(), "false [redacted]\n") {
		t.Fatal(len(lines), text.String())
	}
	middle := lines[500].Time
	before, after := 0, 0
	must(t, read(time.Time{}, middle, func(engine.LogLine) error { before++; return nil }))
	must(t, read(middle, time.Now(), func(engine.LogLine) error { after++; return nil }))
	if before != 500 || after != 502 {
		t.Fatal(before, after)
	}
	if err = read(time.Time{}, time.Now(), func(engine.LogLine) error { return errLogEnd }); err != errLogEnd {
		t.Fatal(err)
	}
	shell(t, "docker rm "+id)
	if err = read(time.Time{}, time.Now(), func(engine.LogLine) error { return nil }); err == nil {
		t.Fatal("read a container that is gone")
	}
}
