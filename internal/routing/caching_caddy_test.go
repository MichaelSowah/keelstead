// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// cachedApp answers each path with these headers and status 200, or the one in
// "status".
var cachedApp = map[string]map[string]string{
	"/a.css":           {"Content-Type": "text/css; charset=UTF-8"},
	"/B.JS":            {"Content-Type": "application/javascript"},
	"/c.png":           {"Content-Type": "image/png"},
	"/d.woff2":         {"Content-Type": "font/woff2"},
	"/own.css":         {"Content-Type": "text/css", "Cache-Control": "no-cache"},
	"/expires.css":     {"Content-Type": "text/css", "Expires": "Thu, 01 Jan 1970 00:00:00 GMT"},
	"/cookie.css":      {"Content-Type": "text/css", "Set-Cookie": "a=b"},
	"/gone.js":         {"Content-Type": "text/html"}, // An application with one page.
	"/missing.css":     {"Content-Type": "text/css", "status": "404"},
	"/downloads/a.css": {"Content-Type": "text/css"},
	"/avatar":          {"Content-Type": "image/png"},
	"/page":            {"Content-Type": "text/html"},
	"/login":           {"Content-Type": "text/html", "Set-Cookie": "session=1", "Cache-Control": "no-store, private"},
	"/form":            {"Content-Type": "text/html", "Set-Cookie": "session=1"},
	"/lasting":         {"Content-Type": "text/html", "Cache-Control": "max-age=999"},
	"/error":           {"Content-Type": "text/html", "status": "500"},
	"/marked":          {"Content-Type": "text/html", keepHeader: "1"},
}

func cachedServer(t *testing.T) uint16 {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := 200
		for name, value := range cachedApp[r.URL.Path] {
			if name == "status" {
				fmt.Sscan(value, &code)
				continue
			}
			w.Header().Set(name, value)
		}
		w.WriteHeader(code)
		fmt.Fprint(w, strings.Repeat("x", 2000))
	}))
	t.Cleanup(srv.Close)
	return uint16(srv.Listener.Addr().(*net.TCPAddr).Port)
}

// Both cache policies against a real Caddy. A page with a login never gets a
// lifetime.
func TestCaddyCaching(t *testing.T) {
	l := newCaddyLab(t)
	shop := route("shop.test", cachedServer(t))
	shop.ID = importedID
	files := filesSite(1, "a", "")
	dir := filepath.Join(static.Root, files.ID, files.Active.Digest, "public")
	require(t, os.MkdirAll(dir, 0755))
	for name, text := range map[string]string{"index.html": "start", "a.css": "a{}"} {
		require(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0644))
	}
	files.Active.IndexHash = fmt.Sprintf("%x", sha256.Sum256([]byte("start")))
	l.protect(shop.ID, hashed(t, "ann", labPassword))
	current := []site.Site{shop, files}
	l.begin(current...)

	const week = "max-age=604800"
	assets := map[string]string{"/a.css": week, "/B.JS": week, "/c.png": week, "/d.woff2": week, "/own.css": "no-cache",
		"/expires.css": "", "/cookie.css": "", "/gone.js": "", "/missing.css": "", "/downloads/a.css": ""}
	pages := map[string]map[string]string{
		"":           {"/avatar": "", "/page": "", "/login": "no-store, private", "/form": "", "/lasting": "max-age=999", "/error": "", "/marked": ""},
		"no-store":   {"/avatar": "no-store", "/page": "no-store", "/login": "no-store", "/form": "no-store", "/lasting": "no-store", "/error": "no-store", "/marked": "no-store"},
		"revalidate": {"/avatar": "no-cache", "/page": "no-cache", "/login": "no-store, private", "/form": "no-cache", "/lasting": "no-cache", "/error": "no-cache"},
		"private":    {"/avatar": "private, max-age=300", "/page": "private, max-age=300", "/login": "no-store, private", "/form": "", "/lasting": "private, max-age=300", "/error": ""},
	}
	use := func(change func(*site.Routing)) {
		t.Helper()
		r := site.Routing{Format: 1, Compression: "zstd"}
		change(&r)
		r = r.Current()
		next, still := shop, files
		next.Route, still.Route = &site.Route{Rules: &r}, &site.Route{Rules: &r}
		wanted := []site.Site{next, still}
		if r.Login != nil {
			wanted[1] = files
		}
		l.install(current, wanted)
		current = wanted
		for _, s := range wanted {
			l.until(func() error { return l.Verify(t.Context(), s) })
		}
	}
	tried := 0
	check := func(url, path, want string, headers ...string) {
		t.Helper()
		tried++
		resp, _ := l.ask("GET", url+path, nil, headers...)
		if got := strings.Join(resp.Header.Values("Cache-Control"), "|"); got != want || resp.Header.Get(keepHeader) != "" && path != "/marked" {
			t.Errorf("%s: %q, want %q %v", path, got, want, resp.Header)
		}
	}
	const app = "https://shop.test:8443"
	for policy, wanted := range pages {
		for _, on := range []bool{true, false} {
			use(func(r *site.Routing) {
				r.CachePolicy = policy
				if on {
					r.Assets = &site.AssetCache{Lifetime: "week", Except: []string{"/downloads/"}}
				}
			})
			for path, want := range wanted {
				check(app, path, want)
			}
			for path, want := range assets {
				if !on && want == week {
					want = ""
				}
				check(app, path, want)
			}
			static := ""
			if on {
				static = week
			}
			check("https://files.test:8443", "/a.css", static)
			check("https://files.test:8443", "/gone.css", "") // Its answer is the page.
			if resp, _ := l.ask("POST", app+"/a.css", strings.NewReader("x")); resp.Header.Get("Cache-Control") != "" {
				t.Error("a sent form has a lifetime")
			}
			if resp, _ := l.ask("GET", app+"/a.css", nil, "Accept-Encoding", "gzip"); resp.Header.Get("Content-Encoding") != "gzip" || on && resp.Header.Get("Cache-Control") != week {
				t.Error("compressed:", resp.Header)
			}
		}
	}
	// With a login only the visitor's own browser may keep a file.
	use(func(r *site.Routing) {
		r.Assets, r.Login = &site.AssetCache{Lifetime: "hour"}, &site.Login{}
	})
	check(app, "/a.css", "private, max-age=3600", "Authorization", "Basic YW5uOnJpZ2h0LXBhc3N3b3JkLTE=")
	check(app, "/a.css", "no-store") // The question for a password.

	// A staging copy is never stored, whatever it took from production.
	copied := shop
	copied.EnvironmentName = "staging"
	copied.Route = &site.Route{Rules: &site.Routing{Format: 2, CachePolicy: "private", Assets: &site.AssetCache{Lifetime: "year"}}}
	if !copied.Isolated() {
		t.Fatal("not a staging copy")
	}
	l.install(current, []site.Site{copied})
	l.until(func() error { return l.Verify(t.Context(), copied) })
	for path := range cachedApp {
		check(app, path, "no-store")
	}
	t.Log(tried, "answers")
}

// The errors of one site go into its own file, with nothing of another site
// and nothing that a visitor sent besides the path.
func TestCaddyErrorLog(t *testing.T) {
	l := newCaddyLab(t)
	online := func(name, id string) (site.Site, *httptest.Server) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/own-error" {
				w.WriteHeader(500)
			}
		}))
		t.Cleanup(srv.Close)
		s := route(name, uint16(srv.Listener.Addr().(*net.TCPAddr).Port))
		s.ID = id
		return s, srv
	}
	shop, one := online("shop.test", importedID)
	near, two := online("near.shop.test", privateID)
	quiet, three := online("quiet.test", "00000005-0000-4000-8000-000000000001")
	shop.Route = &site.Route{Rules: site.NewRouting(true), Names: []site.Name{{Name: "www.shop.test", Serves: true}}, Code: 301}
	near.Route = &site.Route{Rules: &site.Routing{Format: 2, Errors: &site.ErrorLog{Days: 3}}}
	quiet.Route = &site.Route{Rules: &site.Routing{Format: 1, Logs: &site.AccessLog{Format: "json", Days: 3}}}
	sites := []site.Site{shop, near, quiet}
	for _, s := range sites {
		require(t, os.RemoveAll(ErrorLog(s.ID)))
		require(t, os.RemoveAll(AccessLog(s.ID)))
	}
	l.begin(sites...)
	l.ask("GET", "https://shop.test:8443/own-error", nil)
	for _, srv := range []*httptest.Server{one, two, three} {
		srv.Close()
	}
	for _, name := range []string{"shop.test", "www.shop.test", "near.shop.test", "quiet.test"} {
		if resp, _ := l.ask("GET", "https://"+name+":8443/store?token=private-value", nil, "Cookie", "a=private-value", "Authorization", "Bearer private-value"); resp.StatusCode != 502 {
			t.Fatal(name, resp.StatusCode)
		}
	}
	for _, x := range []struct {
		id    string
		hosts []string
	}{{shop.ID, []string{"shop.test:8443", "www.shop.test:8443"}}, {near.ID, []string{"near.shop.test:8443"}}} {
		data, err := os.ReadFile(ErrorLog(x.id))
		require(t, err)
		info, err := os.Stat(ErrorLog(x.id))
		require(t, err)
		if strings.Contains(string(data), "private-value") || info.Mode().Perm() != 0640 {
			t.Errorf("%v %s", info.Mode(), data)
		}
		var hosts []string
		for line := range strings.Lines(string(data)) {
			var got struct {
				Status  int
				Msg     string
				Request struct{ Host, URI, Method string }
			}
			require(t, json.Unmarshal([]byte(line), &got))
			if got.Status != 502 || got.Request.URI != "/store?" || got.Request.Method != "GET" || !strings.Contains(got.Msg, "refused") {
				t.Error(line)
			}
			hosts = append(hosts, got.Request.Host)
		}
		if fmt.Sprint(hosts) != fmt.Sprint(x.hosts) {
			t.Error(hosts, x.hosts)
		}
	}
	if _, err := os.Stat(ErrorLog(quiet.ID)); !os.IsNotExist(err) {
		t.Error("a log that is off", err)
	}
	if _, err := os.Stat(AccessLog(near.ID)); !os.IsNotExist(err) {
		t.Error("an access log that is off", err)
	}
	if data, err := os.ReadFile(AccessLog(shop.ID)); err != nil || strings.Count(string(data), "/store") != 2 {
		t.Error("the access log beside it", err, string(data))
	}
}
