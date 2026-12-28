// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestTwoCommitsOnOneImage(t *testing.T) {
	a := Candidate{Image: "example.com/php@sha256:1", Folder: "public", Tree: Tree{Files: "a", Folders: "[]", Revision: "1"}}
	for name, change := range map[string]func(*Candidate){
		"files":    func(c *Candidate) { c.Tree.Files = "b" },
		"folders":  func(c *Candidate) { c.Tree.Folders = EncodeFolders([]Folder{{Path: "storage"}}) },
		"commands": func(c *Candidate) { c.Tree.Commands = `["php artisan package:discover"]` },
		"image":    func(c *Candidate) { c.Image = "example.com/php@sha256:2" },
	} {
		b := a
		change(&b)
		if a.SameRelease(b) || b.SameRelease(a) {
			t.Error("the same release with other", name)
		}
		if same := name == "folders" || name == "commands"; a.SameCode(b) != same {
			t.Error("wrong answer about the code with other", name)
		}
	}
	// A new start on another server is still the same version.
	b := a
	b.Tree.Key, b.Tree.Contents, b.Tree.Revision = "k", "x", "2"
	if !a.SameRelease(b) || b.Release().Tree.Contents != "" || b.Release().Tree.Key != "" || b.Release().Tree.Files != "a" {
		t.Fatal(b.Release())
	}
	// What is stored for a finished image must not change by a byte.
	raw, err := json.Marshal(Candidate{Image: a.Image})
	if err != nil || strings.Contains(string(raw), "Tree") {
		t.Fatal(string(raw), err)
	}
}

func TestReservedVariables(t *testing.T) {
	image, files := Candidate{}, Candidate{Tree: Tree{Files: "a"}}
	for name, want := range map[string][2]bool{
		"PHP_INI_SCAN_DIR": {false, true}, "PHPRC": {false, true}, "APP_KEY": {false, false},
		"SERVER_ROOT": {true, true}, VisitorVariable: {true, true},
	} {
		if got := [2]bool{image.Reserves(name), files.Reserves(name)}; got != want {
			t.Error(name, got)
		}
	}
}

func TestFileCommands(t *testing.T) {
	for name, text := range map[string]string{
		"no list": `{}`, "empty": `[]`, "words alone": `["php artisan about"]`, "no limit": `[{"text":"php artisan about","limit":0}]`,
		"too long": `[{"text":"php artisan about","limit":31}]`, "an open quote": `[{"text":"php '","limit":1}]`, "another form": `[{"limit":1,"text":"php artisan about"}]`,
		"unknown part": `[{"text":"php artisan about","limit":1,"user":"root"}]`,
	} {
		if list, err := (Tree{Commands: text}).FileCommands(); err == nil {
			t.Error("accepted", name, list)
		}
	}
	if list, err := (Tree{}).FileCommands(); err != nil || len(list) != 0 || (Tree{}).CommandTime() != 0 || EncodeCommands(nil) != "" {
		t.Fatal(list, err)
	}
	v := Tree{Commands: EncodeCommands([]Command{{"php artisan package:discover", 5}, {"php artisan view:cache", 10}})}
	list, err := v.FileCommands()
	if err != nil || len(list) != 2 || list[1].Number != 2 || !reflect.DeepEqual(list[1].Words, []string{"php", "artisan", "view:cache"}) || v.CommandTime() != 15*time.Minute {
		t.Fatal(list, err)
	}
	if EncodeCommands(make([]Command, 11)) == "" || (Tree{Commands: EncodeCommands(make([]Command, 11))}).CommandTime() != 0 {
		t.Fatal("time for a list that cannot run")
	}
}

func TestWritableFolders(t *testing.T) {
	list := func(paths ...string) (out []Folder) {
		for _, p := range paths {
			out = append(out, Folder{Path: p})
		}
		return
	}
	for _, c := range []struct {
		list []Folder
		root string
		want error
	}{
		{list("storage", "bootstrap/cache"), "public", nil},
		{list("public/uploads", "storage"), "public", nil},
		{list("uploads"), ".", nil},
		{list("vendored", "storage", "storage2"), "public", nil},
		{list("a", "b", "c", "d", "e", "f", "g", "h"), "public", nil},
		{list("a", "b", "c", "d", "e", "f", "g", "h", "i"), "public", FoldersMany},
		{list("."), "public", FoldersInvalid}, {list(""), "public", FoldersInvalid},
		{list("/storage"), "public", FoldersInvalid}, {list("../x"), "public", FoldersInvalid}, {list(".git"), "public", FoldersInvalid},
		{list("vendor"), "public", FoldersVendor}, {list("Vendor/bin"), "public", FoldersVendor},
		{list("public"), "public", FoldersServed}, {list("web"), "web/public", FoldersServed}, {list("Public"), "public", FoldersServed},
		{list("storage", "storage"), "public", FoldersNested}, {list("storage", "storage/app"), "public", FoldersNested},
		{list("storage/app", "Storage"), "public", FoldersNested},
	} {
		if err := ValidFolders(c.list, c.root); err != c.want {
			t.Errorf("%v at %s: %v", c.list, c.root, err)
		}
	}
	if (Folder{Path: "a/b"}).Name() == (Folder{Path: "a.b"}).Name() || (Folder{Path: "a/b"}).Target() != "/app/a/b" {
		t.Fatal("two folders share a name")
	}
	saved := EncodeFolders([]Folder{{Path: "storage", Kept: true}, {Path: "bootstrap/cache"}})
	if saved != EncodeFolders([]Folder{{Path: "bootstrap/cache"}, {Path: "storage", Kept: true}}) || EncodeFolders(nil) != "[]" {
		t.Fatal("the order changes the text")
	}
	got, err := Candidate{Folder: "public", Tree: Tree{Files: "a", Folders: saved}}.WritableFolders()
	if err != nil || len(got) != 2 || !got[1].Kept {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"", "null", `[{"Path":"vendor","Kept":false}]`, strings.Replace(saved, ",", ", ", 1)} {
		if _, err := (Candidate{Folder: "public", Tree: Tree{Files: "a", Folders: bad}}).WritableFolders(); err == nil {
			t.Error("accepted", bad)
		}
	}
}

func TestSavedContents(t *testing.T) {
	files := Mount{Source: "/srv/files", Target: "/app"}
	good := Contents{Mounts: []Mount{{Source: "/srv/kept", Target: "/app/storage", Writable: true}, files}, Values: []string{"B=2", "A=1"}}
	got, err := Candidate{Tree: Tree{Files: "a", Contents: good.Encode()}}.SavedContents()
	if err != nil || !reflect.DeepEqual(got.Values, []string{"A=1", "B=2"}) || got.Mounts[0] != files {
		t.Fatal(got, err)
	}
	for name, c := range map[string]Contents{
		"no files":       {Mounts: good.Mounts[:1]},
		"writable files": {Mounts: []Mount{{Source: "/srv/files", Target: "/app", Writable: true}}},
		"twice":          {Mounts: []Mount{files, files}},
		"relative":       {Mounts: []Mount{files, {Source: "srv", Target: "/x"}}},
		"not clean":      {Mounts: []Mount{files, {Source: "/srv/../etc", Target: "/x"}}},
		"whole system":   {Mounts: []Mount{files, {Source: "/srv", Target: "/"}}},
	} {
		if _, err := (Candidate{Tree: Tree{Files: "a", Contents: c.Encode()}}).SavedContents(); err == nil {
			t.Error("accepted", name)
		}
	}
	if _, err := (Candidate{Tree: Tree{Files: "a"}}).SavedContents(); err == nil {
		t.Error("accepted a version without a list")
	}
}

func TestReservesAdditions(t *testing.T) {
	c := Candidate{Tree: Tree{Files: "x", Contents: Contents{Values: []string{VisitorVariable + "=/x", "TMPDIR=/keelstead/tmp"}}.Encode()}}
	for name, want := range map[string]bool{"TMPDIR": true, "TMP": false, "TMPDIR=": false, "PHPRC": true, "APP_ENV": false} {
		if c.Reserves(name) != want {
			t.Error(name)
		}
	}
	c.Tree.Contents = ""
	if c.Reserves("TMPDIR") {
		t.Fatal("reserved without an addition")
	}
}
