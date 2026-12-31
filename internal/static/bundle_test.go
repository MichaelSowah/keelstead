// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package static

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

func serves(folder string) func(Manifest) error {
	return func(m Manifest) error { return m.CheckFolder(folder) }
}

func TestSnapshot(t *testing.T) {
	ctx := t.Context()
	temp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, src, id := temp+"/published", temp+"/dist", uuid.NewString()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(src+"/assets", 0700))
	put := func(path, content string) { must(os.WriteFile(src+"/"+path, []byte(content), 0600)) }
	reject := func() {
		t.Helper()
		if _, err := Publish(ctx, root, id, src, site.TerminalRule, serves(""), false); err == nil {
			t.Fatal("accepted invalid release")
		}
	}
	reject()
	put("index.html", "A")
	put("assets/app.js", "v1")
	preview, err := Publish(ctx, root, id, src, site.TerminalRule, serves(""), true)
	must(err)
	if _, e := os.Stat(root); !os.IsNotExist(e) {
		t.Fatal("preview wrote a directory")
	}
	first, err := Publish(ctx, root, id, src, site.TerminalRule, serves(""), false)
	must(err)
	if first.Digest() != preview.Digest() || len(first.Files) != 2 {
		t.Fatal(first)
	}
	put("assets/app.js", "v2")
	next, err := Publish(ctx, root, id, src, site.TerminalRule, serves(""), false)
	must(err)
	if next.Digest() == first.Digest() {
		t.Fatal("asset excluded from digest")
	}
	_, err = Verify(ctx, root, id, first.Digest(), "")
	must(err)
	for _, name := range []string{".env", "assets/.git", "tls.key", "dump.sql", "a.php"} {
		put(name, "private")
		reject()
		must(os.Remove(src + "/" + name))
	}
	must(os.Symlink(src+"/index.html", src+"/linked"))
	reject()
	must(os.Remove(src + "/linked"))
	must(os.Link(src+"/index.html", src+"/hard"))
	reject()
	must(os.Remove(src + "/hard"))
	path, err := Directory(root, id, first.Digest())
	must(err)
	must(os.Remove(path + "/public/assets/app.js"))
	if _, err = Verify(ctx, root, id, first.Digest(), ""); err == nil {
		t.Fatal("lost file unnoticed")
	}
}

func TestSelectedFolder(t *testing.T) {
	ctx := t.Context()
	temp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, src, id := temp+"/published", temp+"/bundle", uuid.NewString()
	for name, body := range map[string]string{"dist/index.html": "dist", "dist/en/index.html": "english", "distant/a.txt": "a", "empty/index.html": ""} {
		if err = os.MkdirAll(filepath.Dir(src+"/"+name), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(src+"/"+name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// A bundle without a folder still needs its index at the top.
	for folder, want := range map[string]error{"": nil, ".": nil, "dis": site.FolderMissing, "Dist": site.FolderMissing, "distant": site.FolderIndex, "empty": site.FolderIndex, "dist/index.html": site.FolderMissing} {
		_, err := Publish(ctx, root, id, src, site.TerminalRule, serves(folder), false)
		if err == nil || want != nil && !errors.Is(err, want) || want == nil && !strings.Contains(err.Error(), "index.html") {
			t.Fatalf("%q: %v", folder, err)
		}
	}
	if _, err = os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("refusal published files")
	}
	first, err := Publish(ctx, root, id, src, site.TerminalRule, serves("dist"), false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Publish(ctx, root, id, src, site.TerminalRule, serves("dist/en"), false)
	if err != nil {
		t.Fatal(err)
	}
	if first.Digest() != second.Digest() || first.FileAt("dist", "index.html") == first.FileAt("dist/en", "index.html") || first.Index() != "" || first.FileAt("distant", "index.html") != "" {
		t.Fatal("the folder changed the bundle or its index")
	}
	if _, err = Verify(ctx, root, id, first.Digest(), ""); err != nil {
		t.Fatal(err)
	}
}

func TestServedFiles(t *testing.T) {
	m := Manifest{Files: []Entry{{"a.txt", 1, ""}, {"web/app.js", 2, ""}, {"web/api/ready", 4, ""}, {"website/b.js", 8, ""}}}
	for folder, want := range map[string]Served{"": {4, 15}, ".": {4, 15}, "web": {2, 6}, "web/api": {1, 4}, "we": {}, "a.txt": {}} {
		if got := m.Serves(folder); got != want {
			t.Fatal(folder, got)
		}
	}
	for _, v := range []struct {
		folder, health string
		want           error
	}{{"", "/ready", nil}, {"", "/", nil}, {"", "/web/api/ready", site.FolderHealth}, {"", "/web/api/ready/", nil},
		{"web", "/api/ready", site.FolderHealth}, {"web/api", "/ready", site.FolderHealth}, {"web/api", "/api/ready", nil}, {"nope", "/", site.FolderMissing}} {
		if err := m.CheckFiles(v.folder, v.health); err != v.want {
			t.Fatal(v, err)
		}
	}
	if (Manifest{}).CheckFiles("", "/") == nil {
		t.Fatal("accepted no files")
	}
}
