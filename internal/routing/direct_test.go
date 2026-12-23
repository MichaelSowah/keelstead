// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

func require(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Two names on one pinned socket exercise both SNI and Host when the
// address stays constant. Only this isolated Caddy process trusts the cert.
func tlsOrigin(t *testing.T, home string) string {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require(t, err)
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"one.example.org", "two.example.org"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	require(t, err)
	path := filepath.Join(home, "origin.pem")
	require(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600))
	t.Setenv("SSL_CERT_FILE", path)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != r.Host || r.Host == "" {
			http.Error(w, "wrong SNI", 421)
			return
		}
		w.Header().Set("X-Keelstead-Revision", "spoofed")
		fmt.Fprint(w, r.Host)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func exerciseDirect(t *testing.T, c Caddy, home, tlsAddr string, current Config, a, b, s site.Site, waitForCertificate func(site.Site)) {
	ctx := t.Context()
	proxy := site.Site{ID: "e8131482-f064-4f30-97ea-799efde64f21", Spec: site.Spec{Domain: "edge.test", Type: "proxy", Health: "/"}, Mode: "local", Revision: 1}
	origins := []site.Origin{{URL: "https://one.example.org", Address: "11.22.33.44:443"}, {URL: "https://two.example.org", Address: "11.22.33.44:443"}}
	setOrigin := func(o site.Origin) { proxy.Active.Origin = o; proxy.Active.Digest = o.Digest(proxy.Health) }
	setOrigin(origins[0])
	config := func() Config {
		cfg, err := render([]site.Site{a, b, s, proxy}, filepath.Join(home, "keelstead"))
		require(t, err)
		cfg.File = bytes.ReplaceAll(cfg.File, []byte(static.Root), []byte(home))
		// Route the test pin to a real TLS fixture inside the loopback-only
		// namespace. Production still requires a validated public IPv4 pin.
		p := cfg.pins[proxy.Domain]
		if p.scheme == "https" {
			p.address = tlsAddr
			cfg.pins[proxy.Domain] = p
		}
		return cfg
	}
	next := config()
	reload := c.reload
	loads := 0
	c.reload = func(ctx context.Context) error { loads++; return reload(ctx) }
	require(t, c.Install(ctx, current, next, false))
	if loads != 1 {
		t.Fatal("unexpected proxy hostname reload count", loads)
	}
	current = next
	waitForCertificate(proxy)
	c.reload = func(context.Context) error { t.Fatal("unexpected direct route reload"); return nil }
	pool := x509.NewCertPool()
	data, err := os.ReadFile(c.ca)
	require(t, err)
	if !pool.AppendCertsFromPEM(data) {
		t.Fatal("invalid fixture CA")
	}
	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: pool}, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", "127.0.0.1:8443")
	}}}
	check := func(domain string, bodies [2]string, expected int64) error {
		resp, err := client.Get("https://" + domain + ":8443/")
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		rev, err := strconv.ParseInt(resp.Header.Get("X-Keelstead-Revision"), 10, 64)
		if err != nil || rev < 1 || resp.StatusCode != 200 || expected != 0 && rev != expected || string(body) != bodies[(rev-1)%2] {
			return fmt.Errorf("%s status %d revision %d (expected %d), body %q", domain, resp.StatusCode, rev, expected, body)
		}
		return nil
	}
	switches := func(item *site.Site, bodies [2]string, selectRelease func(int)) {
		stop := make(chan struct{})
		done := make(chan int, 2)
		for _, neighbor := range []bool{true, false} {
			go func() {
				n := 0
				defer func() { done <- n }()
				for {
					select {
					case <-stop:
						return
					default:
					}
					var e error
					if neighbor {
						e = check(b.Domain, [2]string{"neighbor", "neighbor"}, b.Revision)
					} else {
						e = check(item.Domain, bodies, 0)
					}
					if e != nil {
						t.Error(e)
						return
					}
					n++
				}
			}()
		}
		defer func() {
			close(stop)
			n, m := <-done, <-done
			if n == 0 || m == 0 {
				t.Error("missing concurrent HTTPS traffic")
			}
			t.Logf("%s: %d concurrent HTTPS responses across 30 switches", item.Domain, n+m)
		}()
		for range 30 {
			item.Revision++
			selectRelease(int((item.Revision - 1) % 2))
			cfg := config()
			require(t, c.Install(ctx, current, cfg, false))
			current = cfg
			require(t, check(item.Domain, bodies, item.Revision))
		}
	}
	digest := strings.Repeat("b", 64)
	dir, err := static.Directory(home, s.ID, digest)
	require(t, err)
	require(t, os.MkdirAll(dir+"/public", 0755))
	require(t, os.WriteFile(dir+"/public/index.html", []byte("second"), 0644))
	bodies := [2]string{"SPA index", "second"}
	switches(&s, bodies, func(k int) {
		s.Active.Digest = strings.Repeat([]string{"a", "b"}[k], 64)
		s.Active.IndexHash = fmt.Sprintf("%x", sha256.Sum256([]byte(bodies[k])))
	})
	switches(&proxy, [2]string{"one.example.org", "two.example.org"}, func(k int) { setOrigin(origins[k]) })
	listener, err := net.Listen("tcp4", "127.0.0.1:17432")
	require(t, err)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.Host) })}
	go srv.Serve(listener)
	defer srv.Close()
	local := site.Origin{URL: "http://127.0.0.1:17432", Address: "127.0.0.1:17432"}
	switches(&proxy, [2]string{"one.example.org", local.Address}, func(k int) { setOrigin([]site.Origin{origins[0], local}[k]) })
	// The same TLS socket must fail for a name absent from the certificate.
	proxy.Revision++
	setOrigin(site.Origin{URL: "https://wrong.example.org", Address: origins[0].Address})
	require(t, c.Install(ctx, current, config(), false))
	resp, err := client.Get("https://" + proxy.Domain + ":8443/")
	require(t, err)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("wrong-certificate origin returned %d", resp.StatusCode)
	}
	current = config()

	// Give the live SPA its first folder under traffic, then keep switching.
	bundle, err := static.Directory(home, s.ID, strings.Repeat("c", 64))
	require(t, err)
	for path, content := range map[string]string{
		"index.html": "whole", "secret.txt": "outside", "dist/index.html": "dist", "dist/app.js": "script",
		"dist/en/index.html": "english", "dist/en/only.txt": "english only",
	} {
		path = filepath.Join(bundle, "public", path)
		require(t, os.MkdirAll(filepath.Dir(path), 0755))
		require(t, os.WriteFile(path, []byte(content), 0644))
	}
	folders := 0
	var phase atomic.Int32 // Before, during and after the one reload.
	c.reload = func(ctx context.Context) error {
		folders++
		// The old release must still answer while the new rules load.
		require(t, check(s.Domain, bodies, s.Revision-1))
		phase.Store(1)
		defer phase.Store(2)
		return reload(ctx)
	}
	fetch := func(path string) (int, string) {
		t.Helper()
		// Send the path as written. Go's client would clean or reinterpret it.
		conn, err := tls.Dial("tcp", "127.0.0.1:8443", &tls.Config{RootCAs: pool, ServerName: s.Domain})
		require(t, err)
		defer conn.Close()
		_, err = fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s:8443\r\nConnection: close\r\n\r\n", path, s.Domain)
		require(t, err)
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		require(t, err)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require(t, err)
		return resp.StatusCode, string(body)
	}
	spa := s.Domain
	stop, seen := make(chan struct{}), make(chan int, 1)
	go func() {
		n := 0
		defer func() { seen <- n }()
		for {
			select {
			case <-stop:
				return
			default:
			}
			started := phase.Load()
			resp, err := client.Get("https://" + spa + ":8443/secret.txt")
			// Any Caddy reload can close a connection it has just accepted.
			if err != nil && started < 2 && phase.Load() > 0 {
				continue
			}
			if err != nil {
				t.Error(err)
				return
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || resp.StatusCode != 404 || string(body) == "outside" {
				t.Error("file outside the folder during the switch:", resp.StatusCode, string(body), err)
				return
			}
			n++
		}
	}()
	previous := s.Active
	s.Active.Digest = strings.Repeat("c", 64)
	for i, folder := range []string{"dist", "dist/en", "dist", "dist/en", "dist"} {
		s.Revision++
		s.Active.Folder, s.Rooted = folder, i > 0
		want := map[string]string{"dist": "dist", "dist/en": "english"}[folder]
		next := config()
		require(t, c.Install(ctx, current, next, false))
		current = next
		require(t, check(s.Domain, [2]string{want, want}, s.Revision))
		// Browser navigation falls back inside the folder only.
		if status, body := fetch("/deep/page"); status != 200 || body != want {
			t.Fatal("fallback", folder, status, body)
		}
		for _, path := range []string{"/secret.txt", "/../secret.txt", "/%2e%2e/secret.txt", "/..%2fsecret.txt", "/%2e%2e%2fsecret.txt", "/..%5csecret.txt",
			"/en/../../secret.txt", "//secret.txt", "/..%252fsecret.txt", "/.folder"} {
			if status, body := fetch(path); status != 404 && status != 400 && body != want || body == "outside" || body == "whole" {
				t.Fatal("left the folder", folder, path, status, body)
			}
		}
		if status, body := fetch("/only.txt"); (status == 200) != (folder == "dist/en") {
			t.Fatal(folder, status, body)
		}
	}
	close(stop)
	if n := <-seen; n == 0 || folders != 1 {
		t.Fatal("expected traffic and one reload", n, folders)
	}
	// A rollback to a release without a folder, and forward again.
	s.Revision, s.Active = s.Revision+1, previous
	next = config()
	require(t, c.Install(ctx, current, next, false))
	current = next
	if status, body := fetch("/"); status != 200 || body != "SPA index" && body != "second" {
		t.Fatal(status, body)
	}
	s.Revision, s.Active.Digest, s.Active.Folder = s.Revision+1, strings.Repeat("c", 64), "dist"
	next = config()
	require(t, c.Install(ctx, current, next, false))
	require(t, check(s.Domain, [2]string{"dist", "dist"}, s.Revision))
	if folders != 1 {
		t.Fatal("rollback reloaded")
	}
	require(t, os.Remove(filepath.Join(home, "keelstead/.roots", s.ID, strconv.FormatInt(s.Revision, 10), "dist/.folder")))
	if status, body := fetch("/"); status != 503 {
		t.Fatal("missing marker", status, body)
	}
	exerciseFiles(t, c, home, reload, next, a, b, s, proxy, pool)
}

// Files in front of a proxy bypass the application. Everything that is not
// an exact file must reach it unchanged.
func exerciseFiles(t *testing.T, c Caddy, home string, reload func(context.Context) error, current Config, a, b, s, proxy site.Site, pool *x509.CertPool) {
	ctx := t.Context()
	bundles := []string{strings.Repeat("d", 64), strings.Repeat("e", 64)}
	for i, digest := range bundles {
		for path, body := range map[string]string{
			"secret.txt": "outside", "web/app.js": fmt.Sprint("asset", i), "web/index.html": "file index",
			"web/assets/a b.css": "spaced", "web/we[i]rd.txt": "brackets", "web/admin/tool.js": "tool", "web/socket": "socket file",
		} {
			path = filepath.Join(home, proxy.ID, digest, "public", path)
			require(t, os.MkdirAll(filepath.Dir(path), 0755))
			require(t, os.WriteFile(path, []byte(body), 0644))
		}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:17433")
	require(t, err)
	origin := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			conn, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			fmt.Fprint(rw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
			rw.Flush()
			line, _ := rw.ReadString('\n')
			fmt.Fprint(rw, "echo "+line)
			rw.Flush()
			return
		}
		fmt.Fprintf(w, "app %s %s %s", r.Method, r.RequestURI, r.Host)
	})}
	go origin.Serve(listener)
	defer origin.Close()
	local := site.Origin{URL: "http://127.0.0.1:17433", Address: "127.0.0.1:17433"}
	proxy.Active.Origin, proxy.Active.Digest = local, local.Digest(proxy.Health)
	proxy.EnvironmentName = "staging"
	config := func() Config {
		cfg, err := render([]site.Site{a, b, s, proxy}, filepath.Join(home, "keelstead"))
		require(t, err)
		cfg.File = bytes.ReplaceAll(cfg.File, []byte(static.Root), []byte(home))
		return cfg
	}
	reloads := 0
	c.reload = func(ctx context.Context) error { reloads++; return reload(ctx) }
	install := func(files, folder string) {
		t.Helper()
		proxy.Revision++
		proxy.Active.Files, proxy.Active.Folder = files, folder
		next := config()
		require(t, c.Install(ctx, current, next, false))
		require(t, c.Check(ctx, next, proxy))
		current = next
	}
	send := func(method, path, extra string) (*http.Response, string) {
		t.Helper()
		conn, err := tls.Dial("tcp", "127.0.0.1:8443", &tls.Config{RootCAs: pool, ServerName: proxy.Domain})
		require(t, err)
		defer conn.Close()
		_, err = fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: %s:8443\r\nConnection: close\r\n%s\r\n", method, path, proxy.Domain, extra)
		require(t, err)
		resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: method})
		require(t, err)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require(t, err)
		if resp.Header.Get("X-Keelstead-Revision") != strconv.FormatInt(proxy.Revision, 10) || resp.Header.Get("Content-Security-Policy") != stageCSP {
			t.Fatal("missing revision or staging policy", method, path, resp.Header)
		}
		return resp, string(body)
	}
	expect := func(method, path, want string) {
		t.Helper()
		if want == "app" {
			want = "app " + method + " " + path + " 127.0.0.1:17433"
		}
		if resp, body := send(method, path, ""); resp.StatusCode != 200 || body != want {
			t.Fatalf("%s %s: %d %q, wanted %q", method, path, resp.StatusCode, body, want)
		}
	}
	install("", "") // Back to a plain staging proxy. This changes the policy.
	expect("GET", "/app.js", "app")
	reloads = 0
	proxy.Rooted = false
	install(bundles[0], "web")
	proxy.Rooted = true
	if reloads != 1 {
		t.Fatal("first files reloaded", reloads)
	}
	for path, body := range map[string]string{"/app.js": "asset0", "/index.html": "file index", "/assets/a%20b.css": "spaced", "/we%5Bi%5Drd.txt": "brackets",
		"/admin/tool.js": "tool", "/app.js?v=2": "asset0"} {
		expect("GET", path, body)
	}
	if resp, body := send("HEAD", "/app.js", ""); resp.StatusCode != 200 || resp.ContentLength != 6 || body != "" {
		t.Fatal("HEAD", resp.StatusCode, resp.ContentLength)
	}
	if resp, body := send("GET", "/app.js", "Range: bytes=1-3\r\n"); resp.StatusCode != 206 || body != "sse" {
		t.Fatal("range", resp.StatusCode, body)
	}
	for _, method := range []string{"POST", "PUT", "DELETE", "OPTIONS", "PATCH"} {
		expect(method, "/app.js", "app")
	}
	for _, path := range []string{"/", "/assets", "/assets/", "/admin", "/admin/", "/missing.js", "/App.js", "/app.js/", "/secret.txt", "/../secret.txt",
		"/%2e%2e/secret.txt", "/..%2fsecret.txt", "/assets/../app.js", "/assets/%2e%2e/app.js", "//app.js", "/./app.js", "/*.js", "/%2A.js", "/app.j%3F", "/%5Ba%5Dpp.js",
		"/app%5C.js", "/.folder", "/web/app.js", "/app.js%00"} {
		expect("GET", path, "app")
	}
	// A file never takes over a WebSocket endpoint at the same path.
	for _, headers := range []string{
		"Connection: Upgrade\r\nUpgrade: websocket\r\n", "Connection: keep-alive, upgrade\r\nUpgrade: WebSocket\r\n",
		"Connection: keep-alive\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n",
	} {
		for _, path := range []string{"/socket", "/stream"} { // Only the first is also a file.
			conn, err := tls.Dial("tcp", "127.0.0.1:8443", &tls.Config{RootCAs: pool, ServerName: proxy.Domain})
			require(t, err)
			defer conn.Close()
			fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s:8443\r\n%s\r\n", path, proxy.Domain, headers)
			stream := bufio.NewReader(conn)
			resp, err := http.ReadResponse(stream, nil)
			require(t, err)
			if resp.StatusCode != 101 {
				t.Fatalf("upgrade %s with %q: %d", path, headers, resp.StatusCode)
			}
			fmt.Fprint(conn, "hello\n")
			if line, err := stream.ReadString('\n'); line != "echo hello\n" {
				t.Fatal("upgrade", path, line, err)
			}
		}
	}
	for _, headers := range []string{"", "Upgrade: websocket\r\n", "Connection: Upgrade\r\nUpgrade: h2c\r\n"} {
		if resp, body := send("GET", "/socket", headers); resp.StatusCode != 200 || body != "socket file" {
			t.Fatalf("ordinary request with %q: %d %s", headers, resp.StatusCode, body)
		}
	}
	install(bundles[1], "web")
	expect("GET", "/app.js", "asset1")
	install(bundles[1], "")
	expect("GET", "/app.js", "app")
	expect("GET", "/web/app.js", "asset1")
	install("", "")
	expect("GET", "/web/app.js", "app")
	install(bundles[0], "web")
	origin.Close()
	expect("GET", "/app.js", "asset0")
	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: pool}, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", "127.0.0.1:8443")
	}}}
	status := func(path string, want int) {
		t.Helper()
		resp, err := client.Get("https://" + proxy.Domain + ":8443" + path)
		require(t, err)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatal(path, resp.StatusCode)
		}
	}
	status("/", 502)
	if reloads != 1 {
		t.Fatal("later file changes reloaded", reloads)
	}
	// Without its marker a release answers nothing, files or application.
	require(t, os.RemoveAll(filepath.Join(home, "keelstead/.roots", proxy.ID, strconv.FormatInt(proxy.Revision, 10))))
	status("/app.js", 503)
	status("/", 503)
}

func TestDirectMigrationAndRecovery(t *testing.T) {
	for _, phase := range []string{"upgrade", "pin prepared", "one marker", "before reload", "after reload", "manual edit", "retire", "cutover"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			dir := t.TempDir()
			loads := 0
			c := Caddy{path: filepath.Join(dir, "Caddyfile"), backup: filepath.Join(dir, "previous"), validate: func(context.Context, string) error { return nil }, reload: func(context.Context) error { loads++; return nil }}
			a := site.Site{ID: "5b236508-44c4-4abe-bb3a-7abed22cee92", Spec: site.Spec{Domain: "files.test", Type: "static", Health: "/"}, Revision: 1, Mode: "local"}
			a.Active.Digest = strings.Repeat("a", 64)
			b := site.Site{ID: "e8131482-f064-4f30-97ea-799efde64f21", Spec: site.Spec{Domain: "proxy.test", Type: "proxy", Health: "/"}, Revision: 1, Mode: "local"}
			b.Active.Origin = site.Origin{URL: "https://one.example.org", Address: "11.22.33.44:443"}
			b.Active.Digest = b.Active.Origin.Digest("/")
			old, err := Render([]site.Site{a, b})
			require(t, err)
			require(t, replace(c.path, old.previous.File, 0644, nil))
			require(t, c.Check(ctx, old, a))
			require(t, c.Check(ctx, old, b))
			a2 := a
			a2.Revision++
			a2.Active.Digest = strings.Repeat("c", 64)
			if phase == "retire" {
				a2.Revision = 0
			}
			if phase == "cutover" {
				a2.Domain = "files.example.org"
				a2.Mode = "public"
			}
			next, err := Render([]site.Site{a2, b})
			require(t, err)
			switch phase {
			case "manual edit":
				require(t, os.WriteFile(c.path, append(bytes.Clone(old.previous.File), '#'), 0644))
				if c.Install(ctx, old, next, false) == nil || loads != 0 {
					t.Fatal("accepted an operator edit")
				}
				return
			case "upgrade", "retire", "cutover":
				require(t, c.Install(ctx, old, next, false))
				require(t, c.Check(ctx, next, b))
				require(t, c.Check(ctx, next, a2))
				wrong := next.pins[b.Domain]
				wrong.address = "11.22.33.45:443"
				if c.checkPin(wrong, true) == nil {
					t.Fatal("changed an existing proxy binding")
				}
				require(t, c.Check(ctx, next, b))
				if loads != 1 {
					t.Fatalf("migration reloaded %d times", loads)
				}
				require(t, c.Install(ctx, next, old, false))
				require(t, c.Check(ctx, old, a))
				if phase == "upgrade" && loads != 1 || phase != "upgrade" && loads != 2 {
					t.Fatalf("reverse transition: %d reloads", loads)
				}
				return
			case "pin prepared":
				require(t, c.checkPin(next.pins[b.Domain], true))
			case "one marker":
				require(t, c.switchOne(a.Domain, "", next.Targets[a.Domain], false, false))
			case "before reload", "after reload":
				require(t, c.install(ctx, old, next, false, phase == "before reload"))
			}
			loads = 0
			require(t, c.Restore(ctx, next, old, a))
			if loads != 1 {
				t.Fatal("expected one recovery reload")
			}
			require(t, c.Check(ctx, old, b))
			require(t, c.Install(ctx, old, next, false))
			require(t, c.Install(ctx, next, old, false))
			if loads != 1 {
				t.Fatal("recovered update or rollback reloaded Caddy")
			}
		})
	}
}
