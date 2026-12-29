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
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// importCertificate writes a certificate that no authority signed, as B does
// after an import.
func importCertificate(t *testing.T, id string, covers ...string) site.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require(t, err)
	template := x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{Organization: []string{"Own"}}, DNSNames: covers,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	require(t, err)
	secret, err := x509.MarshalPKCS8PrivateKey(key)
	require(t, err)
	chain, file := CertificateFiles(id)
	require(t, os.MkdirAll(filepath.Dir(chain), 0755))
	require(t, os.WriteFile(chain, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644))
	require(t, os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: secret}), 0600))
	return site.Certificate{ID: id, Fingerprint: fmt.Sprintf("%x", sha256.Sum256(der)), Covers: covers}
}

type caddyLab struct {
	*testing.T
	Caddy
	loads  int
	server *exec.Cmd
	output string // The file with what Caddy writes to the journal.
}

func newCaddyLab(t *testing.T) *caddyLab {
	if os.Getenv("KEELSTEAD_TEST_CADDY") != "1" {
		t.Skip("requires isolated loopback and Caddy")
	}
	interfaces, err := net.Interfaces()
	if err != nil || len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 {
		t.Fatal("expected only a loopback interface")
	}
	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(name, home)
	}
	// Without the logs of the test before.
	require(t, os.RemoveAll("/var/log/caddy"))
	require(t, os.MkdirAll("/var/log/caddy", 0755))
	require(t, os.MkdirAll("/etc/caddy", 0755))
	l := &caddyLab{T: t}
	path := "/etc/caddy/Caddyfile"
	run := func(ctx context.Context, args ...string) error {
		output, err := exec.CommandContext(ctx, "caddy", args...).CombinedOutput()
		if err != nil {
			t.Log(string(output))
		}
		return err
	}
	l.Caddy = Caddy{path: path, backup: path + ".previous", ca: filepath.Join(home, "caddy/pki/authorities/local/root.crt"),
		validate: func(ctx context.Context, file string) error {
			return run(ctx, "validate", "--config", file, "--adapter", "caddyfile")
		},
		reload: func(ctx context.Context) error { l.loads++; return run(ctx, "reload", "--config", path) }}
	require(t, os.RemoveAll("/etc/caddy/keelstead"))
	require(t, os.WriteFile(path, []byte(Bootstrap), 0644))
	require(t, os.Chmod(path, 0644))
	cmd := exec.Command("caddy", "run", "--config", path)
	l.output = filepath.Join(home, "output")
	log, err := os.Create(l.output)
	require(t, err)
	defer log.Close()
	cmd.Stderr = log
	require(t, cmd.Start())
	l.server = cmd
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() {
			data, _ := os.ReadFile(l.output)
			t.Log(string(data))
		}
	})
	l.until(func() error {
		resp, err := http.Get("http://127.0.0.1:8080")
		if err == nil {
			resp.Body.Close()
		}
		return err
	})
	return l
}

func (l *caddyLab) until(fn func() error) {
	l.Helper()
	var err error
	for range 60 {
		if err = fn(); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	l.Fatal(err)
}

func (l *caddyLab) install(from, to []site.Site) {
	l.Helper()
	before, err := Render(from)
	require(l.T, err)
	after, err := Render(to)
	require(l.T, err)
	require(l.T, l.Install(l.Context(), before, after, false))
}

// ask sends one request to local Caddy. Certificates are checked elsewhere.
func (l *caddyLab) ask(method, url string, body io.Reader, headers ...string) (*http.Response, string) {
	l.Helper()
	req, err := http.NewRequestWithContext(l.Context(), method, url, body)
	require(l.T, err)
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DisableKeepAlives: true, DisableCompression: true, ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
				_, port, _ := net.SplitHostPort(address)
				return (&net.Dialer{}).DialContext(ctx, "tcp", "127.0.0.1:"+port)
			}}}
	resp, err := client.Do(req)
	require(l.T, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require(l.T, err)
	return resp, string(data)
}

type echo struct {
	Release, Path, Query string
	Header               http.Header
}

func echoServer(t *testing.T, release string) uint16 {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" {
			conn, buf, _ := http.NewResponseController(w).Hijack()
			defer conn.Close()
			fmt.Fprint(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
			io.Copy(conn, buf)
			return
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "origin")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(echo{release, r.URL.Path, r.URL.RawQuery, r.Header})
		fmt.Fprint(w, strings.Repeat(" ", 2000))
	}))
	t.Cleanup(srv.Close)
	return uint16(srv.Listener.Addr().(*net.TCPAddr).Port)
}

// Each setting against a real Caddy, with a second site beside it.
func TestCaddyRoutes(t *testing.T) {
	l := newCaddyLab(t)
	ctx := t.Context()
	shop, near := route("shop.test", echoServer(t, "one")), route("near.shop.test", echoServer(t, "near"))
	shop.ID, near.ID = importedID, privateID
	l.install(nil, []site.Site{shop})
	l.install([]site.Site{shop}, []site.Site{shop, near})
	for _, s := range []site.Site{shop, near} {
		l.until(func() error { return l.Verify(ctx, s) })
	}

	next := settings(shop)
	imported := importCertificate(t, importedID, "*.shop.test")
	imported.Names = []string{"www.shop.test"}
	next.Route.Certificates = []site.Certificate{imported}
	l.install([]site.Site{shop, near}, []site.Site{next, near})
	if l.loads != 3 {
		t.Fatal("reloads:", l.loads)
	}
	l.until(func() error { return l.Verify(ctx, next) })
	// The wildcard fits this site too. It must keep its own certificate.
	l.until(func() error { return l.Verify(ctx, near) })
	for _, name := range []string{"www.shop.test", "old.shop.test"} {
		l.until(func() error { return l.VerifyName(ctx, next, name) })
	}
	require(t, l.VerifyRules(ctx, next))
	other := next
	other.Route = &site.Route{Names: next.Route.Names, Code: 301, Certificates: []site.Certificate{imported}}
	other.Route.Certificates[0].Fingerprint = strings.Repeat("0", 64)
	if err := l.VerifyName(ctx, other, "www.shop.test"); !errors.Is(err, ErrCertificate) {
		t.Fatal("accepted another certificate", err)
	}

	get := func(url string, headers ...string) (*http.Response, echo) {
		t.Helper()
		resp, body := l.ask("GET", url, nil, headers...)
		var e echo
		if resp.StatusCode == 200 && resp.Header.Get("Content-Encoding") == "" {
			require(t, json.Unmarshal([]byte(body), &e))
		}
		return resp, e
	}
	for _, name := range []string{"shop.test", "www.shop.test"} {
		base := "https://" + name + ":8443"
		for path, want := range map[string]string{"/home": "308 /start", "/HOME?a=b": "308 /start", "/blog/a/b": "302 /articles"} {
			if resp, _ := get(base + path); fmt.Sprint(resp.StatusCode, " ", resp.Header.Get("Location")) != want {
				t.Error(name, path, resp.StatusCode, resp.Header)
			}
		}
		// The second rewrite would lead further, but only one runs.
		for path, want := range map[string]string{"/help?a=b": "/support a=b", "/support": "/lost ", "/blog": "/blog ", "/start": "/start "} {
			if _, e := get(base + path); e.Path+" "+e.Query != want {
				t.Error(name, path, e)
			}
		}
		resp, e := get(base+"/x", "X-Region", "spoofed", "X-Real-IP", "8.8.8.8", "X-Forwarded-Server", "spoofed")
		if e.Header.Get("X-Region") != "eu" || e.Header.Get("X-Real-IP") != "127.0.0.1" || e.Header.Get("X-Forwarded-Server") != name || len(e.Header.Values("X-Real-Ip")) != 1 {
			t.Error("request headers", e.Header)
		}
		if fmt.Sprint(resp.Header.Values("X-Frame-Options"), resp.Header.Values("Referrer-Policy")) != "[DENY] [unsafe-url]" {
			t.Error("response headers", resp.Header)
		}
	}
	if resp, _ := get("https://old.shop.test:8443/deep/x?a=b"); resp.StatusCode != 301 || resp.Header.Get("Location") != "https://shop.test:8443/deep/x?a=b" {
		t.Error("further name", resp.StatusCode, resp.Header)
	}
	for accept, want := range map[string]string{"gzip": "gzip", "zstd, gzip": "zstd", "br": ""} {
		if resp, _ := get("https://shop.test:8443/x", "Accept-Encoding", accept); resp.Header.Get("Content-Encoding") != want {
			t.Error("compression", accept, resp.Header)
		}
	}
	for size, want := range map[int]int{900_000: 200, 1_100_000: 413} {
		if resp, _ := l.ask("POST", "https://shop.test:8443/x", bytes.NewReader(make([]byte, size))); resp.StatusCode != want {
			t.Error("largest request", size, resp.StatusCode)
		}
	}

	// The log has the path and the program of a visitor, and nothing private.
	l.ask("GET", "https://www.shop.test:8443/reset?token=private-query", nil, "Cookie", "id=private-cookie", "X-Api-Key", "private-key", "Referer", "https://shop.test/?t=private-referer", "User-Agent", "visitor/1")
	l.until(func() error {
		data, err := os.ReadFile(AccessLog(shop.ID))
		if err == nil && (!bytes.Contains(data, []byte("/reset?\"")) || !bytes.Contains(data, []byte(`"user_agent":"visitor/1"`)) || !bytes.Contains(data, []byte(`"host":"old.shop.test:8443"`))) {
			err = errors.New("missing in the log: " + string(data))
		}
		if bytes.Contains(data, []byte("private-")) {
			t.Fatal("private data in the log:", string(data))
		}
		return err
	})
	if info, err := os.Stat(AccessLog(shop.ID)); err != nil || info.Mode().Perm() != 0640 {
		t.Error("log file", info, err)
	}

	// A deployment needs no reload.
	loads := l.loads
	newer := next
	newer.Revision, newer.Active.Port = 2, echoServer(t, "two")
	l.install([]site.Site{next, near}, []site.Site{newer, near})
	require(t, l.Verify(ctx, newer))
	require(t, l.VerifyName(ctx, newer, "www.shop.test"))
	if _, e := get("https://shop.test:8443/help"); e.Release != "two" || e.Path != "/support" || l.loads != loads {
		t.Error("deployment", e, l.loads-loads)
	}

	// An open WebSocket survives a reload.
	conn, err := tls.Dial("tcp", "127.0.0.1:8443", &tls.Config{InsecureSkipVerify: true, ServerName: "shop.test"})
	require(t, err)
	defer conn.Close()
	require(t, conn.SetDeadline(time.Now().Add(20*time.Second)))
	fmt.Fprint(conn, "GET /socket HTTP/1.1\r\nHost: shop.test:8443\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, nil)
	require(t, err)
	if resp.StatusCode != 101 {
		t.Fatal("no WebSocket", resp.StatusCode)
	}
	stopped := newer
	stopped.Route = &site.Route{Names: newer.Route.Names, Code: 302, Rules: &site.Routing{Format: 1, Rewrites: newer.Route.Rules.Rewrites}}
	l.install([]site.Site{newer, near}, []site.Site{stopped, near})
	l.until(func() error { return l.VerifyName(ctx, stopped, "old.shop.test") })
	time.Sleep(time.Second)
	fmt.Fprint(conn, "still here\n")
	if line, err := reader.ReadString('\n'); err != nil || line != "still here\n" {
		t.Error("the reload closed a WebSocket", err)
	}
	if resp, _ := get("https://shop.test:8443/home"); resp.StatusCode != 200 || resp.Header.Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Error("a removed setting still works", resp.StatusCode)
	}

	// A stopped site answers 503 under each name, without a reload.
	loads = l.loads
	off := stopped
	off.Stopped = true
	l.install([]site.Site{stopped, near}, []site.Site{off, near})
	require(t, l.Verify(ctx, off))
	require(t, l.VerifyName(ctx, off, "www.shop.test"))
	if l.loads != loads {
		t.Error("a stop reloaded Caddy")
	}
}

// What one site has set stays with that site, and Caddy sees through every
// spelling of a path as Keelstead does.
func TestCaddyNeighbor(t *testing.T) {
	l := newCaddyLab(t)
	shop, near := route("shop.test", echoServer(t, "one")), route("near.shop.test", echoServer(t, "near"))
	shop.ID, near.ID = importedID, privateID
	shop = settings(shop)
	// Its wildcard fits the neighbor too.
	imported := importCertificate(t, importedID, "*.shop.test")
	imported.Names = []string{"www.shop.test"}
	shop.Route.Certificates = []site.Certificate{imported}
	l.install(nil, []site.Site{shop})
	l.install([]site.Site{shop}, []site.Site{shop, near})
	for _, s := range []site.Site{shop, near} {
		l.until(func() error { return l.Verify(t.Context(), s) })
	}
	const nearBase = "https://near.shop.test:8443"
	for _, path := range []string{"/home", "/blog/a", "/help", "/support"} {
		resp, body := l.ask("GET", nearBase+path, nil)
		var e echo
		if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &e) != nil || e.Release != "near" || e.Path != path {
			t.Error("a rule of the neighbor works here", path, resp.StatusCode, body)
		}
	}
	resp, body := l.ask("GET", nearBase+"/x", nil, "X-Region", "mine", "Accept-Encoding", "gzip")
	var e echo
	if resp.Header.Get("Content-Encoding") != "" || json.Unmarshal([]byte(body), &e) != nil || e.Header.Get("X-Region") != "mine" ||
		e.Header.Get("X-Real-Ip") != "" || e.Header.Get("X-Forwarded-Server") != "" ||
		fmt.Sprint(resp.Header.Values("X-Frame-Options"), resp.Header.Values("Referrer-Policy")) != "[SAMEORIGIN] [origin]" {
		t.Error("a header or the compression of the neighbor", resp.Header, body)
	}
	if resp, _ = l.ask("POST", nearBase+"/x", bytes.NewReader(make([]byte, 3_000_000))); resp.StatusCode != 200 {
		t.Error("the largest request of the neighbor", resp.StatusCode)
	}
	l.ask("GET", nearBase+"/seen-near", nil)
	for _, path := range []string{"/home", "/home/", "/home%2f", "//home", "/x/../home", "/./home", "/%68ome", "/HOME", "/homes", "/blog", "/blog/", "/blog//x", "/x/..//blog/x", "/seen"} {
		resp, _ := l.ask("GET", "https://shop.test:8443"+path, nil)
		if moved := resp.StatusCode/100 == 3; moved != shop.Route.Rules.Covers(path) {
			t.Error(path, "answers", resp.StatusCode, "but Covers says", !moved)
		}
	}
	l.until(func() error {
		data, err := os.ReadFile(AccessLog(shop.ID))
		if err == nil && !bytes.Contains(data, []byte("/seen")) {
			err = errors.New("not in the log yet")
		}
		if bytes.Contains(data, []byte("near")) {
			t.Fatal("the log of one site has the visitors of another")
		}
		return err
	})
	if _, err := os.Stat(AccessLog(near.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Error("a log for a site that has none", err)
	}
}

// Settings cannot weaken a staging copy, and a page that a static site makes
// itself still works behind a rewrite.
func TestCaddyRoutesOfOtherSites(t *testing.T) {
	l := newCaddyLab(t)
	ctx := t.Context()
	staging := route("staging.test", echoServer(t, "staging"))
	staging.ID, staging.EnvironmentName = importedID, "staging"
	staging = settings(staging)
	staging.Route.Certificates = nil
	files := filesSite(1, "a", "")
	dir := filepath.Join(static.Root, files.ID, files.Active.Digest, "public")
	require(t, os.MkdirAll(dir, 0755))
	require(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("start"), 0644))
	require(t, os.WriteFile(filepath.Join(dir, "support.txt"), []byte("support"), 0644))
	files.Active.IndexHash = fmt.Sprintf("%x", sha256.Sum256([]byte("start")))
	files.Route = &site.Route{Rules: &site.Routing{Format: 1, Compression: "gzip", Rewrites: []site.Rewrite{{From: "/help.txt", To: "/support.txt"}, {From: "/go/*", To: "/anywhere"}}}}
	public := route("shop.example.com", echoServer(t, "public"))
	public.ID, public.Mode = privateID, "public"
	public.Route = &site.Route{Names: []site.Name{{Name: "old.example.com"}, {Name: "www.example.com", Serves: true}}, Code: 302, Rules: &site.Routing{Format: 1, HTTP: true}}
	l.install(nil, []site.Site{staging})
	l.install([]site.Site{staging}, []site.Site{staging, files})
	l.install([]site.Site{staging, files}, []site.Site{staging, files, public})
	l.until(func() error { return l.Verify(ctx, staging) }) // Checks the staging policy.
	l.until(func() error { return l.Verify(ctx, files) })
	if resp, _ := l.ask("GET", "https://staging.test:8443/", nil); fmt.Sprint(resp.Header.Values("Referrer-Policy"), resp.Header.Values("Cache-Control"), resp.Header.Values("X-Frame-Options")) != "[no-referrer] [no-store] [DENY]" {
		t.Error("a setting changed the privacy headers of staging", resp.Header)
	}
	for path, want := range map[string]string{"/help.txt": "support", "/go/x": "start", "/deep/link": "start"} {
		if resp, body := l.ask("GET", "https://files.test:8443"+path, nil); resp.StatusCode != 200 || body != want {
			t.Error(path, resp.StatusCode, body)
		}
	}
	if resp, _ := l.ask("GET", "https://files.test:8443/missing.js", nil); resp.StatusCode != 404 {
		t.Error("missing file", resp.StatusCode)
	}
	// Without a network no certificate can arrive.
	for _, name := range []string{"www.example.com", "old.example.com"} {
		if err := l.VerifyName(ctx, public, name); !errors.Is(err, ErrCertificate) {
			t.Error(name, err)
		}
	}
	for _, name := range []string{"shop.example.com", "www.example.com"} {
		if resp, body := l.ask("GET", "http://"+name+"/x", nil); resp.StatusCode != 200 || !strings.Contains(body, `"public"`) {
			t.Error("plain HTTP", name, resp.StatusCode)
		}
	}
	if resp, _ := l.ask("GET", "http://old.example.com/x?a=b", nil); resp.StatusCode != 302 || resp.Header.Get("Location") != "http://shop.example.com/x?a=b" {
		t.Error("plain HTTP, further name", resp.StatusCode, resp.Header)
	}
}
