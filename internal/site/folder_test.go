// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidFolder(t *testing.T) {
	long := strings.Repeat("a", 64)
	for _, v := range []string{".", "public", "dist/en-v1.2", "_site", "1", "a/b/c/d/e/f/g/h", long, "Web"} {
		if err := ValidFolder(v); err != nil {
			t.Errorf("%q refused: %v", v, err)
		}
	}
	for _, v := range []string{"", "/public", "public/", "/", "..", "./public", "public/.", "a/../b", "a//b", ".git", "a/.git", "-a", "a b", " a",
		"a%2fb", `a\b`, "a\n", "a\x00", "é", "a/b/c/d/e/f/g/h/i", long + "a", strings.Repeat(long+"/", 3) + "aaaaaaa"} {
		if err := ValidFolder(v); err == nil {
			t.Errorf("%q accepted", v)
		}
	}
	// Laravel users naturally type /public. Name the correction.
	if err := ValidFolder("/public"); err == nil || !strings.Contains(err.Error(), "leading slash") {
		t.Error(err)
	}
}

func TestSameRelease(t *testing.T) {
	image := Candidate{Image: "example.com/a@sha256:1", ID: "one", Folder: "web"}
	bundle := Candidate{Digest: "d", Folder: "dist", Files: ""}
	for _, c := range []struct {
		a, b Candidate
		same bool
	}{
		{image, Candidate{Image: image.Image, ID: "two", Folder: "web", Config: 4}, true},
		{image, Candidate{Image: image.Image, Folder: "public"}, false},
		{image, Candidate{Image: image.Image}, false},
		{image, Candidate{Image: "example.com/a@sha256:2", Folder: "web"}, false},
		{bundle, Candidate{Digest: "d", Folder: "dist"}, true},
		{bundle, Candidate{Digest: "e", Folder: "dist"}, false},
		{bundle, Candidate{Digest: "d", Folder: "dist", Files: "f"}, false},
	} {
		if c.a.SameRelease(c.b) != c.same || c.b.SameRelease(c.a) != c.same {
			t.Errorf("%+v %+v", c.a, c.b)
		}
	}
	// Plan hashes include candidates. Without a folder nothing may change.
	raw, err := json.Marshal(Candidate{})
	if err != nil || strings.Contains(string(raw), "Folder") || strings.Contains(string(raw), "Files") {
		t.Error(string(raw), err)
	}
}

func TestCommandFolder(t *testing.T) {
	c := Candidate{Folder: "web"}
	for kind, want := range map[string]string{"php": "", "static": "", "proxy": "", "go": "web", "node": "web", "docker": "web"} {
		if got := (Spec{Type: kind}).CommandFolder(c); got != want {
			t.Errorf("%s: %q", kind, got)
		}
	}
}

func TestFolderWarning(t *testing.T) {
	if (Spec{Type: "php"}).FolderWarning(".") == "" {
		t.Error("no warning for the whole PHP project")
	}
	for _, s := range []Spec{{Type: "php"}, {Type: "node"}, {Type: "static"}} {
		if s.FolderWarning("public") != "" || s.Type != "php" && s.FolderWarning(".") != "" {
			t.Error("unexpected warning", s.Type)
		}
	}
}

func TestFolderCodes(t *testing.T) {
	for _, code := range []FolderError{FolderMissing, FolderLink, FolderUnreadable, FolderUnsupported, FolderSetting, FolderIndex, FolderHealth, FolderUpgrade, FolderAmbiguous, FolderFiles, FolderSame, FolderStaging} {
		if !FolderCode(string(code)) {
			t.Error("no message for", code)
		}
	}
	for _, code := range []string{string(FoldersInvalid), string(FoldersMany), string(FoldersNested), string(FoldersServed), string(FoldersVendor), string(FoldersMissing), string(FoldersAddress), string(FoldersFile), string(FoldersUsed), string(FoldersUnsafe), string(FoldersConflict), string(FoldersWaiting), string(FoldersRunning), string(FoldersLink), string(FoldersHardLink), string(FoldersSpecial), string(FoldersOwner), string(FoldersMount), string(FoldersDeep), string(FoldersEntries), string(FoldersLarge), string(FoldersWatches), string(FoldersSpace), string(FoldersSlow), string(FoldersTime), string(FoldersChanged),
		string(FilesUpgrade), string(FilesOnly), string(FilesImage), string(FilesType), string(FilesMissing), string(FilesBuild), string(FilesSetting)} {
		if !FolderCode(code) {
			t.Error("no message for", code)
		}
	}
	for _, code := range []string{"", "writable_other", "files_other", "folder", "folder_other", "stale_plan"} {
		if FolderCode(code) {
			t.Error("unexpected folder code", code)
		}
	}
}
