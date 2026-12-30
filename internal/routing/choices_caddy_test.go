// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// published puts files into the store as a deployment does and returns the
// version for them. A version without choices is one from before inventory 37.
func (l *caddyLab) published(revision int64, choices site.Static, files map[string]string) site.Site {
	l.Helper()
	src, err := filepath.EvalSymlinks(l.TempDir())
	require(l.T, err)
	for name, text := range files {
		path := filepath.Join(src, name)
		require(l.T, os.MkdirAll(filepath.Dir(path), 0755))
		require(l.T, os.WriteFile(path, []byte(text), 0644))
	}
	s := filesSite(revision, "a", "")
	s.SPA = false
	if choices != (site.Static{}) {
		choices.Rule, choices.Origin = site.TerminalRule, "terminal"
	}
	s.Active.Static, s.Chosen = choices, true
	require(l.T, os.MkdirAll(static.Root, 0755))
	b, err := static.Publish(l.Context(), static.Root, s.ID, src, site.TerminalRule, func(b static.Manifest) error { return nil }, false)
	require(l.T, err)
	s.Active.Digest, s.Active.IndexHash = b.Digest(), b.IndexOf(s.Active)
	return s
}

const filesURL = "https://files.test:8443"

// Each choice against a real Caddy. After the first version with choices no
// switch and no rollback loads the rules again.
func TestCaddyChoices(t *testing.T) {
	l := newCaddyLab(t)
	ctx := t.Context()
	pages := map[string]string{
		"index.html": "start", "about.html": "about", "404.html": "own missing page", "app.js": "script",
		"both.html": "file both", "both/index.html": "folder both", "blog.html": "blog", "blog/first.html": "first post",
		"docs/index.html": "docs", "Team.html": "team", "with space.html": "space", "a%b.html": "percent", "what?.html": "question",
		"list[1].html": "brackets", "data.json": "{}",
	}
	with := func(change map[string]string) map[string]string {
		out := map[string]string{}
		for name, text := range pages {
			out[name] = text
		}
		for name, text := range change {
			if out[name] = text; text == "" {
				delete(out, name)
			}
		}
		return out
	}
	old := l.published(1, site.Static{}, pages)
	old.Chosen = false
	l.install(nil, []site.Site{old})
	l.until(func() error { return l.Verify(ctx, old) })
	current := []site.Site{old}
	use := func(s site.Site) {
		t.Helper()
		l.install(current, []site.Site{s})
		current = []site.Site{s}
		require(t, l.Verify(ctx, s))
	}
	type answer struct {
		status int
		body   string
	}
	check := func(name string, wanted map[string]answer) {
		t.Helper()
		for path, want := range wanted {
			resp, body := l.ask("GET", filesURL+path, nil)
			if resp.StatusCode != want.status || body != want.body {
				t.Errorf("%s %s: %d %q, want %d %q", name, path, resp.StatusCode, body, want.status, want.body)
			}
			if resp.Header.Get("X-Keelstead-Revision") != fmt.Sprint(current[0].Revision) {
				t.Errorf("%s %s: revision %v", name, path, resp.Header)
			}
		}
	}
	missing := answer{404, ""}
	before := map[string]answer{"/": {200, "start"}, "/about.html": {200, "about"}, "/about": missing, "/nothing": missing, "/docs/": {200, "docs"}, "/404.html": {200, "own missing page"}}
	check("before", before)
	loads := l.loads

	// Its first version with choices loads the rules once.
	use(l.published(2, site.Static{Index: "index.html", Missing: site.MissingPage, Clean: true}, with(map[string]string{"index.html": "start 2"})))
	if l.loads != loads+1 {
		t.Fatal("reloads:", l.loads-loads)
	}
	loads = l.loads
	own := answer{404, "own missing page"}
	check("clean", map[string]answer{
		"/": {200, "start 2"}, "/index.html": {200, "start 2"}, "/about": {200, "about"}, "/about?a=b": {200, "about"}, "/about.html": {200, "about"},
		"/about/": own, "/nothing": own, "/nothing/deep.js": own, "/both/": {200, "folder both"}, "/blog": {200, "blog"}, "/blog/": own, "/blog/first": {200, "first post"},
		"/docs/": {200, "docs"}, "/Team": {200, "team"}, "/team": own, "/with%20space": {200, "space"}, "/a%25b": {200, "percent"}, "/what%3F": {200, "question"},
		"/list%5B1%5D": {200, "brackets"}, "/list1": own, "/*": own, "/a*": own, "/404": own, "/404.html": {200, "own missing page"},
		"/%2e%2e/manifest": own, "/..%2fmanifest.json": own, "/%7Bvars.ks_index%7D": own, "/app": own, "/data.json": {200, "{}"},
	})
	for path, want := range map[string]string{"/both": "both/", "/docs": "docs/"} {
		if resp, _ := l.ask("GET", filesURL+path, nil); resp.StatusCode/100 != 3 || resp.Header.Get("Location") != want && resp.Header.Get("Location") != "/"+want {
			t.Error(path, resp.StatusCode, resp.Header)
		}
	}
	for _, headers := range [][]string{{"If-None-Match", "*"}, {"Range", "bytes=0-2"}, {"If-Modified-Since", "Fri, 01 Jan 2100 00:00:00 GMT"}} {
		if resp, body := l.ask("GET", filesURL+"/nothing", nil, headers...); resp.StatusCode != 404 || body != "own missing page" || resp.Header.Get("Cache-Control") != "no-cache" {
			t.Error(headers, resp.StatusCode, body, resp.Header)
		}
	}
	if resp, body := l.ask("HEAD", filesURL+"/nothing", nil); resp.StatusCode != 404 || body != "" || resp.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Error("HEAD", resp.StatusCode, resp.Header)
	}
	for _, path := range []string{"/nothing", "/about", "/"} {
		if resp, body := l.ask("POST", filesURL+path, strings.NewReader("x")); resp.StatusCode/100 != 4 || body != "" {
			t.Error("POST", path, resp.StatusCode, body)
		}
	}
	if resp, _ := l.ask("GET", filesURL+"/about", nil, "Range", "bytes=0-1"); resp.StatusCode != 206 {
		t.Error("part of a file:", resp.StatusCode)
	}

	// Another index file, without a page for missing addresses.
	use(l.published(3, site.Static{Index: "home.html", Clean: true}, with(map[string]string{"index.html": "", "home.html": "home"})))
	check("index file", map[string]answer{"/": {200, "home"}, "/home": {200, "home"}, "/nothing": missing, "/about": {200, "about"}, "/docs/": {200, "docs"}})

	// A single page answers what looks like a page, and never a script.
	use(l.published(4, site.Static{Index: "home.html", SPA: true, Clean: true}, with(map[string]string{"home.html": "application"})))
	check("single page", map[string]answer{"/": {200, "application"}, "/orders/12": {200, "application"}, "/gone.js": missing, "/assets/gone": missing, "/about": {200, "about"}, "/data.json": {200, "{}"}})

	// A rollback, also to the version from before.
	use(l.published(5, site.Static{Index: "index.html", Missing: site.MissingPage, Clean: true}, with(map[string]string{"index.html": "start 2"})))
	check("rollback", map[string]answer{"/": {200, "start 2"}, "/about": {200, "about"}, "/nothing": own})
	use(l.published(6, site.Static{}, pages))
	check("rollback to before", before)
	if l.loads != loads {
		t.Fatal("a switch or a rollback loaded the rules again:", l.loads-loads)
	}

	// The same with a public folder inside the files. Nothing beside it answers.
	inside := l.published(7, site.Static{Index: "home.html", Missing: site.MissingPage, Clean: true}, map[string]string{
		"secret.html": "outside", "404.html": "outside", "dist/home.html": "inside", "dist/about.html": "about", "dist/404.html": "own missing page"})
	inside.Active.Folder, inside.Rooted = "dist", true
	inside.Active.IndexHash = fmt.Sprintf("%x", sha256.Sum256([]byte("inside")))
	use(inside)
	check("folder", map[string]answer{"/": {200, "inside"}, "/about": {200, "about"}, "/secret": own, "/secret.html": own, "/../secret.html": own, "/%2e%2e/secret": own})
	whole := l.published(8, site.Static{Index: "index.html", Clean: true}, pages)
	whole.Rooted = true
	use(whole)
	check("no folder again", map[string]answer{"/": {200, "start"}, "/about": {200, "about"}, "/nothing": missing})
	if l.loads != loads+1 {
		t.Fatal("reloads with a folder:", l.loads-loads)
	}
}

// A browser that asks whether its copy is current gets the new file after a
// switch, also compressed, although the name and the size stay the same.
func TestCaddyChangedFiles(t *testing.T) {
	l := newCaddyLab(t)
	choices := site.Static{Index: "index.html", Missing: site.MissingPage, Clean: true}
	version := func(revision int64, letter string) site.Site {
		text := strings.Repeat(letter, 3000)
		s := l.published(revision, choices, map[string]string{"index.html": text, "site.css": text, "404.html": text, "about.html": text})
		s.Route = &site.Route{Rules: &site.Routing{Format: 2, Compression: "gzip", Assets: &site.AssetCache{Lifetime: "week"}}}
		return s
	}
	one := version(1, "a")
	l.install(nil, []site.Site{one})
	l.until(func() error { return l.Verify(t.Context(), one) })
	loads, current := l.loads, one
	kept := map[string]string{}
	for i, letter := range []string{"a", "b", "a", "c"} {
		if i > 0 {
			next := version(int64(i+1), letter)
			l.install([]site.Site{current}, []site.Site{next})
			current = next
			require(t, l.Verify(t.Context(), next))
		}
		for _, path := range []string{"/", "/about", "/site.css"} {
			for _, encoding := range []string{"identity", "gzip"} {
				key := path + encoding
				if kept[key] != "" {
					if resp, _ := l.ask("GET", filesURL+path, nil, "Accept-Encoding", encoding, "If-None-Match", kept[key]); resp.StatusCode != 200 {
						t.Error("the browser keeps the old file:", i, path, encoding, resp.StatusCode, kept[key], resp.Header.Get("Etag"))
					}
				}
				resp, _ := l.ask("GET", filesURL+path, nil, "Accept-Encoding", encoding)
				if resp.StatusCode != 200 || (resp.Header.Get("Content-Encoding") == "gzip") != (encoding == "gzip") || resp.Header.Get("Etag") == "" {
					t.Fatal(path, encoding, resp.StatusCode, resp.Header)
				}
				kept[key] = resp.Header.Get("Etag")
				if again, _ := l.ask("GET", filesURL+path, nil, "Accept-Encoding", encoding, "If-None-Match", kept[key]); again.StatusCode != 304 {
					t.Error("sent an unchanged file again:", path, encoding, again.StatusCode)
				}
				t.Log(i, path, encoding, kept[key], resp.Header.Get("Cache-Control"))
			}
		}
		if resp, _ := l.ask("GET", filesURL+"/gone.css", nil); resp.StatusCode != 404 || strings.Contains(resp.Header.Get("Cache-Control"), "max-age") {
			t.Error("a missing file has a lifetime:", resp.StatusCode, resp.Header)
		}
	}
	if l.loads != loads {
		t.Fatal("reloads:", l.loads-loads)
	}
}

// The guard works without a container behind it: nobody reaches a
// file, or learns whether it exists, without access.
func TestCaddyPrivateFiles(t *testing.T) {
	l := newCaddyLab(t)
	l.policy = filepath.Join(t.TempDir(), "api.state")
	require(t, os.WriteFile(l.policy, []byte(apiID), 0600))
	base, err := Render(nil)
	require(t, err)
	require(t, os.WriteFile(l.path, Management{ID: apiID}.render(base).File, 0644))
	require(t, os.MkdirAll(filepath.Dir(management.HTTP), 0755))
	require(t, os.RemoveAll(management.HTTP))
	socket, err := net.Listen("unix", management.HTTP)
	require(t, err)
	api := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/check" || r.Header.Get("X-Keelstead-Site") != filesID || !strings.Contains(r.Header.Get("Cookie"), management.PreviewCookie+"=good") {
			w.Header().Set("X-Keelstead-Access", "private")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, "closed")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})}
	go api.Serve(socket)
	t.Cleanup(func() { api.Close() })
	ask := func(cookie, path string) (*http.Response, string) {
		t.Helper()
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", managementAddress)
			}}}
		req, err := http.NewRequest("GET", "https://"+privateName+":9443"+path, nil)
		require(t, err)
		req.Header.Set("Cookie", cookie)
		var resp *http.Response
		l.until(func() error { resp, err = client.Do(req); return err })
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require(t, err)
		return resp, string(body)
	}
	version := func(revision int64, text string) site.Site {
		s := l.published(revision, site.Static{Index: "index.html", Missing: site.MissingPage, Clean: true}, map[string]string{"index.html": text, "about.html": "about", "404.html": "own page"})
		s.Domain, s.Private = privateName, true
		return s
	}
	var from []site.Site
	loads := 0
	for i, text := range []string{"one", "two"} {
		s := version(int64(i+1), text)
		l.install(from, []site.Site{s})
		from = []site.Site{s}
		if i == 0 {
			loads = l.loads
		}
		l.until(func() error { return l.Verify(t.Context(), s) })
		for _, path := range []string{"/", "/about", "/about.html", "/nothing", "/404.html"} {
			for _, cookie := range []string{"", management.PreviewCookie + "=bad"} {
				if resp, body := ask(cookie, path); resp.StatusCode != 401 || body != "closed" || resp.Header.Get("X-Keelstead-Revision") != "" {
					t.Fatal("opens for everyone:", path, resp.StatusCode, body, resp.Header)
				}
			}
		}
		for path, want := range map[string]string{"/": "200 " + text, "/about": "200 about", "/nothing": "404 own page"} {
			if resp, body := ask(management.PreviewCookie+"=good", path); fmt.Sprint(resp.StatusCode, " ", body) != want || resp.Header.Get("Cache-Control") != "no-store" {
				t.Fatal(path, resp.StatusCode, body, resp.Header)
			}
		}
	}
	// Without a page of its own a missing address is still missing, not a fault.
	s := l.published(3, site.Static{Index: "index.html", Clean: true}, map[string]string{"index.html": "three", "about.html": "about"})
	s.Domain, s.Private = privateName, true
	l.install(from, []site.Site{s})
	l.until(func() error { return l.Verify(t.Context(), s) })
	for path, want := range map[string]int{"/": 200, "/about": 200, "/nothing": 404} {
		resp, _ := ask(management.PreviewCookie+"=good", path)
		if resp.StatusCode != want || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("X-Keelstead-Access") != "private" {
			t.Fatal(path, resp.StatusCode, resp.Header)
		}
		if resp, body := ask("", path); resp.StatusCode != 401 || body != "closed" {
			t.Fatal("opens for everyone:", path, resp.StatusCode)
		}
	}
	if l.loads != loads {
		t.Fatal("a switch loaded the rules again")
	}
}
