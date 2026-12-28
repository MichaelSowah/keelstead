// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"encoding/json"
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
	first1, err := s.BeginRelease(item, site.Release{Image: image, Folder: "public", Tree: site.Tree{Files: files, Folders: site.EncodeFolders(first), Origin: "zip"}}, 0)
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
	// A saved list is not the one of a version any more, also before the first
	// version is online.
	_, err = s.db.Exec("UPDATE jobs SET step='failed',finished_at=CURRENT_TIMESTAMP WHERE id=?", first1.ID)
	workerCheck(t, err)
	item.Candidate = site.Candidate{ID: first1.ID, Step: "failed"}
	_, err = s.BeginRelease(item, site.Release{Image: image, Folder: "public", Tree: site.Tree{Files: files, Folders: site.EncodeFolders(first), Origin: "zip"}}, 0)
	workerCheck(t, err)
	want(before...)
	if s, _, old = setupFixture(t, 32); s.SaveFolders(approvedSite(t, s, old.ServerID, "shop.test"), nil) == nil {
		t.Fatal("saved in schema 32")
	}
}

// Until a version is online and nobody has saved the list, each new version
// brings its own. What a kept folder already has stays.
func TestFirstFolders(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	image := "registry.test/shop@sha256:" + strings.Repeat("a", 64)
	storage, cache, media := site.Folder{Path: "storage", Kept: true}, site.Folder{Path: "bootstrap/cache"}, site.Folder{Path: "public/media", Kept: true}
	begin := func(leave map[string][]string, list ...site.Folder) (site.Candidate, error) {
		return s.BeginRelease(item, site.Release{Image: image, Folder: "public", LeaveOut: leave,
			Tree: site.Tree{Files: strings.Repeat("a", 64), Folders: site.EncodeFolders(list), Origin: "zip"}}, item.Revision)
	}
	try := func(leave map[string][]string, list ...site.Folder) site.Candidate {
		t.Helper()
		c, err := begin(leave, list...)
		workerCheck(t, err)
		return c
	}
	end := func(c site.Candidate) {
		t.Helper()
		_, err := s.db.Exec("UPDATE jobs SET step='failed',finished_at=CURRENT_TIMESTAMP WHERE id=?", c.ID)
		workerCheck(t, err)
		item.Candidate = site.Candidate{ID: c.ID, Step: "failed"}
	}
	want := func(list ...SiteFolder) {
		t.Helper()
		if got, err := s.Folders(item.ID); err != nil || !reflect.DeepEqual(got, list) {
			t.Fatalf("%+v %v", got, err)
		}
	}
	row := func(f site.Folder, listed, made bool, leave ...string) SiteFolder {
		return SiteFolder{Folder: f, LeaveOut: append([]string{}, leave...), Listed: listed, Made: made}
	}
	for name, leave := range map[string]map[string][]string{
		"not on the list": {"public/media": {"x"}}, "per version": {"bootstrap/cache": {"x"}}, "outside": {"storage": {"../x"}},
	} {
		if _, err := begin(leave, storage, cache); !errors.Is(err, site.FoldersInvalid) {
			t.Fatal(name, err)
		}
	}
	c := try(map[string][]string{"storage": {"logs"}}, storage, cache)
	want(row(cache, true, false), row(storage, true, false, "logs"))
	end(c)
	// Without a new choice the older one stays. The folder that is not used any
	// more has no data, so nothing is left of it.
	c = try(nil, storage)
	want(row(storage, true, false, "logs"))
	item.Candidate = c
	workerCheck(t, s.OwnFolders(item)) // A command of it is about to write there.
	end(c)
	c = try(map[string][]string{}, media, cache)
	want(row(cache, true, false), row(media, true, false), row(storage, false, true, "logs"))
	end(c)

	// From now on the version is not the settings.
	_, err := s.db.Exec("INSERT INTO jobs(id,operation,target,step) VALUES('route','site.publish',?1,'complete'); INSERT INTO route_changes(job_id,site_id,revision,candidate_id,mode,committed) VALUES('route',?1,1,?2,'local',1)", item.ID, c.ID)
	workerCheck(t, err)
	extra := site.Folder{Path: "uploads", Kept: true}
	c = try(nil, media, extra)
	online := []SiteFolder{row(cache, true, false), row(media, true, false), row(storage, false, true, "logs")}
	want(online...)
	// A version from elsewhere, such as staging, can have a folder that the site
	// never had. Online it has data, so the next version gets it too.
	item.Candidate = c
	workerCheck(t, s.OwnFolders(item))
	want(row(cache, true, false), row(media, true, true), row(storage, false, true, "logs"), row(extra, true, true))
	end(c)
	// One that cannot be on the list beside the others is refused at the start.
	if _, err = begin(nil, site.Folder{Path: "public/media/new", Kept: true}); !errors.Is(err, site.FoldersConflict) {
		t.Fatal(err)
	}
	// What somebody took off the list stays off, also when an older version is
	// online again.
	item.Candidate = try(nil, storage)
	workerCheck(t, s.OwnFolders(item))
	want(row(cache, true, false), row(media, true, true), row(storage, false, true, "logs"), row(extra, true, true))
}

// A restored site has the list and the commands of its backup. A folder with
// data has its record before the first version can fill it anew.
func TestImportFolders(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	key := hostKey(t, s)
	shop, target := approvedSite(t, s, old.ServerID, "shop.test"), approvedSite(t, s, old.ServerID, "new.test")
	workerCheck(t, s.SaveFolders(shop, []SiteFolder{{Folder: site.Folder{Path: "old/media", Kept: true}}, {Folder: site.Folder{Path: "storage", Kept: true}}}))
	workerCheck(t, s.RecordKeptFolder(shop.ID, "old/media"))
	workerCheck(t, s.RecordKeptFolder(shop.ID, "storage"))
	workerCheck(t, s.SaveFolders(shop, []SiteFolder{{Folder: site.Folder{Path: "storage", Kept: true}, LeaveOut: []string{"logs"}}, {Folder: site.Folder{Path: "bootstrap/cache"}}}))
	files := []site.Command{{Text: "php artisan config:cache", Limit: 5}}
	_, err := s.SaveCommands(shop, site.CommandSet{Files: []site.Command{{Text: "php old", Limit: 5}}}, 0)
	workerCheck(t, err)
	_, err = s.SaveCommands(shop, site.CommandSet{Files: files}, 1)
	workerCheck(t, err)
	export := func(change func(map[string][]map[string]any)) []byte {
		t.Helper()
		records, err := s.BackupRecords(t.Context(), shop)
		workerCheck(t, err)
		if change != nil {
			change(records)
		}
		raw, err := json.Marshal(records)
		workerCheck(t, err)
		return raw
	}
	for name, change := range map[string]func(map[string][]map[string]any){
		"another site": func(r map[string][]map[string]any) { r["site_folders"][0]["site_id"] = target.ID },
		"a path":       func(r map[string][]map[string]any) { r["site_folders"][1]["path"] = "../../etc" },
		"vendor":       func(r map[string][]map[string]any) { r["site_folders"][1]["path"] = "vendor" },
		"nested":       func(r map[string][]map[string]any) { r["site_folders"][0]["path"] = "storage/app" },
		"twice": func(r map[string][]map[string]any) {
			r["site_folders"] = append(r["site_folders"], r["site_folders"][2])
		},
		"a leave-out":            func(r map[string][]map[string]any) { r["site_folders"][2]["leave_out"] = `["../x"]` },
		"no list":                func(r map[string][]map[string]any) { r["site_folders"][2]["leave_out"] = "x" },
		"data per version":       func(r map[string][]map[string]any) { r["site_folders"][0]["made_at"] = "2026-01-01 00:00:00" },
		"leaves out per version": func(r map[string][]map[string]any) { r["site_folders"][0]["leave_out"] = `["x"]` },
		"wrong command": func(r map[string][]map[string]any) {
			r["file_command_sets"][1]["commands"] = `[{"text":"'","limit":5}]`
		},
		"no command": func(r map[string][]map[string]any) { r["file_command_sets"][1]["commands"] = "x" },
		"a number twice": func(r map[string][]map[string]any) {
			r["file_command_sets"] = append(r["file_command_sets"], r["file_command_sets"][1])
		},
		"foreign command": func(r map[string][]map[string]any) { r["file_command_sets"][1]["site_id"] = target.ID },
		"two sets": func(r map[string][]map[string]any) {
			r["command_sets"][1]["commands"] = `{"commands":[],"fileCommands":[{"text":"php x","limit":5}]}`
		},
	} {
		if s.ImportRecords(target, shop, export(change), key, key) == nil {
			t.Error("imported", name)
		}
		// What came before the mistake must not stop the next one.
		for _, f := range []string{"site_folders", "file_command_sets", "command_sets"} {
			_, err = s.db.Exec("DELETE FROM "+f+" WHERE site_id=?", target.ID)
			workerCheck(t, err)
		}
	}
	workerCheck(t, s.ImportRecords(target, shop, export(nil), key, key))
	want, err := s.Folders(shop.ID)
	workerCheck(t, err)
	if got, err := s.Folders(target.ID); err != nil || len(got) != 3 || !got[1].Made || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v %v", got, err)
	}
	if c, err := s.Commands(target.ID); err != nil || c.Approved || !reflect.DeepEqual(c.Files, files) {
		t.Fatalf("%+v %v", c, err)
	}
	// The version that comes back brings its own folders, but the list stays.
	settled := func(revision int64) bool {
		t.Helper()
		again := approvedSite(t, s, old.ServerID, "again"+string(rune('0'+revision))+".test")
		from := shop
		from.Revision = revision
		raw := export(nil)
		var records siteRecords
		workerCheck(t, json.Unmarshal(raw, &records))
		workerCheck(t, s.importFolders(again, from, records.Writable))
		var n int
		workerCheck(t, s.db.QueryRow("SELECT count(*) FROM jobs WHERE target=? AND operation=?", again.ID, SaveFoldersOp).Scan(&n))
		return n == 1
	}
	if settled(0) || !settled(1) {
		t.Fatal("wrong record of the list")
	}
}

// A list that has no place for a version that waits is refused before anything of
// that version runs. Later its switch would fail.
func TestFoldersOfAWaitingVersion(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	list := func(paths ...string) (out []SiteFolder) {
		for _, p := range paths {
			out = append(out, SiteFolder{Folder: site.Folder{Path: p, Kept: true}, Listed: true})
		}
		return
	}
	workerCheck(t, s.SaveFolders(item, list("media")))
	c, err := s.BeginRelease(item, site.Release{Image: "registry.test/shop@sha256:" + strings.Repeat("a", 64), Folder: "public",
		Tree: site.Tree{Files: strings.Repeat("a", 64), Folders: site.EncodeFolders([]site.Folder{{Path: "storage", Kept: true}}), Origin: "zip"}}, 0)
	workerCheck(t, err)
	item.Candidate = c
	before, err := s.Folders(item.ID)
	workerCheck(t, err)
	if err = s.SaveFolders(item, list("storage/app")); !errors.Is(err, site.FoldersWaiting) {
		t.Fatal(err)
	}
	if now, err := s.Folders(item.ID); err != nil || !reflect.DeepEqual(now, before) {
		t.Fatal(now, err)
	}
	// Every other list stays possible, and the version can go online.
	workerCheck(t, s.SaveFolders(item, list("uploads")))
	workerCheck(t, s.OwnFolders(item))
	// Its folder is known now, so taking it off the list is a choice.
	workerCheck(t, s.SaveFolders(item, list("storage/app")))
	workerCheck(t, s.OwnFolders(item))
	// So is any list once the version is gone.
	item.Candidate.Step = "failed"
	workerCheck(t, s.SaveFolders(item, list("storage/app/x")))
}
