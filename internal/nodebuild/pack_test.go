// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package nodebuild

import (
	"slices"
	"testing"
)

// The list says where the parts of this version come from after the next build.
func TestPack(t *testing.T) {
	const standalone = "process.env.__NEXT_PRIVATE_STANDALONE_CONFIG = x"
	for name, c := range map[string]struct {
		files map[string]string
		want  []string
	}{
		"empty": {nil, nil},
		"next standalone": {map[string]string{"server.js": standalone, ".next/BUILD_ID": "x", ".next/static/a.css": "", "public/a.png": "", "node_modules/next/package.json": "{}", "package.json": "{}"},
			[]string{".next/standalone/", ".next/static", "public"}},
		"next standalone with a worker": {map[string]string{"server.js": standalone, ".next/BUILD_ID": "x", ".next/static/a.css": "", "worker.js": "", "drizzle/1.sql": ""},
			[]string{".next/standalone/", ".next/static", "drizzle", "worker.js"}},
		"next in a repository of many": {map[string]string{"apps/web/server.js": standalone, "apps/web/.next/BUILD_ID": "x", "apps/web/.next/static/a.css": "", "apps/web/public/a.png": "", "node_modules/next/package.json": "{}", "package.json": "{}"},
			[]string{"apps/web/.next/standalone/", "apps/web/.next/static", "apps/web/public"}},
		"next with its own server": {map[string]string{"server.js": "require('next')", ".next/BUILD_ID": "x", ".next/static/a.css": "", "node_modules/next/package.json": "{}", "package.json": "{}"},
			[]string{".next", "node_modules", "package.json", "server.js"}},
		"nitro":               {map[string]string{"server/index.mjs": "", "nitro.json": "{}", "public/a.css": ""}, []string{".output/"}},
		"nitro in its folder": {map[string]string{".output/server/index.mjs": "", ".output/nitro.json": "{}"}, []string{".output"}},
		"an API":              {map[string]string{"dist/main.js": "", "node_modules/a/index.js": "", "package.json": "{}", "my file.txt": ""}, []string{"dist", "my file.txt", "node_modules", "package.json"}},
		// Keelstead makes the folders in which the site writes.
		"a folder of the site": {map[string]string{"server.js": "", "data/uploads": "folder", "data": "folder"}, []string{"server.js"}},
	} {
		if got := project(c.files).Pack(); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
