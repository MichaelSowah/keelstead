// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package tree

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// A Laravel project as Git has it, without public/storage, gets every value of
// the preset and fits all rules for files.
func TestLaravelPreset(t *testing.T) {
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p := site.LaravelPreset()
	var folders []site.Folder
	var paths []string
	for _, f := range p.Folders {
		folders, paths = append(folders, f.Folder), append(paths, f.Path)
		must(t, site.ValidLeaveOut(f.LeaveOut))
	}
	must(t, site.ValidFolders(folders, p.Root))
	set := site.CommandSet{Migration: p.Migration, Commands: []site.Command{}, Files: p.Files}
	must(t, set.Valid())
	if list, err := (site.Tree{Commands: site.EncodeCommands(p.Files)}).FileCommands(); err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if v := p.Variables["VIEW_COMPILED_PATH"]; !strings.HasPrefix(v, "/app/bootstrap/cache/") {
		t.Fatal(v)
	}
	p.Folders[0].LeaveOut[0] = "changed"
	if site.LaravelPreset().Folders[0].LeaveOut[0] == "changed" {
		t.Fatal("shared values")
	}

	for name, own := range map[string]string{"as Git has it": "", "with its own folder": "public/storage"} {
		root := filepath.Join(t.TempDir(), "files")
		d, err := Begin(root)
		must(t, err)
		names := []string{"bootstrap", "bootstrap/cache", "public", "storage", "storage/app", "storage/app/public", "storage/framework"}
		if own != "" {
			names = append(names, own)
		}
		for _, n := range names {
			must(t, d.Folder(n))
		}
		must(t, d.File("public/index.php", false, 5, strings.NewReader("<?php")))
		names = append(names, "public/index.php")
		must(t, p.AddLinks(func(n string) bool { return slices.Contains(names, n) }, d.Link))
		digest, err := d.Publish(t.Context())
		must(t, err)
		l, err := Read(root, digest)
		must(t, err)
		got, err := l.Visitors(p.Root, paths)
		want := []string{"/storage"}
		if own != "" {
			want = nil
		}
		if err != nil || !slices.Equal(got, want) {
			t.Fatal(name, got, err)
		}
	}
	// A project without the root folder gets no link.
	must(t, p.AddLinks(func(string) bool { return false }, func(string, string) error { t.Fatal("added"); return nil }))
}
