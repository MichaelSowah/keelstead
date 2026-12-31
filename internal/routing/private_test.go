// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

const (
	privateName = "site-3f9a1c20.localhost"
	privateID   = "11111111-1111-4111-8111-000000000018"
)

func privateRoute(name string, port uint16) site.Site {
	s := route(name, port)
	s.ID, s.Private = privateID, true
	return s
}

// A private site never appears in the configuration visitors use, whatever
// else is recorded for it.
func TestPrivateSiteHasNoPublicAddress(t *testing.T) {
	online := route("shop.test", 30001)
	want, err := Render([]site.Site{online})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Render([]site.Site{online, privateRoute(privateName, 30002)})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.File, want.File) || got.Targets[privateName] != "30002-1.live" || len(got.Targets) != 2 {
		t.Fatal(string(got.File), got.Targets)
	}
	if off := (Management{}).render(got); !bytes.Equal(off.File, want.File) {
		t.Fatal("a private site is reachable without the dashboard")
	}
	for name, s := range map[string]site.Site{
		"public name":       privateRoute("shop.example.com", 30002),
		"test name":         privateRoute("blog.test", 30002),
		"dashboard name":    privateRoute("ks-"+apiID+".localhost", 30002),
		"public mode":       {ID: "b", Private: true, Mode: "public", Revision: 1, Spec: site.Spec{Domain: privateName, Type: "php", Port: 8080, Health: "/"}, Active: site.Candidate{Port: 30002}},
		"no backend":        privateRoute(privateName, 0),
		"no longer private": route(privateName, 30002),
		"no site ID":        {Private: true, Mode: "local", Revision: 1, Spec: site.Spec{Domain: privateName, Type: "php", Port: 8080, Health: "/"}, Active: site.Candidate{Port: 30002}},
		"proxy":             {ID: filesID, Private: true, Mode: "local", Revision: 1, Spec: site.Spec{Domain: privateName, Type: "proxy", Health: "/"}},
	} {
		if _, err := Render([]site.Site{online, s}); err == nil {
			t.Fatal(name)
		}
	}
	first := privateRoute(privateName, 30002)
	first.Revision = 0
	if got, err = Render([]site.Site{online, first}); err != nil || len(got.Targets) != 1 || len(got.private) != 0 {
		t.Fatal(err, got.Targets)
	}
}

func TestPrivateSiteIsGuarded(t *testing.T) {
	m := Management{ID: apiID}
	online := []site.Site{route("shop.test", 30001)}
	base, err := Render(online)
	if err != nil {
		t.Fatal(err)
	}
	without := m.render(base)
	cfg, err := Render(append(online, privateRoute("site-bbbbbbbb.localhost", 30003), privateRoute(privateName, 30002)))
	if err != nil {
		t.Fatal(err)
	}
	with := m.render(cfg)
	file := string(with.File)
	if with.priorAPI != nil || with.previous != nil || with.legacy != nil || with.matches(without.File) {
		t.Fatal("an older configuration can pass for one with a private site")
	}
	// Everything that exists already stays byte for byte the same.
	rest := strings.TrimPrefix(string(without.File), globalOptions)
	if !strings.HasPrefix(file, privateOptions+rest) {
		t.Fatal(file)
	}
	blocks := strings.TrimPrefix(file, privateOptions+rest)
	if strings.Count(blocks, "https://") != 2 || strings.Index(blocks, privateName) > strings.Index(blocks, "site-bbbbbbbb.localhost") {
		t.Fatal(blocks)
	}
	for _, block := range strings.SplitAfter(strings.TrimSpace(blocks), "\n}\n") {
		order := []string{":9443 {", "bind 127.0.0.1", "tls internal", "@pages not path " + site.PreviewPath, "header @pages {", "Cross-Origin-Opener-Policy same-origin-allow-popups", "{http.request.hostport}", "{http.request.tls.server_name}", "@worker header Service-Worker *", "respond @worker 403", "@entry path " + site.PreviewPath,
			"forward_auth unix/", "uri /check", "header_up X-Keelstead-Site " + privateID, "request_header Cookie", "file {", "reverse_proxy 127.0.0.1:{backend}", "stream_timeout 60s"}
		last := -1
		for _, part := range order {
			at := strings.Index(block, part)
			if at <= last {
				t.Fatalf("%q is missing or out of order in\n%s", part, block)
			}
			last = at
		}
	}
	for _, part := range []string{"servers 127.0.0.1:9443 {", "protocols h1 h2", "read_body 60s", "write 60s"} {
		if strings.Count(file, part) != 1 {
			t.Fatal(part)
		}
	}
	golden, err := os.ReadFile("testdata/private.caddy")
	if err != nil || !bytes.Equal(golden, with.File) {
		t.Fatalf("%v\n%s", err, file)
	}
}

// The first private site changes the startup file, and the last one leaving
// restores it. Turning the dashboard off removes every private address.
func TestPrivateSiteLifecycle(t *testing.T) {
	c, base, _ := managementFixture(t)
	ctx := t.Context()
	if err := c.Toggle(ctx, base, apiID, true, socketOK); err != nil {
		t.Fatal(err)
	}
	clean, err := os.ReadFile(c.path)
	if err != nil {
		t.Fatal(err)
	}
	s := privateRoute(privateName, 30002)
	next, err := Render([]site.Site{s})
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Install(ctx, base, next, false); err != nil {
		t.Fatal(err)
	}
	if err = c.Check(ctx, next, s); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(filepath.Dir(c.path), "keelstead", privateName, "30002-1.live")
	if _, err = os.Stat(live); err != nil {
		t.Fatal(err)
	}
	guarded, _ := os.ReadFile(c.path)
	if err = c.Toggle(ctx, next, apiID, false, socketOK); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(c.path); bytes.Contains(raw, []byte(privateName)) || bytes.Contains(raw, []byte("9443")) {
		t.Fatal(string(raw))
	}
	if err = c.Check(ctx, next, s); err != nil {
		t.Fatal(err)
	}
	if err = c.Toggle(ctx, next, apiID, true, socketOK); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(c.path); !bytes.Equal(raw, guarded) {
		t.Fatal(string(raw))
	}
	if err = c.Install(ctx, next, base, false); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(c.path); !bytes.Equal(raw, clean) {
		t.Fatal(string(raw))
	}
	// A block that is gone or changed is not accepted as this server's own.
	if c.Check(ctx, next, s) == nil {
		t.Fatal("accepted a file without the guard")
	}
}

// A site that gets another name moves in the list of all sites. The file must
// stay the same, or Keelstead would not recognize its own.
func TestRenderIgnoresTheOrderOfSites(t *testing.T) {
	var sites []site.Site
	for i, name := range []string{"now.test", "plain.test", "stage.test"} {
		s := route(name, uint16(30001+i))
		s.ID = fmt.Sprintf("11111111-1111-4111-8111-00000000002%d", i)
		s.Route = &site.Route{Rules: &site.Routing{Format: 2, Login: &site.Login{}, Errors: &site.ErrorLog{Days: 14}}}
		sites = append(sites, s)
	}
	want, err := Render(sites)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(sites)
	if got, err := Render(sites); err != nil || !bytes.Equal(got.File, want.File) {
		t.Fatalf("%v\n%s\n%s", err, got.File, want.File)
	}
}

// The error log of an online site stands in the options of the server, and so
// do the limits of the private address. Turning the dashboard off and on again
// must keep the one and leave no second block of options.
func TestToggleKeepsErrorLogs(t *testing.T) {
	c, base, _ := managementFixture(t)
	ctx := t.Context()
	online := route("shop.test", 30001)
	online.ID, online.Route = strings.Replace(privateID, "18", "19", 1), &site.Route{Rules: site.NewRouting(true)}
	next := base
	for _, sites := range [][]site.Site{{online}, {online, privateRoute(privateName, 30002)}} {
		from := next
		var err error
		if next, err = Render(sites); err != nil {
			t.Fatal(err)
		}
		if err = c.Install(ctx, from, next, false); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		raw, err := os.ReadFile(c.path)
		if err != nil || !strings.Contains(string(raw), "http.log.error.") || strings.Count("\n"+string(raw), "\n{\n") != 1 {
			t.Fatal(err, string(raw))
		}
		return string(raw)
	}
	plain := read()
	if err := c.Toggle(ctx, next, apiID, true, socketOK); err != nil {
		t.Fatal(err)
	}
	guarded := read()
	if !strings.Contains(guarded, privateName) {
		t.Fatal(guarded)
	}
	// The file that a deployment writes is the same, so both ways work.
	if err := c.Install(ctx, next, next, false); err != nil {
		t.Fatal(err)
	}
	if err := c.Toggle(ctx, next, apiID, false, socketOK); err != nil {
		t.Fatal(err)
	}
	if read() != plain {
		t.Fatal(read())
	}
	if err := c.Toggle(ctx, next, apiID, true, socketOK); err != nil || read() != guarded {
		t.Fatal(err, read())
	}
}

// A site going online has its public name and its guarded address at the same
// time. Either one can be taken away without touching the other, also after a
// crash that left only part of a step on disk.
func TestPrivateSiteGoesOnline(t *testing.T) {
	const name = "shop.example.org"
	s := privateRoute(privateName, 30002)
	online := route(name, 30003)
	online.ID, online.Mode, online.Revision = privateID, "public", 2
	render := func(list ...site.Site) Config {
		t.Helper()
		cfg, err := Render(list)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	before, both, after := render(s), render(online, s), render(online)
	died := errors.New("killed")
	for _, final := range []bool{true, false} {
		for _, fail := range []string{"", "validate", "reload"} {
			t.Run(map[bool]string{true: "online", false: "private"}[final]+fail, func(t *testing.T) {
				c, base, _ := managementFixture(t)
				ctx := t.Context()
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				markers := func(domain string) string {
					files, err := filepath.Glob(filepath.Join(filepath.Dir(c.path), "keelstead", domain, "*"))
					must(err)
					for i := range files {
						files[i] = filepath.Base(files[i])
					}
					return strings.Join(files, " ")
				}
				must(c.Toggle(ctx, base, apiID, true, socketOK))
				must(c.Install(ctx, base, before, false))
				private, err := os.ReadFile(c.path)
				must(err)
				must(c.Install(ctx, before, both, false))
				raw, err := os.ReadFile(c.path)
				must(err)
				if !bytes.Contains(raw, []byte("https://"+privateName+":9443 {")) || !bytes.Contains(raw, []byte("https://"+name+" {")) || markers(privateName) != "30002-1.live" || markers(name) != "30003-2.live" {
					t.Fatal(markers(privateName), markers(name), string(raw))
				}
				to, item := before, s
				if final {
					to, item = after, online
				}
				validate, reload := c.validate, c.reload
				switch fail {
				case "validate":
					c.validate = func(context.Context, string) error { return died }
				case "reload":
					c.reload = func(context.Context) error { return died }
				}
				if err = c.Restore(ctx, both, to, item); (err != nil) != (fail != "") {
					t.Fatal(err)
				}
				c.validate, c.reload = validate, reload
				must(c.Restore(ctx, both, to, item))
				raw, err = os.ReadFile(c.path)
				must(err)
				if final {
					if bytes.Contains(raw, []byte(privateName)) || markers(privateName) != "" || markers(name) != "30003-2.live" {
						t.Fatal(markers(privateName), string(raw))
					}
				} else if !bytes.Equal(raw, private) || markers(name) != "" || markers(privateName) != "30002-1.live" {
					t.Fatal(markers(name), string(raw))
				}
			})
		}
	}
}

// The guard names the exact site, so an address that passes to another site
// changes the file even when nothing else differs.
func TestPrivateAddressReuse(t *testing.T) {
	s := privateRoute(privateName, 30002)
	first, err := Render([]site.Site{s})
	if err != nil {
		t.Fatal(err)
	}
	s.ID = "22222222-2222-4222-8222-222222222222"
	second, err := Render([]site.Site{s})
	if err != nil {
		t.Fatal(err)
	}
	m := Management{ID: apiID}
	a, b := m.render(first), m.render(second)
	if b.matches(a.File) || !strings.Contains(string(b.File), "header_up X-Keelstead-Site "+s.ID+"\n") || strings.Contains(string(b.File), privateID) {
		t.Fatal(string(b.File))
	}
}

// Verify checks both halves on their own: the application answers, and the
// address turns away a request without access.
func TestVerifyPrivateSite(t *testing.T) {
	c, base, _ := managementFixture(t)
	if err := c.Toggle(t.Context(), base, apiID, true, socketOK); err != nil {
		t.Fatal(err)
	}
	healthy := http.StatusOK
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != privateName+":9443" || r.URL.Path != "/up" {
			t.Error(r.Host, r.URL)
		}
		w.WriteHeader(healthy)
	}))
	defer app.Close()
	status, guard, marker := http.StatusUnauthorized, "private", ""
	front := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != privateName+":9443" || r.TLS.ServerName != privateName || len(r.Header["Cookie"]) != 0 {
			t.Error(r.Host, r.TLS.ServerName)
		}
		w.Header().Set("X-Keelstead-Access", guard)
		if marker != "" {
			w.Header().Set("X-Keelstead-Revision", marker)
		}
		w.WriteHeader(status)
	}))
	defer front.Close()
	c.ca = filepath.Join(t.TempDir(), "root.crt")
	if err := os.WriteFile(c.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: front.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	c.previewDial = func(cfg *tls.Config) (net.Conn, error) {
		// The test certificate names example.com. Its chain is not under test.
		cfg.InsecureSkipVerify = true
		return tls.Dial("tcp", front.Listener.Addr().String(), cfg)
	}
	_, p, _ := net.SplitHostPort(app.Listener.Addr().String())
	port, _ := strconv.ParseUint(p, 10, 16)
	s := privateRoute(privateName, uint16(port))
	s.Health = "/up"
	if err := c.Verify(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct {
		name, guard, marker string
		status, healthy     int
	}{
		{"open to everyone", "private", "", 200, 200},
		{"answered by the application", "private", "1", 401, 200},
		{"another listener", "", "", 401, 200},
		{"application down", "private", "", 401, 503},
	} {
		status, guard, marker, healthy = v.status, v.guard, v.marker, v.healthy
		if c.Verify(t.Context(), s) == nil {
			t.Fatal(v.name)
		}
	}
	// The agent can be stopped while the CLI works. Nothing opens then.
	status, guard, marker, healthy = http.StatusServiceUnavailable, "private", "", 200
	if err := c.Verify(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	s.Stopped = true
	healthy = 503
	if err := c.Verify(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	// Without the dashboard there is no listener to ask.
	if err := c.Toggle(t.Context(), base, apiID, false, socketOK); err != nil {
		t.Fatal(err)
	}
	c.previewDial = func(*tls.Config) (net.Conn, error) { return nil, errors.New("closed") }
	s.Stopped, healthy = false, 200
	if err := c.Verify(t.Context(), s); err != nil {
		t.Fatal(err)
	}
}
