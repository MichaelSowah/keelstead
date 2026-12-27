// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"os"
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
