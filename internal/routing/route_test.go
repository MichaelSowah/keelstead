// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// everySite has each type of site in each state that has a route of its own.
func everySite() []site.Site {
	id := func(n string) string { return "0000000" + n + "-0000-4000-8000-000000000001" }
	container := func(n, name, kind, mode string) site.Site {
		s := route(name, 20000)
		s.ID, s.Type, s.Mode = id(n), kind, mode
		return s
	}
	php := container("1", "shop.example.com", "php", "public")
	node := container("2", "node.test", "node", "local")
	docker := container("3", "docker.example.com", "docker", "public")
	docker.Stopped = true
	staging := container("4", "staging.test", "php", "local")
	staging.EnvironmentName, staging.ApplicationID = "staging", php.ID
	static := func(n, name, mode string) site.Site {
		s := filesSite(2, "b", "")
		s.ID, s.Domain, s.Mode = id(n), name, mode
		return s
	}
	app, folder, off := static("5", "app.example.com", "public"), static("6", "folder.test", "local"), static("7", "off.example.com", "public")
	folder.SPA, folder.Active.Folder = false, "dist/en"
	off.Stopped = true
	proxy := func(n, name, url string) site.Site {
		s := site.Site{ID: id(n), Spec: site.Spec{Domain: name, Type: "proxy", Health: "/ready"}, Revision: 3, Mode: "public"}
		s.Active.Origin = site.Origin{URL: url, Address: "11.22.33.44:443"}
		s.Active.Digest = s.Active.Origin.Digest(s.Health)
		return s
	}
	plain, files := proxy("8", "plain.example.com", "https://one.example.org"), proxy("9", "files.example.com", "https://two.example.org")
	files.Active.Files, files.Active.Folder = strings.Repeat("c", 64), "assets"
	private := privateRoute(privateName, 20001)
	return []site.Site{php, node, docker, staging, app, folder, off, plain, files, private}
}

// A site without new settings keeps the file that v0.4.2 wrote, for every type
// of site. Then the upgrade needs no reload, and a deployment needs none.
func TestRouteBytes(t *testing.T) {
	cfg, err := Render(everySite())
	require(t, err)
	enabled := Management{ID: "5b236508-44c4-4abe-bb3a-7abed22cee92"}
	for name, got := range map[string][]byte{
		"routes": cfg.File, "legacy": cfg.legacy, "previous": cfg.previous.File, "management": enabled.render(cfg).File,
	} {
		want, err := os.ReadFile("testdata/v0.4.2-" + name + ".caddy")
		require(t, err)
		if !bytes.Equal(got, want) {
			t.Errorf("%s changed:\n%s", name, got)
		}
	}
}

const importedID = "00000000-0000-4000-8000-0000000000aa"

// settings gives a site everything that the route can hold.
func settings(s site.Site) site.Site {
	www, old, zone := "www."+s.Domain, "old."+s.Domain, "*."+s.Domain
	s.Route = &site.Route{Names: []site.Name{{Name: old}, {Name: www, Serves: true}}, Code: 301,
		Certificates: []site.Certificate{{ID: importedID, Fingerprint: strings.Repeat("a", 64), Names: []string{www}, Covers: []string{zone}}},
		Rules: &site.Routing{Format: 1, Redirects: []site.Redirect{{From: "/home", To: "/start", Code: 308}, {From: "/blog/*", To: "/articles", Code: 302}},
			Rewrites: []site.Rewrite{{From: "/help", To: "/support"}, {From: "/support", To: "/lost"}},
			Headers:  []site.Header{{On: "response", Name: "X-Frame-Options", Value: "DENY"}, {On: "request", Name: "X-Region", Value: "eu"}, {On: "response", Name: "Referrer-Policy", Value: "unsafe-url"}},
			RealIP:   true, ForwardedServer: true, Compression: "zstd", MaxBody: 1, Logs: &site.AccessLog{Format: "json", Days: 14}}}
	return s
}

// The complete rendering of a site with settings, for every type of site.
func TestRouteSettings(t *testing.T) {
	sites := everySite()
	for i := range sites {
		id := sites[i].ID
		sites[i] = settings(sites[i])
		sites[i].Route.Certificates[0].ID = id
	}
	sites[2].Route.Rules.HTTP = true
	cfg, err := Render(sites)
	require(t, err)
	want, err := os.ReadFile("testdata/settings.caddy")
	require(t, err)
	if !bytes.Equal(cfg.File, want) {
		t.Fatalf("changed:\n%s", cfg.File)
	}
	if cfg.legacy != nil || cfg.previous != nil {
		t.Fatal("recognizes a file that no version wrote")
	}
}

// Only the sites that an imported certificate touches change with it.
func TestImportedCertificateBesideOtherSites(t *testing.T) {
	plain, near, local := route("other.org", 1), route("shop.example.com", 2), route("app.example.test", 3)
	plain.Mode, near.Mode = "public", "public"
	owner := route("example.com", 4)
	owner.Mode, owner.ID = "public", importedID
	block := func(cfg Config, start string) string {
		_, rest, _ := strings.Cut(string(cfg.File), "\nhttps://"+start)
		text, _, _ := strings.Cut(rest, "\n}\n")
		return text
	}
	before, err := Render([]site.Site{plain, near, local, owner})
	require(t, err)
	owner.Route = &site.Route{Certificates: []site.Certificate{{ID: importedID, Fingerprint: strings.Repeat("a", 64), Names: []string{"example.com"}, Covers: []string{"example.com", "*.example.com", "*.example.test"}}}}
	after, err := Render([]site.Site{plain, near, local, owner})
	require(t, err)
	if block(before, "other.org") != block(after, "other.org") {
		t.Error("changed a site that the certificate does not fit")
	}
	if got := block(after, "shop.example.com"); strings.Replace(got, "    tls force_automate\n", "", 1) != block(before, "shop.example.com") || strings.Contains(string(before.File), "force_automate") {
		t.Error("the wildcard can take over another site:\n" + got)
	}
	if got := block(after, "app.example.test:8443"); !strings.Contains(got, "    tls force_automate {\n        issuer internal\n    }\n") || strings.Contains(got, "tls internal") {
		t.Error("the wildcard can take over a local site:\n" + got)
	}
	// force_automate does not help here.
	owner.Route.Certificates[0].Covers = []string{"example.com", "Shop.example.com"}
	if _, err = Render([]site.Site{plain, near, local, owner}); err == nil {
		t.Error("rendered a certificate that also has the name of another site")
	}
	near.Domain, near.Route = "elsewhere.org", &site.Route{Names: []site.Name{{Name: "shop.example.com"}}, Code: 301}
	near.ID = privateID
	if _, err = Render([]site.Site{plain, near, local, owner}); err == nil {
		t.Error("missed the further name of another site")
	}
	// The site itself cannot leave out a name either.
	owner.Route.Names, owner.Route.Code = []site.Name{{Name: "www.example.com"}}, 301
	owner.Route.Certificates[0].Covers = []string{"example.com", "www.example.com"}
	if _, err = Render([]site.Site{owner}); err == nil {
		t.Error("rendered a name that gets a certificate it does not use")
	}
	owner.Route.Certificates[0].Names = []string{"example.com", "www.example.com"}
	if _, err = Render([]site.Site{owner}); err != nil {
		t.Error(err)
	}
	owner.Route.Certificates[0].Covers = []string{"example.com", "www.example.com", "shop.example.com"}
	owner.Revision = 0
	if _, err = Render([]site.Site{plain, near, local, owner}); err != nil {
		t.Error("a site that is not online loads no certificate", err)
	}
}

func TestRouteRefusals(t *testing.T) {
	for name, fn := range map[string]func(*site.Site){
		"health path":    func(s *site.Site) { s.Health = "/BLOG/up" },
		"settings":       func(s *site.Site) { s.Route.Rules.Headers[0].Value = "{env.HOME}" },
		"public name":    func(s *site.Site) { s.Mode = "local" },
		"certificate ID": func(s *site.Site) { s.Route.Certificates[0].ID = "../../key" },
		"site ID":        func(s *site.Site) { s.ID = "../x" },
	} {
		s := settings(everySite()[0])
		if _, err := Render([]site.Site{s}); err != nil {
			t.Fatal(err)
		}
		fn(&s)
		if _, err := Render([]site.Site{s}); err == nil {
			t.Error("rendered: " + name)
		}
	}
}

// Settings that were saved as format 2 without a new one give the same bytes.
// One that nothing writes yet is refused in the file and in the view, because
// the site would look protected without being it.
func TestRouteFormats(t *testing.T) {
	want, err := Render([]site.Site{settings(everySite()[0])})
	require(t, err)
	s := settings(everySite()[0])
	s.Route.Rules.Format = 2
	got, err := Render([]site.Site{s})
	require(t, err)
	if !bytes.Equal(got.File, want.File) {
		t.Errorf("changed:\n%s", got.File)
	}
	for name, change := range map[string]func(*site.Routing){
		"errors":     func(r *site.Routing) { r.Errors = &site.ErrorLog{Days: 7} },
		"assetCache": func(r *site.Routing) { r.Assets = &site.AssetCache{Lifetime: "day"} },
		"cache":      func(r *site.Routing) { r.CachePolicy = "no-store" },
	} {
		s := settings(everySite()[0])
		s.Route.Rules.Format = 2
		change(s.Route.Rules)
		require(t, s.Route.Rules.Validate())
		wanted := "not_connected: this version cannot put these settings into use: " + name
		if _, err = Render([]site.Site{s}); err == nil || err.Error() != wanted {
			t.Error("the file:", name, err)
		}
		if _, err = View([]site.Site{s}, s.ID); err == nil || err.Error() != wanted {
			t.Error("the view:", name, err)
		}
	}
}

// The complete rules on visitors, for a container, a static site and a proxy.
func TestProtectedFile(t *testing.T) {
	all := everySite()
	sites := []site.Site{protected(settings(all[0])), protected(settings(all[4])), protected(settings(all[7])), all[2]}
	for i := range sites[:3] {
		sites[i].Route.Certificates = nil
	}
	sites[1].Route.Rules.HTTP, sites[1].Route.Rules.Login = true, nil
	cfg, err := Render(sites)
	require(t, err)
	want, err := os.ReadFile("testdata/protected.caddy")
	if err != nil || !bytes.Equal(cfg.File, want) {
		t.Fatalf("changed:\n%s", cfg.File)
	}
}

// While a site moves to another name, the old configuration keeps its marker
// until the reload.
func TestKeeping(t *testing.T) {
	l := newFolderLab(t)
	s := route("old.test", 20001)
	s.ID = importedID
	before := l.config(s)
	require(t, l.Install(t.Context(), l.config(), before, false))
	s.Domain, s.Revision, s.Route = "new.test", 2, &site.Route{Names: []site.Name{{Name: "old.test"}}, Code: 301}
	after := l.config(s)
	moving := after.Keeping(before, "old.test")
	require(t, l.Install(t.Context(), before, moving, false))
	marker := func(name string) int {
		files, err := os.ReadDir(filepath.Join(l.dir, "keelstead", name))
		require(t, err)
		return len(files)
	}
	if marker("old.test") != 1 || marker("new.test") != 1 || l.loads != 2 {
		t.Fatal("no moment with both markers", l.loads)
	}
	require(t, l.Install(t.Context(), moving, after, false))
	if marker("old.test") != 0 || marker("new.test") != 1 || l.loads != 2 {
		t.Fatal("the end of the move needs no reload", l.loads)
	}
	if len(after.Targets) != 1 {
		t.Fatal("changed the configuration it was made from")
	}
}
