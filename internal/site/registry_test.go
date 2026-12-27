// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"strings"
	"testing"
)

func TestParseRegistry(t *testing.T) {
	for _, tc := range []struct{ registry, path, wantRegistry, wantPath, field string }{
		{"ghcr.io", "", "ghcr.io", "", ""},
		{"GHCR.io", "Acme/Shop", "ghcr.io", "acme/shop", ""},
		{"registry.example:5000", "team", "registry.example:5000", "team", ""},
		{"localhost:5000", "", "localhost:5000", "", ""},
		{"docker.io", "acme", "docker.io", "acme", ""},
		{"index.docker.io", "", "docker.io", "", ""},
		{"registry-1.docker.io", "", "docker.io", "", ""},
		{"hub.docker.com", "", "docker.io", "", ""},
		{"", "", "", "", "registry"},
		{"ghcr", "", "", "", "registry"},
		{"https://ghcr.io", "", "", "", "registry"},
		{"ghcr.io/acme", "", "", "", "registry"},
		{"user@ghcr.io", "", "", "", "registry"},
		{"ghcr.io ", "", "", "", "registry"},
		{"ghcr.io:x", "", "", "", "registry"},
		{"ghcr.io:0", "", "", "", "registry"},
		{"ghcr.io?x=1", "", "", "", "registry"},
		{"ghcr.io\n", "", "", "", "registry"},
		{"ghcr.io", "/acme", "", "", "owner"},
		{"ghcr.io", "acme/", "", "", "owner"},
		{"ghcr.io", "acme//shop", "", "", "owner"},
		{"ghcr.io", "acme/../other", "", "", "owner"},
		{"ghcr.io", "acme:1", "", "", "owner"},
		{"ghcr.io", "acme shop", "", "", "owner"},
		{"ghcr.io", strings.Repeat("a", 256), "", "", "owner"},
	} {
		registry, path, field := ParseRegistry(tc.registry, tc.path)
		if registry != tc.wantRegistry || path != tc.wantPath || field != tc.field {
			t.Errorf("%q %q: %q %q %q", tc.registry, tc.path, registry, path, field)
		}
	}
}

func TestRegistryCovers(t *testing.T) {
	for _, tc := range []struct {
		registry, path, repository string
		want                       bool
	}{
		{"ghcr.io", "", "ghcr.io/acme/shop", true},
		{"ghcr.io", "acme", "ghcr.io/acme/shop", true},
		{"ghcr.io", "acme/shop", "ghcr.io/acme/shop", true},
		{"ghcr.io", "acme/shop", "ghcr.io/acme/shop/web", true},
		{"ghcr.io", "acme", "ghcr.io/acme-other/shop", false},
		{"ghcr.io", "acme/shop", "ghcr.io/acme/shopping", false},
		{"ghcr.io", "", "ghcr.io.example/acme/shop", false},
		{"ghcr.io", "", "ghcr.io:443/acme/shop", false},
		{"ghcr.io", "", "notghcr.io/acme/shop", false},
		{"ghcr.io", "", "example.com/ghcr.io/acme/shop", false},
		{"docker.io", "", "docker.io/library/nginx", true},
		{"docker.io", "acme", "index.docker.io/acme/shop", true},
		{"docker.io", "acme", "registry-1.docker.io/acme/shop", true},
		{"docker.io", "", "hub.docker.com/acme/shop", false},
		{"docker.io", "", "docker.io.example/acme/shop", false},
		{"ghcr.io", "", "", false},
	} {
		if got := RegistryCovers(tc.registry, tc.path, tc.repository); got != tc.want {
			t.Errorf("%s/%s and %s: %v", tc.registry, tc.path, tc.repository, got)
		}
	}
}
