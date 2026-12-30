// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package static

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

func sentTree(t *testing.T, files map[string]string, links ...string) (string, tree.List) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(root, "trees")
	d, err := tree.Begin(root)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Discard()
	for name, text := range files {
		if err = d.File(name, false, int64(len(text)), strings.NewReader(text)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range links {
		if err = d.Link(name, "index.html"); err != nil {
			t.Fatal(err)
		}
	}
	name, err := d.Publish(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	list, err := tree.Read(root, name)
	if err != nil {
		t.Fatal(err)
	}
	app, err := tree.Dir(root, name)
	if err != nil {
		t.Fatal(err)
	}
	return app, list
}

// The review shows a version before anything is copied, so both must agree.
func TestSentAgreesWithPublish(t *testing.T) {
	app, list := sentTree(t, map[string]string{
		"index.html": "top", "a/b.txt": "x", "a.txt": "y", "a-b/c": "z", "a/.git-keep/x": "h", ".well-known/x": "w", ".htaccess": "h", "web.config": "c",
		"dist/index.html": "built", "dist/a/z.js": "1", "dist/a.js": "2", "dist/node_modules/p/i.js": "3", "dist/key.pem": "4", "dist/Ä.css": "5",
	})
	for _, folder := range []string{"", ".", "dist"} {
		got, err := Sent(list, folder)
		if err != nil {
			t.Fatal(err)
		}
		want, err := Publish(t.Context(), "", "", filepath.Join(app, folder), site.UploadRule, func(Manifest) error { return nil }, true)
		if err != nil {
			t.Fatal(err)
		}
		if got.Digest() != want.Digest() || !slices.Equal(got.LeftOut(), want.LeftOut()) || len(got.LeftOut()) < 2 {
			t.Errorf("%q: %v %v, want %v %v", folder, got.Files, got.LeftOut(), want.Files, want.LeftOut())
		}
	}
	if none, err := Sent(list, "missing"); err != nil || len(none.Files) != 0 {
		t.Fatal(none, err)
	}
}

func TestSentRefusals(t *testing.T) {
	_, list := sentTree(t, map[string]string{"index.html": "x", "api/run.php": "x", "dist/index.html": "x", ".old/a.php": "x"})
	if _, err := Sent(list, "."); !errors.Is(err, site.StaticProgram) || !strings.Contains(err.Error(), "api/run.php") {
		t.Fatal(err)
	}
	if _, err := Sent(list, "dist"); err != nil {
		t.Fatal(err)
	}
	_, list = sentTree(t, map[string]string{"index.html": "x"}, "copy.html")
	if _, err := Sent(list, ""); !errors.Is(err, site.StaticLink) {
		t.Fatal(err)
	}
}
