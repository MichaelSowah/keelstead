// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// In the lab every address of 127.0.0.0/8 can connect. These are the networks of
// Cloudflare there.
var labNetworks = []netip.Prefix{netip.MustParsePrefix("127.0.2.0/24"), netip.MustParsePrefix("2001:db8:cf::/48")}

func hashed(t *testing.T, name, password string) Login {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 10)
	require(t, err)
	return Login{name, hash}
}

// begin puts sites online, one after another as Keelstead does.
func (l *caddyLab) begin(sites ...site.Site) {
	l.Helper()
	for i := range sites {
		l.install(sites[:i], sites[:i+1])
	}
	for _, s := range sites {
		l.until(func() error { return l.Verify(l.Context(), s) })
	}
}

func (l *caddyLab) protect(id string, logins ...Login) {
	l.Helper()
	l.group = func() (int, error) { return os.Getgid(), nil }
	require(l.T, os.MkdirAll(filepath.Dir(loginSocket), 0755))
	_, err := l.WriteProtection(Protection{SiteID: id, Logins: logins, Networks: labNetworks}, true)
	require(l.T, err)
}

// from sends a request with the path exactly as it is written, from one address.
func (l *caddyLab) from(address, url, path string, headers ...string) (*http.Response, string) {
	l.Helper()
	host, plain := strings.CutPrefix(url, "http://")
	port, name := ":80", host
	if !plain {
		host = strings.TrimPrefix(url, "https://")
		if name, port, _ = strings.Cut(host, ":"); port == "" {
			port = "443"
		}
		port = ":" + port
	}
	conn, err := (&net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(address)}}).DialContext(l.Context(), "tcp", "127.0.0.1"+port)
	require(l.T, err)
	defer conn.Close()
	if !plain {
		conn = tls.Client(conn, &tls.Config{ServerName: name, InsecureSkipVerify: true})
	}
	require(l.T, conn.SetDeadline(time.Now().Add(10*time.Second)))
	text := "GET " + path + " HTTP/1.1\r\nHost: " + host + "\r\nConnection: close\r\n"
	for i := 0; i < len(headers); i += 2 {
		if headers[i] == "login" {
			headers[i], headers[i+1] = "Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(headers[i+1]))
		}
		text += headers[i] + ": " + headers[i+1] + "\r\n"
	}
	_, err = io.WriteString(conn, text+"\r\n")
	require(l.T, err)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require(l.T, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require(l.T, err)
	return resp, string(data)
}

type visitor struct {
	address, reported, program, login string
}

const labPassword = "right-password-1"

// expected says again, in its own words, what the plan promises.
func expected(r site.Routing, v visitor, open bool) int {
	connects := netip.MustParseAddr(v.address)
	cloudflare := labNetworks[0].Contains(connects)
	denied := func(address string) bool { return strings.HasPrefix(address, "203.0.113.") }
	if len(r.Access) > 0 {
		if strings.HasPrefix(v.address, "127.0.5.") && v.address != "127.0.5.7" || strings.Contains(v.program, "/BAD") {
			return 403
		}
		if r.CloudflareOnly && cloudflare && denied(v.reported) {
			return 403
		}
	}
	if len(r.Exceptions) > 0 && strings.HasPrefix(v.address, "127.0.7.") {
		return 200
	}
	if r.CloudflareOnly && (!cloudflare || v.reported == "" || strings.Contains(v.reported, "nonsense")) {
		return 403
	}
	if r.BotFilter && (strings.Contains(v.program, "gptbot") || strings.Contains(v.program, "ClaudeBot") && len(r.Access) == 0) {
		return 403
	}
	if r.Login != nil && !open && v.login != "ann:"+labPassword {
		return 401
	}
	return 200
}

// Every rule alone and with every other, for a container, a static site and
// every name, against a real Caddy.
func TestCaddyProtection(t *testing.T) {
	l := newCaddyLab(t)
	ctx := t.Context()
	shop, near := route("shop.test", echoServer(t, "one")), route("near.shop.test", echoServer(t, "near"))
	shop.ID, near.ID = importedID, privateID
	shop.Route = &site.Route{Names: []site.Name{{Name: "old.shop.test"}, {Name: "www.shop.test", Serves: true}}, Code: 301}
	files := filesSite(1, "a", "")
	files.ID = "00000005-0000-4000-8000-000000000001"
	dir := filepath.Join(static.Root, files.ID, files.Active.Digest, "public")
	require(t, os.MkdirAll(dir, 0755))
	require(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("start"), 0644))
	files.Active.IndexHash = fmt.Sprintf("%x", sha256.Sum256([]byte("start")))
	l.protect(shop.ID, hashed(t, "ann", labPassword), hashed(t, "bob", "another-password"))
	l.protect(files.ID, hashed(t, "ann", labPassword))

	all := protected(settings(shop)).Route.Rules
	current := []site.Site{shop, files, near}
	l.begin(current...)
	visitors := []visitor{
		{"127.0.0.1", "", "", ""}, {"127.0.0.1", "", "", "ann:" + labPassword}, {"127.0.3.1", "203.0.113.9", "", "ann:" + labPassword},
		{"127.0.2.9", "198.51.100.4", "", ""}, {"127.0.2.9", "198.51.100.4", "", "ann:" + labPassword}, {"127.0.2.9", "198.51.100.4", "", "ann:wrong"},
		{"127.0.2.9", "198.51.100.4", "", "eve:" + labPassword}, {"127.0.2.9", "203.0.113.9", "", "ann:" + labPassword}, {"127.0.2.9", "203.0.113.7", "", "ann:" + labPassword},
		{"127.0.2.9", "", "", "ann:" + labPassword}, {"127.0.2.9", "nonsense", "", "ann:" + labPassword}, {"127.0.2.9", "2001:db8::7", "", "ann:" + labPassword},
		{"127.0.5.8", "", "", "ann:" + labPassword}, {"127.0.5.7", "", "", "ann:" + labPassword}, {"127.0.7.3", "", "", ""}, {"127.0.7.3", "203.0.113.9", "x gptbot/2", ""},
		{"127.0.2.9", "198.51.100.4", "x gptbot/2", "ann:" + labPassword}, {"127.0.2.9", "198.51.100.4", "ClaudeBot", "ann:" + labPassword}, {"127.0.7.3", "", "x/BAD", ""},
	}
	tried := 0
	for mask := range 32 {
		r := site.Routing{Format: 2, Redirects: []site.Redirect{{From: "/home", To: "/start", Code: 308}}, Logs: &site.AccessLog{Format: "json", Days: 14}}
		if mask&1 != 0 {
			r.Access = all.Access
		}
		r.CloudflareOnly, r.BotFilter = mask&2 != 0, mask&4 != 0
		if mask&8 != 0 {
			r.Login = all.Login
		}
		if mask&16 != 0 {
			r.Exceptions = all.Exceptions
		}
		r = r.Current()
		next, still := shop, files
		names := *shop.Route
		names.Rules = &r
		next.Route = &names
		still.Route = &site.Route{Rules: &r}
		wanted := []site.Site{next, still, near}
		l.install(current, wanted)
		current = wanted
		for _, s := range wanted {
			l.until(func() error { return l.Verify(ctx, s) })
			require(t, l.VerifyProtection(ctx, s))
		}
		require(t, l.VerifyRules(ctx, next))
		for _, name := range []string{"www.shop.test", "old.shop.test"} {
			require(t, l.VerifyName(ctx, next, name))
		}
		for _, v := range visitors {
			headers := []string{"User-Agent", v.program}
			if v.reported != "" {
				headers = append(headers, "CF-Connecting-IP", v.reported)
			}
			if v.login != "" {
				headers = append(headers, "login", v.login)
			}
			check := func(host, path string, want int) (*http.Response, string) {
				t.Helper()
				tried++
				resp, body := l.from(v.address, "https://"+host+":8443", path, headers...)
				if resp.StatusCode != want {
					t.Errorf("rules %05b, %s%s, %+v: %d, not %d", mask, host, path, v, resp.StatusCode, want)
				}
				if want >= 400 && (resp.Header.Get("X-Keelstead-Revision") != "" || resp.Header.Get("Cache-Control") != "no-store" && want == 403) {
					t.Error("a refusal shows the site or may stay in a cache", resp.Header)
				}
				return resp, body
			}
			want := expected(r, v, false)
			_, body := check("shop.test", "/x", want)
			check("files.test", "/", want)
			check("www.shop.test", "/webhooks/pay", expected(r, v, true))
			moved := func(code, to int) int {
				if code == 200 {
					return to
				}
				return code
			}
			check("shop.test", "/home", moved(want, 308))
			// The name that only redirects asks for no password.
			check("old.shop.test", "/x", moved(expected(r, v, true), 301))
			if resp, _ := l.from(v.address, "https://near.shop.test:8443", "/x", headers...); resp.StatusCode != 200 {
				t.Error("the rules work for another site", resp.StatusCode)
			}
			if want != 200 {
				continue
			}
			var e echo
			require(t, json.Unmarshal([]byte(body), &e))
			address := v.address
			if r.CloudflareOnly && strings.HasPrefix(v.address, "127.0.2.") && v.reported != "" {
				address = v.reported
			}
			if got := e.Header.Get("X-Forwarded-For"); got != address {
				t.Errorf("rules %05b, %+v: the application sees %q", mask, v, got)
			}
			if r.CloudflareOnly && !strings.HasPrefix(v.address, "127.0.2.") && e.Header.Get("CF-Connecting-IP") != "" {
				t.Error("an invented address reaches the application")
			}
			if entered := r.Login != nil && !(len(r.Exceptions) > 0 && strings.HasPrefix(v.address, "127.0.7.")); entered && e.Header.Get("Authorization") != "" {
				t.Error("the application gets the password of a visitor")
			}
		}
	}
	t.Log("answers compared:", tried, "reloads:", l.loads)
}

// What a visitor can write so that a path looks open and is not, and the secret
// of Keelstead's own checks sent by somebody else.
func TestCaddyProtectionTricks(t *testing.T) {
	l := newCaddyLab(t)
	ctx := t.Context()
	shop, near := route("shop.test", echoServer(t, "one")), route("near.shop.test", echoServer(t, "near"))
	shop.ID, near.ID = importedID, privateID
	l.protect(shop.ID, hashed(t, "ann", labPassword))
	r := site.Routing{Format: 2, Login: &site.Login{OpenPaths: []string{"/webhooks/", "/ping", "/exact"}}, Logs: &site.AccessLog{Format: "json", Days: 14},
		Headers: []site.Header{{On: "request", Name: "X-Region", Value: "eu"}}, BotFilter: true}
	shop.Route = &site.Route{Rules: &r}
	l.begin(shop, near)
	require(t, l.VerifyProtection(ctx, shop))

	const base = "https://shop.test:8443"
	for path, want := range map[string]int{
		"/webhooks/": 200, "/webhooks/a/b?x=//y/../z": 200, "/WEBHOOKS/x": 200, "/ping": 200, "/ping?x": 200, "/exact": 200, "/webhooks/a%20b": 200,
		"/": 401, "/webhooks": 401, "/webhooks-admin": 401, "/webhooksx/": 401, "/ping/": 401, "/ping/x": 401, "/pings": 401, "/exact.php": 401,
		"/webhooks/../admin": 401, "/webhooks/./x": 401, "/webhooks/..": 401, "/webhooks/%2e%2e/admin": 401, "/webhooks/.%2e/admin": 401, "/webhooks/%2E%2E%2Fadmin": 401,
		"/webhooks%2f..%2fadmin": 401, "/webhooks%2Fx": 401, "/webhooks/..%2fadmin": 401, "/webhooks/%252e%252e/admin": 401, "//webhooks/x": 401, "/webhooks//x": 401,
		"/webhooks/..;/admin": 401, "/webhooks/..%3b/admin": 401, "/webhooks/..%5cadmin": 401, `/webhooks/..\admin`: 401, "/webhooks/x%00": 401, "/admin/../webhooks/x": 401, "/admin/..%2fping": 401,
	} {
		if resp, _ := l.from("127.0.3.1", base, path); resp.StatusCode != want {
			t.Error(path, resp.StatusCode, want)
		}
	}
	resp, body := l.from("127.0.3.1", base, "/x", "login", "ann:"+labPassword)
	var e echo
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &e) != nil || e.Header.Get("Authorization") != "" || e.Header.Get("X-Region") != "eu" {
		t.Error("headers of the site", resp.StatusCode, body)
	}
	if resp.Header.Get("CDN-Cache-Control") != "no-store" {
		t.Error("a cache may answer without a password", resp.Header)
	}
	if resp, _ = l.from("127.0.3.1", base, "/ping"); resp.Header.Get("CDN-Cache-Control") != "" {
		t.Error("an open path", resp.Header)
	}

	secret, err := l.checkSecret(shop.ID)
	require(t, err)
	for _, c := range []struct {
		address string
		headers []string
		want    int
	}{
		{"127.0.0.1", []string{checkHeader, secret}, 200},
		{"127.0.3.1", []string{checkHeader, secret}, 401}, // Known, but from outside.
		{"127.0.0.1", []string{checkHeader, strings.Repeat("0", 64)}, 401},
		{"127.0.0.1", []string{checkHeader, ""}, 401},
		{"127.0.0.1", []string{checkHeader, "{file." + protectionDir + "/" + shop.ID + ".check}"}, 401},
		{"127.0.0.1", []string{checkHeader, secret, checkHeader, "x"}, 401},
		{"127.0.0.1", []string{"X-Forwarded-For", "127.0.0.1"}, 401},
		{"127.0.3.1", []string{"X-Forwarded-For", "127.0.0.1", "X-Real-IP", "127.0.0.1", "Forwarded", "for=127.0.0.1", checkHeader, secret}, 401},
	} {
		if resp, _ = l.from(c.address, base, "/", c.headers...); resp.StatusCode != c.want {
			t.Error(c.address, len(c.headers), resp.StatusCode, c.want)
		}
	}
	for _, path := range []string{"/", "/ping"} { // Behind the rules and on an open path.
		if _, body = l.from("127.0.0.1", base, path, checkHeader, secret); strings.Contains(body, secret) || strings.Contains(strings.ToLower(body), "proxy-authorization") {
			t.Error("the application sees the secret of the checks")
		}
	}
	if _, body = l.from("127.0.3.1", base, "/ping", checkHeader, "wrong"); strings.Contains(strings.ToLower(body), "proxy-authorization") {
		t.Error("the application sees the header of the checks")
	}
	// Neither the secret nor a hash can be read from Caddy itself.
	resp, err = http.Get("http://localhost:2019/config/")
	require(t, err)
	config, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if bytes.Contains(config, []byte("$2a$")) || bytes.Contains(config, []byte(secret)) || !bytes.Contains(config, []byte(".hash}")) {
		t.Error("the running configuration holds a hash or the secret")
	}
	l.until(func() error {
		data, err := os.ReadFile(AccessLog(shop.ID))
		if err == nil && !bytes.Contains(data, []byte(`"/exact.php"`)) {
			err = errors.New("not in the log yet")
		}
		for _, private := range []string{secret, `"ann`, labPassword} {
			if bytes.Contains(data, []byte(private)) {
				t.Fatal("the log has", private)
			}
		}
		return err
	})

	// Another password counts from the reload on, and the old one no more.
	l.protect(shop.ID, hashed(t, "ann", "the-next-password"))
	require(t, l.Reload(ctx))
	for login, want := range map[string]int{"ann:" + labPassword: 401, "ann:the-next-password": 200} {
		if resp, _ = l.from("127.0.3.1", base, "/", "login", login); resp.StatusCode != want {
			t.Error("after the change", login, resp.StatusCode)
		}
	}
	require(t, l.Verify(ctx, shop))
	require(t, l.VerifyProtection(ctx, shop))
	if resp, _ = l.from("127.0.0.1", base, "/", checkHeader, secret); resp.StatusCode != 401 {
		t.Error("the secret from before the change still works")
	}

	// After a crash Caddy finds the socket of its passwords still there.
	require(t, l.server.Process.Kill())
	l.server.Wait()
	if _, err = os.Stat(loginSocket); err != nil {
		t.Error("no socket stayed, so this proves nothing", err)
	}
	again := exec.Command("caddy", "run", "--config", l.path)
	require(t, again.Start())
	defer func() { again.Process.Kill(); again.Wait() }()
	l.until(func() error { return l.Verify(ctx, shop) })
	require(t, l.VerifyProtection(ctx, shop))
	if resp, _ = l.from("127.0.3.1", base, "/", "login", "ann:the-next-password"); resp.StatusCode != 200 {
		t.Error("after a crash", resp.StatusCode)
	}
	if info, err := os.Stat(loginSocket); err != nil || info.Mode().Perm() != 0600 {
		t.Error("others can open the socket", info, err)
	}
	secret, err = l.checkSecret(shop.ID)
	require(t, err)

	// Lost files keep the site closed, and Caddy does not load the next change.
	require(t, os.Remove(filepath.Join(l.protectedDir(), shop.ID+".check")))
	if resp, _ = l.from("127.0.0.1", base, "/", checkHeader, secret); resp.StatusCode != 401 {
		t.Error("open without its secret", resp.StatusCode)
	}
	require(t, os.Remove(filepath.Join(l.protectedDir(), shop.ID+".accounts")))
	if err = l.Reload(ctx); err == nil {
		t.Error("Caddy accepts a login without its names")
	}
	if resp, _ = l.from("127.0.3.1", base, "/"); resp.StatusCode != 401 {
		t.Error("open after a refused reload", resp.StatusCode)
	}

	// The opposite check notices a site that Caddy serves without its rules.
	plain := shop
	plain.Route = nil
	l.protect(shop.ID, hashed(t, "ann", labPassword))
	l.install([]site.Site{shop, near}, []site.Site{plain, near})
	l.until(func() error { return l.Verify(ctx, plain) })
	if err = l.VerifyProtection(ctx, shop); !errors.Is(err, ErrOpen) {
		t.Error("an open site passes as protected", err)
	}
}

// The first site that uses the address from Cloudflare changes nothing for a
// second one: not its part of the file, not what it sees or logs, and not its
// open connections.
func TestCaddyCloudflareNeighbor(t *testing.T) {
	l := newCaddyLab(t)
	ctx := t.Context()
	shop, near := route("shop.test", echoServer(t, "one")), route("near.shop.test", echoServer(t, "near"))
	shop.ID, near.ID = importedID, privateID
	near.Route = &site.Route{Rules: &site.Routing{Format: 1, RealIP: true, Logs: &site.AccessLog{Format: "json", Days: 14}}}
	l.protect(shop.ID)
	before := []site.Site{shop, near}
	l.begin(before...)
	const base = "https://near.shop.test:8443"
	sees := func() string {
		_, body := l.from("127.0.2.9", base, "/seen", "CF-Connecting-IP", "198.51.100.4", "X-Forwarded-For", "198.51.100.5", "User-Agent", "x")
		var e echo
		require(t, json.Unmarshal([]byte(body), &e))
		return fmt.Sprint(e.Header)
	}
	logged := func(lines int) (out []string) {
		l.until(func() error {
			data, err := os.ReadFile(AccessLog(near.ID))
			out = nil
			for line := range bytes.Lines(data) {
				var x struct {
					Request struct {
						Remote  string `json:"remote_ip"`
						Client  string `json:"client_ip"`
						Address string `json:"uri"`
					}
				}
				if json.Unmarshal(line, &x) == nil && x.Request.Address == "/seen" {
					out = append(out, x.Request.Remote+" "+x.Request.Client)
				}
			}
			if err == nil && len(out) < lines {
				err = errors.New("not in the log yet")
			}
			return err
		})
		return out
	}
	first := sees()
	conn, err := tls.Dial("tcp", "127.0.0.1:8443", &tls.Config{InsecureSkipVerify: true, ServerName: near.Domain})
	require(t, err)
	defer conn.Close()
	require(t, conn.SetDeadline(time.Now().Add(20*time.Second)))
	fmt.Fprintf(conn, "GET /socket HTTP/1.1\r\nHost: near.shop.test:8443\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	buf := make([]byte, 4096)
	_, err = conn.Read(buf)
	require(t, err)

	only := shop
	only.Route = &site.Route{Rules: &site.Routing{Format: 2, CloudflareOnly: true}}
	l.install(before, []site.Site{only, near})
	l.until(func() error { return l.VerifyProtection(ctx, only) })
	if resp, _ := l.from("127.0.2.9", "https://shop.test:8443", "/", "CF-Connecting-IP", "198.51.100.4"); resp.StatusCode != 200 {
		t.Error("through Cloudflare", resp.StatusCode)
	}
	if after := sees(); after != first || !strings.Contains(first, "X-Real-Ip:[127.0.2.9]") {
		t.Errorf("the second site sees something else:\n%s\n%s", first, after)
	}
	if lines := logged(2); !slices.Equal(lines, []string{"127.0.2.9 127.0.2.9", "127.0.2.9 127.0.2.9"}) {
		t.Error("the second site logs something else", lines)
	}
	fmt.Fprint(conn, "still here")
	if n, err := conn.Read(buf); err != nil || string(buf[:n]) != "still here" {
		t.Error("an open connection of the second site ended", err)
	}
	a, err := Render(before)
	require(t, err)
	b, err := Render([]site.Site{only, near})
	require(t, err)
	part := func(c Config) string {
		_, rest, _ := strings.Cut(string(c.File), "\nhttps://near.shop.test:8443 {")
		text, _, _ := strings.Cut(rest, "\n}\n")
		return text
	}
	if part(a) != part(b) || !bytes.HasPrefix(b.File, []byte(globalOptions)) {
		t.Error("the part of the second site changed")
	}
}

// Many wrong passwords for a known name must not slow another site.
// Caddy writes the headers of a request that failed into the journal, where more
// people can read than root.
func TestCaddyFailedCheckKeepsSecret(t *testing.T) {
	l := newCaddyLab(t)
	app := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	shop := route("shop.test", uint16(app.Listener.Addr().(*net.TCPAddr).Port))
	shop.ID = importedID
	l.protect(shop.ID, hashed(t, "ann", labPassword))
	shop.Route = &site.Route{Rules: &site.Routing{Format: 2, Login: &site.Login{}}}
	l.begin(shop)
	secret, err := l.checkSecret(shop.ID)
	require(t, err)
	app.Close()
	if l.Verify(t.Context(), shop) == nil {
		t.Fatal("a check without an application passed")
	}
	l.until(func() error {
		data, err := os.ReadFile(l.output)
		if err == nil && !bytes.Contains(data, []byte("connection refused")) {
			err = errors.New("not in the journal yet")
		}
		if bytes.Contains(data, []byte(secret)) {
			t.Error("the journal has the secret of the checks")
			return nil
		}
		return err
	})
}

func TestCaddyManyWrongPasswords(t *testing.T) {
	l := newCaddyLab(t)
	ctx := t.Context()
	shop, near := route("shop.test", echoServer(t, "one")), route("near.shop.test", echoServer(t, "near"))
	shop.ID, near.ID = importedID, privateID
	l.protect(shop.ID, hashed(t, "ann", labPassword))
	shop.Route = &site.Route{Rules: &site.Routing{Format: 2, Login: &site.Login{}}}
	l.begin(shop, near)
	attack := func(name string, run time.Duration) (int, []time.Duration) {
		stop, cancel := context.WithTimeout(ctx, run)
		defer cancel()
		var wait sync.WaitGroup
		var mu sync.Mutex
		tries := 0
		for worker := range 20 {
			wait.Go(func() {
				client := http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: shop.Domain}}}
				for i := 0; name != "" && stop.Err() == nil; i++ {
					req, _ := http.NewRequestWithContext(stop, "GET", "https://127.0.0.1:8443/", nil)
					req.Host = "shop.test:8443"
					req.SetBasicAuth(name, fmt.Sprint(worker, "-", i))
					if resp, err := client.Do(req); err == nil {
						resp.Body.Close()
						mu.Lock()
						tries++
						mu.Unlock()
					}
				}
			})
		}
		var times []time.Duration
		for stop.Err() == nil {
			start := time.Now()
			if resp, _ := l.from("127.0.0.1", "https://near.shop.test:8443", "/x"); resp.StatusCode != 200 {
				t.Error("the other site answers", resp.StatusCode)
			}
			times = append(times, time.Since(start))
			time.Sleep(10 * time.Millisecond)
		}
		wait.Wait()
		slices.Sort(times)
		return tries, times
	}
	for _, name := range []string{"", "ann", "eve"} {
		tries, times := attack(name, 5*time.Second)
		middle, slow := times[len(times)/2], times[len(times)*95/100]
		t.Logf("name %q: %d wrong passwords in 5 s; the other site: middle %v, 95 of 100 within %v, longest %v", name, tries, middle.Round(100*time.Microsecond), slow.Round(100*time.Microsecond), times[len(times)-1].Round(100*time.Microsecond))
		if slow > 100*time.Millisecond {
			t.Error("the other site became slow")
		}
	}
}

// A certificate arrives for a name although every rule would refuse the
// authority that checks it.
func TestCaddyProtectedCertificate(t *testing.T) {
	if os.Getenv("KEELSTEAD_TEST_CADDY") == "1" && os.Getenv("KEELSTEAD_TEST_CADDY_CHILD") == "" {
		cmd := exec.Command(os.Args[0], "-test.v", "-test.run", "^TestCaddyProtectedCertificate$")
		cmd.Env = append(os.Environ(), "KEELSTEAD_TEST_CADDY_CHILD=1")
		output, err := cmd.CombinedOutput()
		t.Log(string(output))
		require(t, err)
		return
	}
	l := newCaddyLab(t)
	ctx := t.Context()
	names := []string{"shop.example.org", "www.shop.example.org", "old.shop.example.org"}
	newAuthority(l, names...)
	shop := route(names[0], echoServer(t, "one"))
	shop.Mode, shop.ID = "public", importedID
	shop.Route = &site.Route{Names: []site.Name{{Name: names[2]}, {Name: names[1], Serves: true}}, Code: 301,
		Rules: &site.Routing{Format: 2, CloudflareOnly: true, BotFilter: true, Login: &site.Login{}, Access: []site.AccessRule{{Type: "network", Match: "127.0.0.0/8", Action: "deny"}}}}
	l.protect(shop.ID, hashed(t, "ann", labPassword))
	l.install(nil, []site.Site{shop})
	l.until(func() error {
		for _, name := range names {
			if !l.StoredCertificate(shop, name) {
				return errors.New("no certificate for " + name)
			}
		}
		return nil
	})
	require(t, l.Verify(ctx, shop))
	require(t, l.VerifyName(ctx, shop, names[1]))
	require(t, l.VerifyName(ctx, shop, names[2]))
	require(t, l.VerifyProtection(ctx, shop))
	for _, name := range names {
		if resp, _ := l.from("127.0.0.1", "http://"+name, "/x"); resp.StatusCode != 403 {
			t.Error("plain HTTP", name, resp.StatusCode)
		}
	}
	open := shop
	open.Route = &site.Route{Names: shop.Route.Names, Code: 301, Rules: &site.Routing{Format: 2, Login: &site.Login{}}}
	l.install([]site.Site{shop}, []site.Site{open})
	if resp, _ := l.from("127.0.0.1", "http://"+names[0], "/x"); resp.StatusCode != 308 || resp.Header.Get("WWW-Authenticate") != "" {
		t.Error("a password over plain HTTP", resp.StatusCode)
	}
}
