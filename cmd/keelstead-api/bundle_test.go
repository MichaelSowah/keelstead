//go:build dashboard

// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

func TestRejectAlteredBundle(t *testing.T) {
	root, _ := fs.Sub(bundle, "dist")
	if _, err := verifyBundle(root, strings.Repeat("0", 40)); err == nil {
		t.Fatal("stale revision")
	}
	d, err := verifyBundle(root, "")
	if err != nil {
		t.Fatal(err)
	}
	fonts := 0
	for name, f := range d.files {
		if strings.HasSuffix(name, ".woff2") {
			fonts++
			if f.media != "font/woff2" {
				t.Fatal(name, f.media)
			}
		}
	}
	if fonts != 1 {
		t.Fatal("expected the bundled Inter font")
	}
	for _, fault := range []string{"missing", "modified", "extra", "manifest"} {
		files := fstest.MapFS{}
		err := fs.WalkDir(root, ".", func(p string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.IsDir() {
				return nil
			}
			data, e := fs.ReadFile(root, p)
			files[p] = &fstest.MapFile{Data: data}
			return e
		})
		if err != nil {
			t.Fatal(err)
		}
		switch fault {
		case "missing":
			delete(files, "index.html")
		case "modified":
			files["index.html"].Data[0] ^= 1
		case "extra":
			files["assets/other-12345678.js"] = files["index.html"]
		case "manifest":
			delete(files, "manifest.json")
		}
		if _, err := verifyBundle(files, ""); err == nil {
			t.Fatal(fault)
		}
	}
}
