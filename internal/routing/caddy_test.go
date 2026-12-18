// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

func route(name string, port uint16) site.Site {
	return site.Site{Spec: site.Spec{Domain: name, Health: "/"}, Revision: 1, Mode: "local", Active: site.Candidate{Port: port}}
}

func TestRender(t *testing.T) {
	a, b := route("a.test", 32000), route("b.test", 32001)
	config, err := Render([]site.Site{a, b})
	if err != nil {
		t.Fatal(err)
	}
	other, err := Render([]site.Site{b, a})
	if err != nil || !bytes.Equal(config.File, other.File) || !strings.Contains(string(config.File), Bootstrap) || bytes.Count(config.File, []byte("tls internal")) != 2 {
		t.Fatal("unexpected local routes")
	}
	if CheckMode("x.test", "public") == nil || CheckMode("x.keelstead.dev", "local") == nil || CheckMode("not-a-domain", "public") == nil {
		t.Fatal("unexpected visibility")
	}
	a.Mode = "public"
	a.Domain = "app.keelstead.dev"
	config, err = Render([]site.Site{a})
	if err != nil || !strings.Contains(string(config.File), "https://app.keelstead.dev {") || strings.Contains(string(config.File), "tls internal") {
		t.Fatal("unexpected public configuration")
	}
}

func TestConfigPreservesEditsAndRejectedFiles(t *testing.T) {
	dir := t.TempDir()
	c := Caddy{path: filepath.Join(dir, "Caddyfile"), backup: filepath.Join(dir, "before")}
	before := []byte(Bootstrap)
	if err := os.WriteFile(c.path, before, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(c.path, 0644); err != nil {
		t.Fatal(err)
	}
	c.reload = func(context.Context) error { t.Fatal("unexpected reload"); return nil }
	c.validate = func(context.Context, string) error { return errors.New("invalid") }
	if c.Install(t.Context(), Config{File: before}, Config{File: []byte("reject")}, false) == nil {
		t.Fatal("invalid config accepted")
	}
	for _, path := range []string{c.path, c.backup} {
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, before) {
			t.Fatal("previous file lost")
		}
	}
	if err := os.WriteFile(c.path, []byte("manual edit"), 0644); err != nil {
		t.Fatal(err)
	}
	if c.Install(t.Context(), Config{File: before}, Config{File: []byte("reject")}, true) == nil {
		t.Fatal("ignored manual edit")
	}
	if got, err := os.ReadFile(c.path); err != nil || string(got) != "manual edit" {
		t.Fatal("overwrote operator changes")
	}
}

// Run only in a disposable network namespace with an isolated Caddy home.
func TestIsolatedCaddy(t *testing.T) {
	if os.Getenv("KEELSTEAD_TEST_CADDY") != "1" {
		t.Skip("requires isolated loopback and Caddy")
	}
	interfaces, err := net.Interfaces()
	if err != nil || len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 {
		t.Fatal("expected only a loopback interface")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	path := filepath.Join(home, "Caddyfile")
	if err = os.WriteFile(path, []byte(Bootstrap), 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	tlsAddr := tlsOrigin(t, home)
	cmd := exec.CommandContext(ctx, "caddy", "run", "--config", path)
	var log bytes.Buffer
	cmd.Stderr = &log
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() {
			t.Log(log.String())
		}
	}()
	for i := 0; i < 100; i++ {
		if resp, err := http.Get("http://127.0.0.1:8080"); err == nil {
			resp.Body.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	run := func(ctx context.Context, args ...string) error {
		output, err := exec.CommandContext(ctx, "caddy", args...).CombinedOutput()
		if err != nil {
			t.Log(string(output))
		}
		return err
	}
	reload := func(ctx context.Context) error { return run(ctx, "reload", "--config", path, "--force") }
	c := Caddy{path: path, backup: path + ".previous", ca: filepath.Join(home, "caddy/pki/authorities/local/root.crt"),
		validate: func(ctx context.Context, file string) error {
			return run(ctx, "validate", "--config", file, "--adapter", "caddyfile")
		}, reload: reload}
	backend := func() uint16 {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Keelstead-Revision", "bogus")
			fmt.Fprint(w, "neighbor")
		}))
		t.Cleanup(srv.Close)
		return uint16(srv.Listener.Addr().(*net.TCPAddr).Port)
	}
	verify := func(s site.Site) {
		for i := 0; i < 40; i++ {
			if err = c.Verify(ctx, s); err == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal(err)
	}
	// Exercise just the HTTP listener inside the isolated namespace, without ACME.
	redirect := Config{File: []byte(Bootstrap + redirectBlock("demo.example.org"))}
	boot := Config{File: []byte(Bootstrap)}
	if err = c.Install(ctx, boot, redirect, false); err != nil {
		t.Fatal(err)
	}
	client := http.Client{Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1/folder/a%20b?q=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "demo.example.org"
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 308 || resp.Header.Get("Location") != "https://demo.example.org/folder/a%20b?q=1" {
		t.Fatal(resp.StatusCode, resp.Header)
	}
	if err = c.Install(ctx, redirect, boot, false); err != nil {
		t.Fatal(err)
	}
	a, b := route("first.test", backend()), route("other.test", backend())
	b.EnvironmentName = "staging"
	root := filepath.Join(home, "keelstead")
	active, err := render([]site.Site{a, b}, root)
	if err != nil {
		t.Fatal(err)
	}
	first, err := render([]site.Site{a}, root)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Install(ctx, Config{File: []byte(Bootstrap)}, first, false); err != nil {
		t.Fatal(err)
	}
	if err = c.Install(ctx, first, active, false); err != nil {
		t.Fatal(err)
	}
	verify(a)
	verify(b)
	next := a
	next.Active.Port = backend()
	next.Revision++
	changed, err := render([]site.Site{next, b}, root)
	if err != nil {
		t.Fatal(err)
	}
	c.reload = func(context.Context) error { return errors.New("injected reload failure") }
	extra, err := render([]site.Site{a, b, route("new.test", backend())}, root)
	if err != nil {
		t.Fatal(err)
	}
	if c.Install(ctx, active, extra, false) == nil {
		t.Fatal("missed reload failure")
	}
	verify(a)
	verify(b)
	c.reload = reload
	if err = c.Install(ctx, extra, active, true); err != nil {
		t.Fatal(err)
	}
	c.reload = func(context.Context) error { t.Fatal("reloaded for a backend switch"); return nil }
	// Exercise promotion checks and marker switches under neighboring traffic.
	// Verify opens a fresh TLS connection each time. Never retry a failed probe.
	func() {
		stop := make(chan struct{})
		done := make(chan int)
		go func() {
			n := 0
			defer func() { done <- n }()
			for {
				select {
				case <-stop:
					return
				case <-time.After(3 * time.Millisecond):
				}
				if e := c.Verify(ctx, b); e != nil {
					t.Errorf("neighboring HTTPS failed: %v", e)
					return
				}
				n++
			}
		}()
		defer func() {
			close(stop)
			n := <-done
			if n == 0 {
				t.Error("no neighboring HTTPS traffic")
			}
			t.Logf("%d fresh neighboring HTTPS connections during 11 backend switches", n)
		}()
		from, to := active, changed
		source, target := a, next
		for range 11 {
			for _, s := range []site.Site{source, b} {
				if err = c.Check(ctx, from, s); err != nil {
					t.Fatal(err)
				}
				if err = c.Verify(ctx, s); err != nil {
					t.Fatal(err)
				}
			}
			if err = c.Install(ctx, from, to, false); err != nil {
				t.Fatal(err)
			}
			if err = c.Verify(ctx, target); err != nil {
				t.Fatal(err)
			}
			from, to = to, from
			source, target = target, source
		}
	}()
	verify(next)
	verify(b)
	if c.Verify(ctx, a) == nil {
		t.Fatal("accepted stale revision")
	}
	if err = c.Install(ctx, changed, active, true); err != nil {
		t.Fatal(err)
	}
	verify(a)
	verify(b)
	a.Stopped = true
	stopped, err := render([]site.Site{a, b}, root)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Install(ctx, active, stopped, false); err != nil {
		t.Fatal(err)
	}
	verify(a)
	verify(b)
	if err = c.Install(ctx, stopped, active, false); err != nil {
		t.Fatal(err)
	}
	a.Stopped = false
	verify(a)
	// Restore an offline target and prove that the neighbor still serves.
	c.reload = reload
	unavailable := a
	unavailable.Active.Port = 1
	offline, err := render([]site.Site{unavailable, b}, root)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Install(ctx, active, offline, true); err != nil {
		t.Fatal(err)
	}
	if c.Verify(ctx, unavailable) == nil {
		t.Fatal("offline backend passed health check")
	}
	if err = c.Confirm(ctx, offline, unavailable); err != nil {
		t.Fatal(err)
	}
	verify(b)
	if err = c.Install(ctx, offline, active, true); err != nil {
		t.Fatal(err)
	}
	verify(a)
	// Exercise the adapted Caddyfile, since successful validation alone
	// cannot detect a rewrite that sends HTML for missing assets.
	c.reload = reload
	s := site.Site{ID: "5b236508-44c4-4abe-bb3a-7abed22cee92", Spec: site.Spec{Domain: "spa.test", Type: "static", SPA: true, Health: "/"}, Revision: 1, Mode: "local"}
	s.EnvironmentName = "staging"
	s.Active.Digest = strings.Repeat("a", 64)
	index := []byte("SPA index")
	s.Active.IndexHash = fmt.Sprintf("%x", sha256.Sum256(index))
	dir, err := static.Directory(home, s.ID, s.Active.Digest)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir+"/public", 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(dir+"/public/index.html", index, 0644); err != nil {
		t.Fatal(err)
	}
	mix, err := render([]site.Site{a, b, s}, root)
	if err != nil {
		t.Fatal(err)
	}
	mix.File = bytes.ReplaceAll(mix.File, []byte(static.Root), []byte(home))
	// Serve the previous literal format first, then exercise a real
	// single-reload conversion. Repeating the upgrade must be a no-op.
	mix.previous.File = bytes.ReplaceAll(mix.previous.File, []byte(static.Root), []byte(home))
	require(t, c.Install(ctx, active, *mix.previous, false))
	verify(s)
	loads := 0
	c.reload = func(ctx context.Context) error { loads++; return reload(ctx) }
	require(t, c.Check(ctx, mix, s))
	require(t, c.Install(ctx, mix, mix, false))
	require(t, c.Install(ctx, mix, mix, false))
	if loads != 1 {
		t.Fatal("unexpected migration reload count", loads)
	}
	c.reload = reload
	verify(s)
	s.Health = "/orders/42"
	verify(s)
	for _, path := range []string{"/app.js", "/missing.css", "/assets/missing", "/_nuxt/missing"} {
		s.Health = path
		if c.Verify(ctx, s) == nil {
			t.Fatalf("SPA fallback hid missing asset %s", path)
		}
	}
	verify(a)
	verify(b)
	s.Health = "/"
	exerciseDirect(t, c, home, tlsAddr, mix, a, b, s, verify)
	out, err := exec.Command("ss", "-ltn").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "LISTEN") && !strings.Contains(line, "127.0.0.1:") {
			t.Fatal("unexpected listener", line)
		}
	}
}

func TestPersistentTarget(t *testing.T) {
	dir := t.TempDir()
	c := Caddy{path: filepath.Join(dir, "Caddyfile")}
	a := route("sample.test", 31000)
	old, err := render([]site.Site{a}, dir)
	if err != nil {
		t.Fatal(err)
	}
	a.Revision++
	a.Active.Port++
	next, err := render([]site.Site{a}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(c.path, old.File, 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(c.path, 0644); err != nil {
		t.Fatal(err)
	}
	mask := syscall.Umask(0077)
	err = c.switchTarget(nil, old.Targets, false)
	syscall.Umask(mask)
	if err != nil {
		t.Fatal(err)
	}
	info, e := os.Stat(filepath.Join(dir, "keelstead", a.Domain, old.Targets[a.Domain]))
	if e != nil || info.Mode().Perm() != 0644 {
		t.Fatal("Caddy cannot read marker with restrictive umask", e)
	}
	if err = c.Install(t.Context(), old, next, false); err != nil {
		t.Fatal(err)
	}
	if err = c.Install(t.Context(), old, next, false); !errors.Is(err, ErrUntouched) {
		t.Fatal("ignored stale backend")
	}
	if err = c.Install(t.Context(), old, next, true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "keelstead", a.Domain)
	if err = os.WriteFile(filepath.Join(path, "unexpected.live"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err = c.Install(t.Context(), next, old, true); !errors.Is(err, ErrUntouched) {
		t.Fatal("overwrote unrecognized targets")
	}
	if _, err = os.Stat(filepath.Join(path, "31001-2.live")); err != nil {
		t.Fatal(err)
	}
}

func TestConfirmUsesCommittedTargetWithoutHTTP(t *testing.T) {
	root := t.TempDir()
	s := route("down.test", 12345)
	cfg, err := Render([]site.Site{s})
	if err != nil {
		t.Fatal(err)
	}
	loads := 0
	c := Caddy{path: filepath.Join(root, "Caddyfile"), validate: func(context.Context, string) error { return nil }, reload: func(context.Context) error { loads++; return nil }}
	if err = replace(c.path, cfg.File, 0644, nil); err != nil {
		t.Fatal(err)
	}
	if err = c.switchTarget(nil, cfg.Targets, false); err != nil {
		t.Fatal(err)
	}
	if err = c.Check(t.Context(), cfg, s); err != nil || loads != 0 {
		t.Fatal("route check must not reload", err, loads)
	}
	if err = c.Confirm(t.Context(), cfg, s); err != nil {
		t.Fatal(err)
	}
	if err = c.switchTarget(cfg.Targets, map[string]string{s.Domain: "12345-2.live"}, false); err != nil {
		t.Fatal(err)
	}
	if c.Check(t.Context(), cfg, s) == nil || c.Confirm(t.Context(), cfg, s) == nil || loads != 1 {
		t.Fatal("accepted unrelated route")
	}
}

func TestPublicRedirectUpgrade(t *testing.T) {
	pub := route("public.example.org", 32000)
	pub.Mode = "public"
	cfg, err := Render([]site.Site{pub, route("private.test", 32001)})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(cfg.File, []byte("redir https://public.example.org{uri} 308")) || bytes.Contains(cfg.File, []byte("http://private.test")) {
		t.Fatal("incorrect redirect scope")
	}
	root := t.TempDir()
	reloaded := false
	c := Caddy{path: filepath.Join(root, "Caddyfile"), backup: filepath.Join(root, "old"), validate: func(context.Context, string) error { return nil }, reload: func(context.Context) error { reloaded = true; return nil }}
	if err = replace(c.path, cfg.legacy, 0644, nil); err != nil {
		t.Fatal(err)
	}
	if err = c.Install(t.Context(), cfg, cfg, false); err != nil || !reloaded {
		t.Fatal("legacy upgrade", err)
	}
	b, err := checked(c.path)
	if err != nil || !bytes.Equal(b, cfg.File) {
		t.Fatal("startup missing redirect")
	}
}

func TestStagingHeadersUpgrade(t *testing.T) {
	live := route("www.example.org", 39000)
	live.Mode = "public"
	preview := route("stage.test", 39001)
	orig, err := Render([]site.Site{live, preview})
	if err != nil {
		t.Fatal(err)
	}
	preview.EnvironmentName = "staging"
	cfg, err := Render([]site.Site{live, preview})
	if err != nil || !cfg.matches(orig.File) || cfg.matches(append(orig.File, ' ')) {
		t.Fatal("old staging file or operator edit mishandled", err)
	}
	if bytes.Count(cfg.File, []byte(previewOptions)) != 1 || !strings.Contains(string(cfg.File), "connect-src 'self'") {
		t.Fatal("unexpected preview policy")
	}
	live.EnvironmentName = "staging"
	if _, err = Render([]site.Site{live}); err == nil {
		t.Fatal("rendered public preview")
	}
}
