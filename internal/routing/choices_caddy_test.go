// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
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

// guarded starts the dashboard's listener with an agent that knows one good
// cookie. ask sends a request to a listener of Caddy with any name.
func (l *caddyLab) guarded() (ask func(address, host, cookie, path string) (*http.Response, string, error)) {
	t := l.T
	t.Helper()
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
	return func(address, host, cookie, path string) (*http.Response, string, error) {
		t.Helper()
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", address)
			}}}
		req, err := http.NewRequest("GET", host+path, nil)
		require(t, err)
		req.Header.Set("Cookie", cookie)
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return resp, string(body), err
	}
}

// The guard works without a container behind it: nobody reaches a
// file, or learns whether it exists, without access.
func TestCaddyPrivateFiles(t *testing.T) {
	l := newCaddyLab(t)
	send := l.guarded()
	ask := func(cookie, path string) (resp *http.Response, body string) {
		t.Helper()
		l.until(func() (err error) {
			resp, body, err = send(managementAddress, "https://"+privateName+":9443", cookie, path)
			return err
		})
		return resp, body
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
	// Nobody reaches the files under another name or on another port, not even
	// with the cookie, and not under the name with another spelling.
	good := management.PreviewCookie + "=good"
	for _, v := range [][2]string{
		{"127.0.0.1:443", "https://" + privateName}, {"127.0.0.1:443", "https://" + privateName + ":9443"}, {"127.0.0.1:80", "http://" + privateName}, {"127.0.0.1:80", "http://127.0.0.1"},
		{"127.0.0.1:8080", "http://" + privateName}, {"127.0.0.1:8443", "https://" + privateName}, {"127.0.0.1:443", "https://files.test"},
		{managementAddress, "https://127.0.0.1:9443"}, {managementAddress, "https://localhost:9443"}, {managementAddress, "https://files.test:9443"},
		{managementAddress, "https://x." + privateName + ":9443"}, {managementAddress, "http://" + privateName + ":9443"},
	} {
		for _, cookie := range []string{"", good} {
			for _, path := range []string{"/", "/about", "/about.html", "/index.html"} {
				resp, body, err := send(v[0], v[1], cookie, path)
				if err == nil && (body == "three" || body == "about" || resp.Header.Get("X-Keelstead-Revision") != "") {
					t.Error("reached the files:", v, path, resp.StatusCode, body)
				}
			}
		}
	}
	for _, host := range []string{strings.ToUpper(privateName), privateName + "."} {
		if resp, body, err := send(managementAddress, "https://"+host+":9443", "", "/"); err == nil && (body == "three" || resp.Header.Get("X-Keelstead-Revision") != "") {
			t.Error("reached the files:", host, resp.StatusCode, body)
		}
	}
	// A stopped site answers nobody, and the guard still asks strangers.
	stopped := s
	stopped.Stopped = true
	l.install([]site.Site{s}, []site.Site{stopped})
	require(t, l.Verify(t.Context(), stopped))
	for _, path := range []string{"/", "/about", "/nothing"} {
		if resp, body := ask(good, path); resp.StatusCode != 503 || body != "" {
			t.Fatal("stopped:", path, resp.StatusCode, body)
		}
		if resp, body := ask("", path); resp.StatusCode != 401 || body != "closed" {
			t.Fatal("stopped, a stranger:", path, resp.StatusCode, body)
		}
	}
	l.install([]site.Site{stopped}, []site.Site{s})
	if resp, body := ask(good, "/"); resp.StatusCode != 200 || body != "three" {
		t.Fatal("started again:", resp.StatusCode, body)
	}
	if l.loads != loads {
		t.Fatal("a switch loaded the rules again")
	}
}

// Stop answers 503 at every address, and Start brings the same version back.
func TestCaddyStoppedFiles(t *testing.T) {
	l := newCaddyLab(t)
	s := l.published(1, site.Static{Index: "index.html", Missing: site.MissingPage, Clean: true}, map[string]string{"index.html": "start", "about.html": "about", "404.html": "own"})
	l.install(nil, []site.Site{s})
	l.until(func() error { return l.Verify(t.Context(), s) })
	loads := l.loads
	stopped := s
	stopped.Stopped = true
	for range 2 {
		l.install([]site.Site{s}, []site.Site{stopped})
		require(t, l.Verify(t.Context(), stopped))
		for _, path := range []string{"/", "/about", "/about.html", "/nothing"} {
			if resp, body := l.ask("GET", filesURL+path, nil); resp.StatusCode != 503 || body != "" {
				t.Fatal("stopped:", path, resp.StatusCode, body)
			}
		}
		l.install([]site.Site{stopped}, []site.Site{s})
		require(t, l.Verify(t.Context(), s))
		for path, want := range map[string]string{"/": "200 start", "/about": "200 about", "/nothing": "404 own"} {
			if resp, body := l.ask("GET", filesURL+path, nil); fmt.Sprint(resp.StatusCode, " ", body) != want {
				t.Fatal("started:", path, resp.StatusCode, body)
			}
		}
	}
	if l.loads != loads {
		t.Fatal("reloads:", l.loads-loads)
	}
}

// Addresses that somebody types wrongly or on purpose, for each choice.
func TestCaddyMissingAddresses(t *testing.T) {
	l := newCaddyLab(t)
	files := map[string]string{"index.html": "start", "about.html": "about", "404.html": "own", "assets/app.js": "script", "docs/index.html": "docs"}
	outside := []string{"/../manifest.json", "/%2e%2e/manifest.json", "/..%2f..%2fmanifest.json", "/assets/../../manifest.json", "/..%5cmanifest.json", "/%252e%252e/manifest.json", "/../../../../../etc/passwd"}
	// The path stays as it is written, unlike with a browser.
	raw := func(path string) (int, string) {
		t.Helper()
		conn, err := tls.Dial("tcp", "127.0.0.1:8443", &tls.Config{InsecureSkipVerify: true, ServerName: "files.test"})
		require(t, err)
		defer conn.Close()
		fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: files.test:8443\r\nConnection: close\r\n\r\n", path)
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		require(t, err)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require(t, err)
		return resp.StatusCode, string(body)
	}
	var from []site.Site
	for i, v := range []struct {
		name          string
		choices       site.Static
		page, missing string // For what looks like a page, and like a file.
	}{
		{"own page", site.Static{Index: "index.html", Missing: site.MissingPage, Clean: true}, "404 own", "404 own"},
		{"no page", site.Static{Index: "index.html", Clean: true}, "404 ", "404 "},
		{"single page", site.Static{Index: "index.html", SPA: true, Clean: true}, "200 start", "404 "},
	} {
		s := l.published(int64(i+1), v.choices, files)
		l.install(from, []site.Site{s})
		from = []site.Site{s}
		l.until(func() error { return l.Verify(t.Context(), s) })
		get := func(path string) string {
			status, body := raw(path)
			return fmt.Sprint(status, " ", body)
		}
		for path, want := range map[string]string{
			"/About": v.page, "/ABOUT": v.page, "/about/": v.page, "/nothing": v.page, "/nothing/": v.page, "/Docs/": v.page, "/orders/12/": v.page,
			"/About.html": v.missing, "/ASSETS/APP.JS": v.missing, "/assets/App.js": v.missing, "/index.HTML": v.missing, "/assets/gone": v.missing,
			"/about": "200 about", "/docs/": "200 docs", "/assets/app.js": "200 script", "/docs/../about": "200 about",
		} {
			if got := get(path); got != want {
				t.Errorf("%s %s: %q, want %q", v.name, path, got, want)
			}
		}
		// Caddy itself leads to a file whose address got one character too many.
		if got := get("/assets/app.js/"); !strings.HasPrefix(got, "308") || !strings.Contains(got, `href="/assets/app.js"`) {
			t.Errorf("%s: %q", v.name, got)
		}
		for _, path := range outside {
			if got := get(path); got != v.page && got != v.missing && !strings.HasPrefix(got, "400") {
				t.Errorf("%s %s: %q", v.name, path, got)
			}
		}
	}
}

var linked = regexp.MustCompile(`(?:src|href)="(/[^"#?]*)`)

// What real tools build, from the folder in KEELSTEAD_STATIC_BUILDS: every file
// answers at its own address, every page without its ending, and everything that
// a page asks for is there.
func TestCaddyRealBuilds(t *testing.T) {
	root := os.Getenv("KEELSTEAD_STATIC_BUILDS")
	if root == "" {
		t.Skip("needs the output of real tools")
	}
	l := newCaddyLab(t)
	var from []site.Site
	for i, v := range []struct {
		name    string
		choices site.Static
		pages   []string
		deep    string // What an address without a file answers.
	}{
		{"vite", site.Static{Index: "index.html", SPA: true, Clean: true}, []string{"/", "/orders/12"}, "200 index.html"},
		{"next", site.Static{Index: "index.html", Missing: site.MissingPage, Clean: true}, []string{"/", "/about", "/blog/first", "/blog/second"}, "404 404.html"},
		{"nuxt", site.Static{Index: "index.html", Missing: site.MissingPage, Clean: true}, []string{"/", "/about/"}, "404 404.html"},
	} {
		files := map[string]string{}
		dir := filepath.Join(root, v.name)
		require(t, filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(dir, path)
			data, err := os.ReadFile(path)
			files[rel] = string(data)
			return err
		}))
		s := l.published(int64(i+1), v.choices, files)
		l.install(from, []site.Site{s})
		from = []site.Site{s}
		l.until(func() error { return l.Verify(t.Context(), s) })
		for name, text := range files {
			if resp, body := l.ask("GET", filesURL+"/"+(&url.URL{Path: name}).EscapedPath(), nil); resp.StatusCode != 200 || body != text {
				t.Error(v.name, name, resp.StatusCode)
			}
			if page, ok := strings.CutSuffix(name, ".html"); ok && page != "index" && page != "404" && !strings.HasSuffix(page, "/index") {
				if resp, body := l.ask("GET", filesURL+"/"+page, nil); resp.StatusCode != 200 || body != text {
					t.Error(v.name, page, resp.StatusCode)
				}
			}
		}
		links := 0
		for _, page := range v.pages {
			resp, body := l.ask("GET", filesURL+page, nil)
			if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
				t.Error(v.name, page, resp.StatusCode, resp.Header)
			}
			for _, link := range linked.FindAllStringSubmatch(body, -1) {
				links++
				resp, _ := l.ask("GET", filesURL+link[1], nil)
				if next := resp.Header.Get("Location"); resp.StatusCode/100 == 3 && next != "" {
					base, err := url.Parse(filesURL + link[1])
					require(t, err)
					to, err := base.Parse(next)
					require(t, err)
					resp, _ = l.ask("GET", to.String(), nil)
				}
				if resp.StatusCode != 200 {
					t.Error(v.name, page, "asks for", link[1], resp.StatusCode)
				}
			}
		}
		if links == 0 {
			t.Error(v.name, "has no links")
		}
		var status int
		var file string
		fmt.Sscan(v.deep, &status, &file)
		if resp, body := l.ask("GET", filesURL+"/nothing/here", nil); resp.StatusCode != status || body != files[file] {
			t.Error(v.name, resp.StatusCode)
		}
		if resp, _ := l.ask("GET", filesURL+"/assets/gone.js", nil); resp.StatusCode != 404 {
			t.Error(v.name, "a missing script:", resp.StatusCode)
		}
		t.Log(v.name, len(files), "files,", links, "links")
	}
}

// Without a rule a browser guesses from the age of a page how long it may keep
// it, so after a new version it would show the old one for days. It has to ask,
// unless the operator says something else.
func TestCaddyAsksAgain(t *testing.T) {
	l := newCaddyLab(t)
	files := map[string]string{"index.html": "start", "about.html": "about", "site.css": "css", "kept/site.css": "css", "data.json": "{}"}
	now := []site.Site(nil)
	revision := int64(0)
	check := func(name string, route *site.Route, choices site.Static, want map[string]string) {
		t.Helper()
		revision++
		s := l.published(revision, choices, files)
		s.Chosen, s.Route = choices != (site.Static{}), route
		l.install(now, []site.Site{s})
		now = []site.Site{s}
		l.until(func() error { return l.Verify(t.Context(), s) })
		for path, value := range want {
			resp, _ := l.ask("GET", filesURL+path, nil)
			if got := strings.Join(resp.Header.Values("Cache-Control"), "|"); got != value {
				t.Errorf("%s %s: %d %q, want %q", name, path, resp.StatusCode, got, value)
			}
			if tag := resp.Header.Get("Etag"); resp.StatusCode == 200 {
				again, _ := l.ask("GET", filesURL+path, nil, "If-None-Match", tag)
				if again.StatusCode != 304 || again.Header.Get("Cache-Control") == "no-cache" && value != "no-cache" {
					t.Errorf("%s %s again: %d %v", name, path, again.StatusCode, again.Header)
				}
			}
		}
	}
	chosen := site.Static{Index: "index.html", Clean: true}
	all := func(value string) map[string]string {
		return map[string]string{"/": value, "/about": value, "/site.css": value, "/data.json": value, "/nothing": ""}
	}
	check("from before", nil, site.Static{}, map[string]string{"/": "", "/site.css": ""})
	check("no settings", nil, chosen, all("no-cache"))
	rules := func(r site.Routing) *site.Route { r.Format = 2; return &site.Route{Rules: &r} }
	check("settings", rules(site.Routing{Compression: "gzip", Redirects: []site.Redirect{{From: "/old", To: "/about", Code: 301}}}), chosen,
		map[string]string{"/": "no-cache", "/site.css": "no-cache", "/old": ""})
	kept := &site.AssetCache{Lifetime: "week", Except: []string{"/kept/"}}
	check("lifetime", rules(site.Routing{Assets: kept}), chosen,
		map[string]string{"/": "no-cache", "/site.css": "max-age=604800", "/kept/site.css": "no-cache", "/data.json": "no-cache"})
	check("policy", rules(site.Routing{Assets: kept, CachePolicy: "no-store"}), chosen, map[string]string{"/": "no-store", "/site.css": "max-age=604800"})
}
