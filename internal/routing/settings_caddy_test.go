// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// adapted is the configuration that Caddy itself reads from the file.
func (l *caddyLab) adapted(sites ...site.Site) (string, error) {
	l.Helper()
	cfg, err := Render(sites)
	require(l.T, err)
	path := filepath.Join(l.TempDir(), "Caddyfile")
	require(l.T, os.WriteFile(path, cfg.File, 0644))
	out, err := exec.CommandContext(l.Context(), "caddy", "adapt", "--config", path, "--adapter", "caddyfile").Output()
	if err != nil {
		return "", err
	}
	var plain bytes.Buffer
	require(l.T, json.Compact(&plain, out))
	return plain.String(), nil
}

// Whatever is typed into a text field is refused, or reaches Caddy as exactly
// that text in exactly one place. It never becomes syntax, a placeholder or a
// setting of another site. The checks of the dashboard run first, as always.
func TestCaddyHostileFields(t *testing.T) {
	l := newCaddyLab(t)
	const harmless = "/zharmless"
	fields := map[string]struct {
		sample string
		set    func(*management.RoutingDocument, string)
	}{
		"redirect path": {harmless, func(d *management.RoutingDocument, v string) {
			d.Rules = []management.RoutingRule{{Type: "Redirect", Path: v, Dest: "/ok", Code: "302"}}
		}},
		"redirect destination": {harmless, func(d *management.RoutingDocument, v string) {
			d.Rules = []management.RoutingRule{{Type: "Redirect", Path: "/ok", Dest: v, Code: "302"}}
		}},
		"rewrite path": {harmless, func(d *management.RoutingDocument, v string) {
			d.Rules = []management.RoutingRule{{Type: "Rewrite", Path: v, Dest: "/ok"}}
		}},
		"rewrite destination": {harmless, func(d *management.RoutingDocument, v string) {
			d.Rules = []management.RoutingRule{{Type: "Rewrite", Path: "/ok", Dest: v}}
		}},
		"request header": {"X-Zharmless", func(d *management.RoutingDocument, v string) {
			d.Headers = []management.RoutingHeader{{Type: "Request", Name: v, Value: "ok"}}
		}},
		"response header": {"X-Zharmless", func(d *management.RoutingDocument, v string) {
			d.Headers = []management.RoutingHeader{{Type: "Response", Name: v, Value: "ok"}}
		}},
		"request value": {"zharmless", func(d *management.RoutingDocument, v string) {
			d.Headers = []management.RoutingHeader{{Type: "Request", Name: "X-Ok", Value: v}}
		}},
		"response value": {"zharmless", func(d *management.RoutingDocument, v string) {
			d.Headers = []management.RoutingHeader{{Type: "Response", Name: "X-Ok", Value: v}}
		}},
	}
	hostile := []string{
		"/", "/*", "/a/*", "/a*", "/A", "/a.b_c-d", "/-", "/...", "/a//b", "//evil.example", "/\\evil.example", "/../a", "/.env", "/a%2fb", "/a?b=c", "/a#b", "/a b",
		"https://evil.example", "https://evil.example/", "@site", "*", "path", "not", "{", "}", "{}", "{$HOME}", "{$HOME:x}", "{env.HOME}", "{file./etc/passwd}", "{http.request.header.Cookie}",
		"/{http.request.host}", "`x`", "\"x\"", "x\" {", "'", "\\", "\\\"", "<<EOF", "x\ny", "x\n}\nimport /etc/passwd\n{", "x\r\nSet-Cookie: a=b", "\x00", "\t", " x ", "#", "x #y", "é", "\u2028", "\u202e",
		"X-A", "+X-A", "-X-A", "?X-A", ">X-A", "X-", "X-A:", "X-A X-B", "Host", "Cookie", "Set-Cookie", "Authorization", "X-Forwarded-For", "X-Real-IP", "X-Keelstead-Release", "Content-Length", "Transfer-Encoding", "Connection", "Location",
		"max-age=0, private; a=(b) c/d:e", "geolocation=(), camera=()", "--", "-", "0", "true", "off", "import", "reverse_proxy 127.0.0.1:1", strings.Repeat("a", 5000), "/" + strings.Repeat("a", 5000),
	}
	usual := management.RoutingOf(site.NewRouting(false), 301, "docker")
	near := settings(route("near.test", 32001))
	near.ID, near.Route.Certificates = privateID, nil
	shop := func(d management.RoutingDocument) (site.Site, error) {
		rules, code, err := d.Settings("docker", "/up")
		s := route("shop.test", 32000)
		s.ID, s.Health = importedID, "/up"
		s.Route = &site.Route{Code: code, Names: []site.Name{{Name: "www.shop.test"}}, Rules: rules}
		return s, err
	}
	accepted := 0
	for name, field := range fields {
		d := usual
		field.set(&d, field.sample)
		s, err := shop(d)
		require(t, err)
		sample, err := l.adapted(s, near)
		require(t, err)
		if n := strings.Count(sample, field.sample); n < 1 {
			t.Fatal("the field is not used:", name)
		}
		for _, value := range hostile {
			d = usual
			field.set(&d, value)
			if s, err = shop(d); err != nil {
				continue
			}
			accepted++
			got, err := l.adapted(s, near)
			if err != nil {
				t.Errorf("%s %.60q breaks the file of every site: %v", name, value, err)
				continue
			}
			// The same configuration as with a harmless value, but for the value.
			quoted, _ := json.Marshal(value)
			want := strings.ReplaceAll(sample, field.sample, string(quoted[1:len(quoted)-1]))
			if got != want && !sameButCase(got, want) {
				t.Errorf("%s %.60q changes more than its field", name, value)
			}
			if strings.ContainsAny(value, "{}`\"\\\r\n\x00") {
				t.Errorf("%s accepted %.60q", name, value)
			}
		}
	}
	if accepted < len(fields) {
		t.Fatal("only", accepted, "values were tried")
	}
	t.Log("accepted values:", accepted)
}

// sameButCase allows Caddy its own spelling of a header or a path matcher.
func sameButCase(a, b string) bool { return strings.EqualFold(a, b) }

// Every value of the document that this release connects loads in Caddy, and
// the view matches the file that Caddy uses.
func TestCaddyDocuments(t *testing.T) {
	l := newCaddyLab(t)
	port := echoServer(t, "one")
	s := route("shop.test", port)
	s.ID = importedID
	l.install(nil, []site.Site{s})
	l.until(func() error { return l.Verify(t.Context(), s) })
	limits := []*int{nil, new(int), new(int)}
	*limits[1], *limits[2] = 1, 4096
	now := s
	for _, d := range []func(*management.RoutingDocument){
		func(d *management.RoutingDocument) { *d = management.RoutingOf(site.NewRouting(false), 301, "docker") },
		func(d *management.RoutingDocument) { d.Compression = "gzip"; d.Limit = limits[1] },
		func(d *management.RoutingDocument) { d.Compression = "Zstandard + gzip"; d.Limit = limits[2] },
		func(d *management.RoutingDocument) { d.HTTPS, d.RealIP, d.Forward = false, true, true },
		func(d *management.RoutingDocument) { d.Access, d.Format, d.Keep = true, "Console", 1 },
		func(d *management.RoutingDocument) { d.Access, d.Format, d.Keep = true, "JSON", 365 },
		func(d *management.RoutingDocument) {
			for range site.MaxRules {
				d.Rules = append(d.Rules, management.RoutingRule{Type: "Redirect", Path: "/" + strings.Repeat("r", len(d.Rules)+1), Dest: "/ok", Code: "307"})
			}
			for range site.MaxHeaders {
				d.Headers = append(d.Headers, management.RoutingHeader{Type: "Response", Name: "X-" + strings.Repeat("h", len(d.Headers)+1), Value: "ok"})
			}
		},
	} {
		doc := management.RoutingOf(nil, 0, "docker")
		d(&doc)
		rules, code, err := doc.Settings("docker", "/")
		require(t, err)
		next := s
		next.Route = &site.Route{Rules: rules, Code: code}
		next.Route = next.Route.Clean()
		before, err := Render([]site.Site{now})
		require(t, err)
		after, err := Render([]site.Site{next})
		require(t, err)
		loads := l.loads
		require(t, l.Try(t.Context(), after))
		if l.loads != loads || !l.uses(before) {
			t.Fatal("a check changed the configuration")
		}
		require(t, l.Install(t.Context(), before, after, false))
		l.until(func() error { return errors.Join(l.Verify(t.Context(), next), l.VerifyRules(t.Context(), next)) })
		if got := strings.Join(realBlocks(t, []site.Site{next}), "\n\n"); got == "" {
			t.Fatal("nothing to compare")
		} else if lines, err := View([]site.Site{next}, next.ID); err != nil || !strings.Contains(strings.Join(lines, "\n"), blocksOf(got)[0]) {
			t.Fatal("the view differs", err)
		}
		now = next
	}
	// Only a public name has a plain address. It leads to HTTPS, or answers
	// itself when HTTPS only is off, and then with the same rules.
	public := s
	public.Domain, public.Mode = "shop.example.com", "public"
	for _, plain := range []bool{false, true} {
		next := public
		next.Route = &site.Route{Rules: &site.Routing{Format: 1, HTTP: plain, Redirects: []site.Redirect{{From: "/a", To: "/b", Code: 302}}}}
		l.install([]site.Site{now}, []site.Site{next})
		want := map[bool]map[string]string{false: {"/x": "308 https://shop.example.com/x", "/a": "308 https://shop.example.com/a"}, true: {"/x": "200 ", "/a": "302 /b"}}
		l.until(func() error {
			for path, answer := range want[plain] {
				if resp, _ := l.ask("GET", "http://shop.example.com:80"+path, nil); fmt.Sprint(resp.StatusCode, " ", resp.Header.Get("Location")) != answer {
					return fmt.Errorf("%s: %s %s", path, resp.Status, resp.Header.Get("Location"))
				}
			}
			return nil
		})
		now = next
	}
}

func (l *caddyLab) uses(c Config) bool {
	l.Helper()
	raw, err := os.ReadFile(l.path)
	require(l.T, err)
	return bytes.Equal(raw, c.File)
}

// A reload that fails leaves the old configuration in use and in the file.
func TestCaddyFailedReload(t *testing.T) {
	l := newCaddyLab(t)
	s := route("shop.test", echoServer(t, "one"))
	s.ID = importedID
	l.install(nil, []site.Site{s})
	l.until(func() error { return l.Verify(t.Context(), s) })
	next := s
	next.Route = &site.Route{Rules: &site.Routing{Format: 1, Redirects: []site.Redirect{{From: "/a", To: "/b", Code: 302}}, Logs: &site.AccessLog{Format: "json", Days: 7}}}
	before, err := Render([]site.Site{s})
	require(t, err)
	after, err := Render([]site.Site{next})
	require(t, err)

	// A folder is in the place of the log, so Caddy itself refuses.
	log := AccessLog(s.ID)
	require(t, os.RemoveAll(log))
	require(t, os.Mkdir(log, 0755))
	t.Cleanup(func() { os.RemoveAll(log) })
	if err = l.Try(t.Context(), after); !errors.Is(err, ErrRejected) {
		t.Fatal("the check", err)
	}
	if err = l.Install(t.Context(), before, after, false); err == nil {
		t.Fatal("installed")
	}
	works := func() {
		t.Helper()
		if resp, _ := l.ask("GET", "https://shop.test:8443/a", nil); resp.StatusCode != 200 || !l.uses(before) {
			t.Fatal("not the old configuration", resp.StatusCode)
		}
	}
	works()

	// The check passes and only the reload fails.
	reload := l.reload
	l.reload = func(ctx context.Context) error { return errors.New("reload failed") }
	require(t, os.RemoveAll(log))
	require(t, l.Try(t.Context(), after))
	if err = l.Install(t.Context(), before, after, false); err == nil {
		t.Fatal("installed")
	}
	l.reload = reload
	require(t, l.Restore(t.Context(), after, before, s))
	works()
	require(t, l.Install(t.Context(), before, after, false))
	l.until(func() error { return l.VerifyRules(t.Context(), next) })
}
