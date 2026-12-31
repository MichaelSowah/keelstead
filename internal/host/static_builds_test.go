// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/static"
)

// What real tools build, sent as a ZIP of the folder and as one with the folder
// in it. The builds are not part of the repository: KEELSTEAD_STATIC_BUILDS names
// their folder.
func TestStaticRealBuilds(t *testing.T) {
	root := os.Getenv("KEELSTEAD_STATIC_BUILDS")
	if root == "" {
		t.Skip("needs the output of real tools")
	}
	x := newStaticCheckLab(t)
	for name, want := range map[string]struct {
		spa     bool
		missing string
		notices []string
	}{
		"vite": {true, "", []string{"source_maps"}},
		"next": {false, "404.html", nil},
		"nuxt": {false, "404.html", nil},
	} {
		files := map[string]string{}
		dir := filepath.Join(root, name)
		must(t, filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(dir, path)
			data, err := os.ReadFile(path)
			files[rel] = string(data)
			return err
		}))
		c := x.zipped(t, "", files)
		if c.State != "ready" || c.Public[0].Path != "." || c.Public[0].SPA != want.spa || len(c.Notices) != len(want.notices) {
			t.Fatalf("%s: %+v %+v %+v", name, c, c.Refusal, c.Public)
		}
		for _, kind := range want.notices {
			if len(noticeOf(c, kind)) == 0 {
				t.Fatalf("%s: %+v", name, c.Notices)
			}
		}
		s := x.setUp(t, name+".test", files)
		page, err := x.ManagementSettings(t.Context(), s.ID)
		must(t, err)
		if m := page.Runtime.Static; m.StaticAnswers != (management.StaticAnswers{Index: "index.html", SPA: want.spa, NotFound: want.missing}) {
			t.Fatalf("%s: %+v", name, m)
		}
		dir, err = static.Directory(x.host.publicRoot(), s.ID, s.Active.Digest)
		must(t, err)
		for file, text := range files {
			if got, err := os.ReadFile(filepath.Join(dir, "public", file)); err != nil || string(got) != text {
				t.Fatal(name, file, err)
			}
		}
	}
}
