// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// The first version brings the list. Afterwards only a save changes it, and what
// leaves the list keeps its data until somebody deletes it.
func TestFolderSettings(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	files := strings.Repeat("a", 64)
	folder := func(path string, kept, listed, made bool, leave ...string) SiteFolder {
		return SiteFolder{Folder: site.Folder{Path: path, Kept: kept}, LeaveOut: append([]string{}, leave...), Listed: listed, Made: made}
	}
	want := func(list ...SiteFolder) {
		t.Helper()
		got, err := s.Folders(item.ID)
		if err != nil || len(got)+len(list) > 0 && !reflect.DeepEqual(got, list) {
			t.Fatalf("%+v %v", got, err)
		}
	}
	want()
	first := []site.Folder{{Path: "storage", Kept: true}, {Path: "bootstrap/cache"}}
	image := "registry.test/shop@sha256:" + strings.Repeat("a", 64)
	_, err := s.BeginRelease(item, site.Release{Image: image, Folder: "public", Tree: site.Tree{Files: files, Folders: site.EncodeFolders(first), Origin: "zip"}}, 0)
	workerCheck(t, err)
	want(folder("bootstrap/cache", false, true, false), folder("storage", true, true, false))
	workerCheck(t, s.RecordKeptFolder(item.ID, "storage"))

	workerCheck(t, s.SaveFolders(item, []SiteFolder{folder("storage", true, true, false, "logs", "framework/cache"), folder("public/media", true, true, false)}))
	want(folder("bootstrap/cache", false, false, false), folder("public/media", true, true, false), folder("storage", true, true, true, "logs", "framework/cache"))
	if list, err := s.Folders(item.ID); err != nil || len(ListedFolders(list)) != 2 {
		t.Fatal(list, err)
	}
	// Nobody deletes what the next version gets.
	if err = s.ForgetFolder(item, "storage"); err == nil {
		t.Fatal("forgot a folder on the list")
	}
	// The same path as a folder per version leaves the data of the kept one.
	workerCheck(t, s.SaveFolders(item, []SiteFolder{folder("storage", false, true, false)}))
	want(folder("bootstrap/cache", false, false, false), folder("public/media", true, false, false), folder("storage", false, true, false), folder("storage", true, false, true, "logs", "framework/cache"))
	workerCheck(t, s.ForgetFolder(item, "storage"))
	if err = s.ForgetFolder(item, "storage"); err == nil {
		t.Fatal("forgot it twice")
	}
	workerCheck(t, s.SaveFolders(item, nil))
	if list, err := s.Folders(item.ID); err != nil || ListedFolders(list) != nil || len(list) != 4 {
		t.Fatal(list, err)
	}
	before, err := s.Folders(item.ID)
	workerCheck(t, err)
	served := item
	served.Active.Folder = "public"
	served.Active.ID, served.Active.Tree.Files = "one", files
	for name, bad := range map[string][]SiteFolder{
		"nested":      {folder("storage", true, true, false), folder("storage/app", false, true, false)},
		"root":        {folder("public", true, true, false)},
		"vendor":      {folder("vendor", true, true, false)},
		"outside":     {folder("../x", true, true, false)},
		"leaves up":   {folder("storage", true, true, false, "../x")},
		"leaves all":  {folder("storage", true, true, false, ".")},
		"leaves root": {folder("storage", true, true, false, "/logs")},
		"twice":       {folder("storage", true, true, false, "logs", "logs")},
		"per version": {folder("storage", false, true, false, "logs")},
		"nine":        make([]SiteFolder, 9),
	} {
		var code site.FoldersError
		if err = s.SaveFolders(served, bad); !errors.As(err, &code) {
			t.Error(name, err)
		}
	}
	image0 := item
	image0.Active = site.Candidate{ID: "one", Image: image}
	if err = s.SaveFolders(image0, nil); !errors.Is(err, site.FilesImage) {
		t.Fatal(err)
	}
	want(before...)
	if s, _, old = setupFixture(t, 32); s.SaveFolders(approvedSite(t, s, old.ServerID, "shop.test"), nil) == nil {
		t.Fatal("saved in schema 32")
	}
}
