// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package static

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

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
		if _, err := Publish(ctx, root, id, src, false); err == nil {
			t.Fatal("accepted invalid release")
		}
	}
	reject()
	put("index.html", "A")
	put("assets/app.js", "v1")
	preview, err := Publish(ctx, root, id, src, true)
	must(err)
	if _, e := os.Stat(root); !os.IsNotExist(e) {
		t.Fatal("preview wrote a directory")
	}
	first, err := Publish(ctx, root, id, src, false)
	must(err)
	if first.Digest() != preview.Digest() || len(first.Files) != 2 {
		t.Fatal(first)
	}
	put("assets/app.js", "v2")
	next, err := Publish(ctx, root, id, src, false)
	must(err)
	if next.Digest() == first.Digest() {
		t.Fatal("asset excluded from digest")
	}
	_, err = Verify(ctx, root, id, first.Digest())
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
	if _, err = Verify(ctx, root, id, first.Digest()); err == nil {
		t.Fatal("lost file unnoticed")
	}
}
