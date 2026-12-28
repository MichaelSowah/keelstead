// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// commit is a version of the one PHP image with the files of a commit.
func commit(digit string) site.Release {
	return site.Release{Image: shopImage + digestOf("f"), Folder: "public", Tree: site.Tree{
		Files: digestOf(digit), Folders: site.EncodeFolders([]site.Folder{{Path: "storage", Kept: true}, {Path: "bootstrap/cache"}}),
		Origin: "github", Revision: strings.Repeat(digit, 40), Name: "acme/shop",
	}}
}

func savedList(digit string) string {
	return site.Contents{Mounts: []site.Mount{{Source: "/srv/files/" + digestOf(digit), Target: "/app"}}}.Encode()
}

// begun records a private version from files that is ready.
func begun(t *testing.T, s *Store, domain, digit string) site.Site {
	t.Helper()
	item := reload(t, s, domain)
	var err error
	item.Candidate, err = s.BeginRelease(item, commit(digit), item.Revision)
	workerCheck(t, err)
	return readied(t, s, item)
}

func discarded(t *testing.T, s *Store, item site.Site) {
	t.Helper()
	workerCheck(t, s.AdvanceCandidate(&item.Candidate, "removing", "", ""))
	workerCheck(t, s.AdvanceCandidate(&item.Candidate, "discarded", "", ""))
}

func TestVersionFromFiles(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	before := inventoryRows(t, s.db)
	for name, change := range map[string]func(*site.Release){
		"no root folder":      func(r *site.Release) { r.Folder = "" },
		"a short digest":      func(r *site.Release) { r.Tree.Files = "abc" },
		"no list of folders":  func(r *site.Release) { r.Tree.Folders = "" },
		"a writable vendor":   func(r *site.Release) { r.Tree.Folders = `[{"Path":"vendor","Kept":false}]` },
		"an unknown origin":   func(r *site.Release) { r.Tree.Origin = "" },
		"commands in no form": func(r *site.Release) { r.Tree.Commands = "php artisan" },
		"commands, no limit":  func(r *site.Release) { r.Tree.Commands = `["php artisan about"]` },
		"folders of no files": func(r *site.Release) { r.Tree.Files = "" },
	} {
		r := commit("a")
		change(&r)
		if _, err := s.BeginRelease(shop, r, 0); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
			t.Error("accepted:", name, err)
		}
	}
	shop.Type = "node"
	if _, err := s.BeginRelease(shop, commit("a"), 0); !errors.Is(err, site.FilesType) {
		t.Fatal(err)
	}

	item := reload(t, s, "shop.test")
	c, err := s.BeginRelease(item, commit("a"), 0)
	workerCheck(t, err)
	if s.SaveContents(&c, digestOf("k"), savedList("a")) == nil {
		t.Fatal("saved a list before the image was checked")
	}
	workerCheck(t, s.AdvanceCandidate(&c, "creating", "linux/arm64", "sha256:image"))
	if s.SaveContents(&c, digestOf("k"), "{}") == nil || s.SaveContents(&c, "", savedList("a")) == nil {
		t.Fatal("saved an empty list")
	}
	workerCheck(t, s.SaveContents(&c, digestOf("k"), savedList("a")))
	if s.SaveContents(&c, digestOf("k"), savedList("b")) == nil {
		t.Fatal("changed the list of a version")
	}
	if got := reload(t, s, "shop.test").Candidate; got.Tree != c.Tree || got.Tree.Contents != savedList("a") || got.Tree.Commands != "" {
		t.Fatal(got.Tree)
	}
	// Schema 32 says what is missing and writes nothing.
	s, _, old = setupFixture(t, 32)
	shop = approvedSite(t, s, old.ServerID, "shop.test")
	before = inventoryRows(t, s.db)
	if _, err = s.BeginRelease(shop, commit("a"), 0); !errors.Is(err, site.FilesUpgrade) || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal(err)
	}
}

// Both versions have the same image, so the image and its release ID are equal.
// Only the files tell them apart.
func TestTwoCommitsInTheInventory(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	approvedSite(t, s, old.ServerID, "shop.test")
	switchedTo(t, s, begun(t, s, "shop.test", "a"))
	shop := switchedTo(t, s, begun(t, s, "shop.test", "b"))
	first, _, err := s.Deployment(shop, 1)
	workerCheck(t, err)
	if first.ReleaseID != shop.Active.ReleaseID || first.Tree.Files != digestOf("a") || shop.Active.Tree.Files != digestOf("b") || first.SameRelease(shop.Active) {
		t.Fatal(first.Tree, shop.Active.Tree)
	}
	image := approvedSite(t, s, old.ServerID, "image.test")
	image.Active = site.Candidate{ID: uuid.NewString(), Image: shopImage + digestOf("e")}
	if _, err = s.BeginRelease(image, commit("a"), 0); !errors.Is(err, site.FilesImage) {
		t.Fatal(err)
	}
	// A finished image on this site would start without any code.
	if _, err = s.BeginCandidate(shop, shopImage+digestOf("e"), "public", 2); !errors.Is(err, site.FilesOnly) {
		t.Fatal(err)
	}
	if _, err = s.BeginCI(shop, shopImage+digestOf("e"), "robot", "local"); !errors.Is(err, site.FilesOnly) {
		t.Fatal(err)
	}
	// Whatever only repeats the version brings its files along.
	for name, begin := range map[string]func(site.Site) (site.Candidate, error){
		"rollback":     func(s2 site.Site) (site.Candidate, error) { return s.BeginRelease(s2, first.Release(), 2) },
		"other limits": func(s2 site.Site) (site.Candidate, error) { return s.BeginRuntime(s2, site.Serving{MemoryMiB: 512}) },
	} {
		item := reload(t, s, "shop.test")
		want := item.Active.Tree
		if name == "rollback" {
			want = first.Tree
		}
		item.Candidate, err = begin(item)
		workerCheck(t, err)
		if got := reload(t, s, "shop.test").Candidate.Tree; got != want.Choice() {
			t.Error(name, got)
		}
		discarded(t, s, item)
	}
}

func TestReservedOnFiles(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	key := hostKey(t, s)
	image := approvedSite(t, s, old.ServerID, "image.test")
	batch := map[string]site.Setting{"PHP_INI_SCAN_DIR": {Value: ":/tmp"}}
	_, err := s.ChangeSettings(image, key, batch)
	workerCheck(t, err) // Today's sites keep this freedom.
	image = reload(t, s, "image.test")
	c := site.Candidate{Image: commit("a").Image, Folder: "public", Tree: commit("a").Tree}
	if err = s.CheckFolder(image, c); !errors.Is(err, site.FilesSetting) {
		t.Fatal(err)
	}
	approvedSite(t, s, old.ServerID, "shop.test")
	shop := switchedTo(t, s, begun(t, s, "shop.test", "a"))
	for name, want := range map[string]error{"PHP_INI_SCAN_DIR": site.FilesSetting, "PHPRC": site.FilesSetting, site.VisitorVariable: site.FolderSetting, "SERVER_ROOT": site.FolderSetting} {
		if _, err = s.ChangeSettings(shop, key, map[string]site.Setting{name: {Value: "x"}}); !errors.Is(err, want) || !strings.Contains(err.Error(), name) {
			t.Error(name, err)
		}
	}
}

func TestCommandsBelongToTheFiles(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	stage := approvedSite(t, s, old.ServerID, "copy.test")
	_, err := s.SaveCommands(stage, testSet(), 0)
	workerCheck(t, err)
	set, err := s.Commands(stage.ID)
	workerCheck(t, err)
	item := begun(t, s, "copy.test", "a")
	version, err := s.NewVersion(item, item.Candidate.ID, set, nil)
	workerCheck(t, err)
	runStep(t, s, version, 0, StepOK, 0)
	tested := func(digit string) bool {
		t.Helper()
		r := commit(digit)
		ok, err := s.Tested(stage.ID, site.Candidate{Image: r.Image, Tree: r.Tree}, *set.Migration)
		workerCheck(t, err)
		return ok
	}
	if !tested("a") || tested("b") {
		t.Fatal("staging tested another commit")
	}
	// A setup that starts its version anew does not migrate twice, but another
	// commit has not migrated at all.
	discarded(t, s, item)
	item = begun(t, s, "copy.test", "b")
	if kept, err := s.KeepVersion(item, item.Candidate); err != nil || kept {
		t.Fatal(kept, err)
	}
	discarded(t, s, item)
	item = begun(t, s, "copy.test", "a")
	if kept, err := s.KeepVersion(item, item.Candidate); err != nil || !kept {
		t.Fatal(kept, err)
	}
}

func TestCISkippedByFiles(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	approvedSite(t, s, old.ServerID, "shop.test")
	_, err := s.SaveCommands(reload(t, s, "shop.test"), testSet(), 0)
	workerCheck(t, err)
	ci := begun(t, s, "shop.test", "a")
	rows{t, s}.must("INSERT INTO ci_requests(job_id,actor,mode) VALUES(?,'robot','local')", ci.Candidate.ID)
	first := switchedTo(t, s, ci).Active.ID
	second := switchedTo(t, s, begun(t, s, "shop.test", "b")).Active.ID
	for id, want := range map[string]bool{first: true, second: false} {
		if got, err := s.CISkipped(id); err != nil || got != want {
			t.Fatal(got, want, err)
		}
	}
}

func TestMigrationBelongsToFiles(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	key := hostKey(t, s)
	args := []string{"php", "artisan", "migrate"}
	ready := func(item site.Site, err error) site.Site {
		t.Helper()
		workerCheck(t, err)
		workerCheck(t, s.Authorize(item, "registry.test/shop"))
		item.Database, err = s.PlanDatabase(item, "app", key)
		workerCheck(t, err)
		workerCheck(t, s.FinishDatabase(item))
		item = reload(t, s, item.Domain)
		r := commit("a")
		item.Active = site.Candidate{Image: r.Image, Folder: r.Folder, Tree: r.Tree, Config: item.Config}
		return item
	}
	prod := ready(s.Register(old.ServerID, site.Spec{Type: "php", Domain: "live.test", Health: "/", Port: 8080}))
	stage := ready(s.RegisterStaging(prod, "stage.test"))
	begin := func(item site.Site, digit string) (string, error) {
		r := commit(digit)
		return s.BeginMigration(item, "one", site.Candidate{Image: r.Image, Tree: r.Tree}, item.Config, key, args, false)
	}
	job, err := begin(stage, "a")
	workerCheck(t, err)
	workerCheck(t, s.FinishCommand(job, 0))
	if again, err := begin(stage, "a"); !errors.Is(err, ErrApplied) || again != job {
		t.Fatal(again, err)
	}
	if _, err = begin(stage, "b"); err == nil || errors.Is(err, ErrApplied) {
		t.Fatal("another commit took over the migration", err)
	}
	p, err := s.ReconcileMigrations(prod, stage)
	workerCheck(t, err)
	if len(p.Pending) != 1 || p.Pending[0].Files != digestOf("a") {
		t.Fatal(p.Pending)
	}
	moved := stage
	moved.Active.Tree = commit("b").Tree
	if _, err = s.ReconcileMigrations(prod, moved); err == nil || !strings.Contains(err.Error(), "not tested") {
		t.Fatal(err)
	}
	copied := ready(s.Register(old.ServerID, site.Spec{Type: "php", Domain: "copy.test", Health: "/", Port: 8080}))
	workerCheck(t, s.CopyHistory(stage, copied))
	if h, err := s.Migrations(copied.ID); err != nil || len(h) != 1 || h[0].Files != digestOf("a") {
		t.Fatal(h, err)
	}
	// The same command, applied by another commit in production, conflicts.
	other, err := begin(prod, "b")
	workerCheck(t, err)
	// Until a migration ends, the clean-up leaves its files.
	if open, err := s.OpenTrees(t.Context()); err != nil || !slices.Equal(open, []string{digestOf("b")}) {
		t.Fatal(open, err)
	}
	workerCheck(t, s.FinishCommand(other, 0))
	if open, err := s.OpenTrees(t.Context()); err != nil || len(open) != 0 {
		t.Fatal(open, err)
	}
	if _, err = s.ReconcileMigrations(prod, stage); err == nil || !strings.Contains(err.Error(), "conflicting") {
		t.Fatal(err)
	}
}

// A staging copy and its promotion name the deployment, not only its image.
func TestStagingPinsTheCommit(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	approvedSite(t, s, old.ServerID, "shop.test")
	shop := switchedTo(t, s, begun(t, s, "shop.test", "a"))
	b, err := s.CloneBaseline(shop, "copy.test", 1, "")
	workerCheck(t, err)
	stage, err := s.AllocateStaging(shop, "copy.test", b.ID)
	workerCheck(t, err)
	workerCheck(t, s.Authorize(stage, "registry.test/shop"))
	stage = reload(t, s, "copy.test")
	stage.Candidate, err = s.BeginRelease(stage, shop.Active.Release(), 0)
	workerCheck(t, err)
	stage = switchedTo(t, s, readied(t, s, stage))
	if !stage.Active.SameRelease(shop.Active) {
		t.Fatal(stage.Active.Tree)
	}
	stage = switchedTo(t, s, begun(t, s, "copy.test", "b"))
	other := stage.Active
	other.Tree.Files = digestOf("a")
	if _, err = s.BeginPromotion(shop, other, Promotion{Stage: stage, BackupID: uuid.NewString(), Confirmation: digestOf("c"), Schema: "none"}); err == nil || err.Error() != "untested files" {
		t.Fatal(err)
	}
	c, err := s.BeginPromotion(shop, stage.Active, Promotion{Stage: stage, BackupID: uuid.NewString(), Confirmation: digestOf("c"), Schema: "none"})
	workerCheck(t, err)
	if c.Tree != stage.Active.Tree.Choice() || c.Tree.Files != digestOf("b") {
		t.Fatal(c.Tree)
	}
	shop.Candidate = c
	discarded(t, s, shop)
	shop = switchedTo(t, s, begun(t, s, "shop.test", "c"))
	if _, err = s.CloneBaseline(shop, "copy.test", 0, b.ID); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatal("the copy counts for another commit", err)
	}
}

// The code of such a version is not in its image, so its record never counts as
// one of a finished image.
func TestFilesAreNeverAnImage(t *testing.T) {
	for name, break_ := range map[string]func(rows, site.Site){
		"no root folder": func(r rows, s site.Site) { r.must("DELETE FROM release_folders WHERE job_id=?", s.Candidate.ID) },
		"another type":   func(r rows, s site.Site) { r.must("UPDATE sites SET type='docker' WHERE id=?", s.ID) },
		"another folder": func(r rows, s site.Site) {
			r.must("UPDATE release_files SET folders='[{\"Path\":\"public\",\"Kept\":true}]' WHERE job_id=?", s.Candidate.ID)
		},
	} {
		for _, online := range []bool{false, true} {
			s, _, old := setupFixture(t, 33)
			approvedSite(t, s, old.ServerID, "shop.test")
			item := begun(t, s, "shop.test", "a")
			if online {
				switchedTo(t, s, item)
			}
			break_(rows{t, s}, item)
			if got, err := s.Site("shop.test"); err == nil {
				t.Error("loaded with", name, online, got.Candidate, got.Active)
			}
		}
	}
	// A static site has no image at all.
	s, _, old := setupFixture(t, 33)
	static, err := s.Register(old.ServerID, site.Spec{Type: "static", Domain: "static.test", Health: "/"})
	workerCheck(t, err)
	c := site.Candidate{Digest: digestOf("d"), IndexHash: digestOf("e")}
	c, err = s.StageArtifact(static, c)
	workerCheck(t, err)
	reload(t, s, "static.test")
	rows{t, s}.must("INSERT INTO release_files(job_id,files,folders,commands,origin,revision) VALUES(?,?,'[]','','zip','')", c.ID, digestOf("a"))
	if _, err = s.Site("static.test"); err == nil {
		t.Error("loaded a static site with a version from files")
	}
}

func TestKeptFolderRecord(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	for _, want := range []bool{false, true, true} {
		if made, err := s.KeptFolder(shop.ID, "storage"); err != nil || made != want {
			t.Fatal(made, want, err)
		}
		workerCheck(t, s.RecordKeptFolder(shop.ID, "storage"))
	}
}

// Before anything of a site ran for real, its kept folders hold only what an
// untested version brought.
func TestFoldersBelongToTheSite(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	owns := func(domain string, want bool) {
		t.Helper()
		if got, err := s.OwnsFolders(reload(t, s, domain).ID); err != nil || got != want {
			t.Fatal(domain, got, err)
		}
	}
	approvedSite(t, s, old.ServerID, "shop.test")
	item := begun(t, s, "shop.test", "a")
	owns("shop.test", false)
	// The switch says so before a visitor can come, even if it fails later.
	p, err := s.BeginRoute(item, "local", "site.activate")
	workerCheck(t, err)
	owns("shop.test", true)
	for path, want := range map[string]bool{"storage": true, "bootstrap/cache": false} {
		if made, err := s.KeptFolder(item.ID, path); err != nil || made != want {
			t.Fatal(path, made, err)
		}
	}
	workerCheck(t, s.FinishRoute(p.ID, false))
	owns("shop.test", true)

	// A command can write into a folder too, and is not repeated later.
	approvedSite(t, s, old.ServerID, "second.test")
	_, err = s.SaveCommands(reload(t, s, "second.test"), testSet(), 0)
	workerCheck(t, err)
	item = begun(t, s, "second.test", "a")
	set, err := s.Commands(item.ID)
	workerCheck(t, err)
	version, err := s.NewVersion(item, item.Candidate.ID, set, nil)
	workerCheck(t, err)
	owns("second.test", false)
	_, err = s.BeginStep(version, 0)
	workerCheck(t, err)
	owns("second.test", true)

	third := approvedSite(t, s, old.ServerID, "third.test")
	owns("third.test", false)
	rows{t, s}.must("INSERT INTO jobs(id,operation,target,step,finished_at) VALUES('one','site.run',?,'exit-0',CURRENT_TIMESTAMP)", third.ID)
	owns("third.test", true)
}

// A site has files while one of them is online or on its way there, or while a
// kept folder has data. One that was tried and taken away does not count.
func TestHasFiles(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	has := func(domain string, want bool) {
		t.Helper()
		if got, err := s.HasFiles(reload(t, s, domain).ID); err != nil || got != want {
			t.Fatal(domain, got, err)
		}
	}
	online := func(item site.Site) {
		t.Helper()
		p, err := s.BeginRoute(item, "local", "site.activate")
		workerCheck(t, err)
		workerCheck(t, s.CommitRoute(p))
		workerCheck(t, s.FinishRoute(p.ID, true))
	}
	image := func(domain string) site.Site {
		t.Helper()
		item := reload(t, s, domain)
		var err error
		item.Candidate, err = s.BeginCandidate(item, shopImage+digestOf("e"), "", item.Revision)
		workerCheck(t, err)
		return readied(t, s, item)
	}
	approvedSite(t, s, old.ServerID, "shop.test")
	has("shop.test", false)
	tried := begun(t, s, "shop.test", "a")
	has("shop.test", true)
	discarded(t, s, tried)
	has("shop.test", false)
	online(image("shop.test"))
	has("shop.test", false)

	approvedSite(t, s, old.ServerID, "second.test")
	online(begun(t, s, "second.test", "a"))
	has("second.test", true)
	rows{t, s}.must("DELETE FROM site_folders")
	has("second.test", true)

	// Visitors may have come to a switch that failed, and a command may have
	// written. Then the data counts, whatever the site runs later.
	third := approvedSite(t, s, old.ServerID, "third.test")
	tried = begun(t, s, "third.test", "a")
	p, err := s.BeginRoute(tried, "local", "site.activate")
	workerCheck(t, err)
	workerCheck(t, s.FinishRoute(p.ID, false))
	discarded(t, s, reload(t, s, "third.test"))
	has("third.test", true)
	online(image("third.test"))
	has("third.test", true)
	rows{t, s}.must("DELETE FROM site_folders WHERE site_id=?", third.ID)
	has("third.test", false)

	approvedSite(t, s, old.ServerID, "fourth.test")
	tried = begun(t, s, "fourth.test", "a")
	workerCheck(t, s.OwnFolders(tried))
	if made, err := s.KeptFolder(tried.ID, "storage"); err != nil || !made {
		t.Fatal(made, err)
	}
	discarded(t, s, tried)
	has("fourth.test", true)
	workerCheck(t, s.OwnFolders(reload(t, s, "shop.test")))
	has("shop.test", false)
}

// The commands of a version that does not start yet have a job of their own. An
// abandoned one ends, and the outcome of its request can still be read.
func TestFileCommandJobs(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	works := func(want bool) {
		t.Helper()
		if got, err := s.HasOpenWork(shop.ID); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	works(false)
	id, err := s.BeginFiles(shop)
	workerCheck(t, err)
	works(true)
	if open, err := s.OpenCommands(); err != nil || !open[id] {
		t.Fatal(open, err)
	}
	if got, err := s.HasOpenWork(old.ID); err != nil || got {
		t.Fatal("the work of another site", err)
	}
	workerCheck(t, s.EndFiles(id, true))
	works(false)
	if s.EndFiles(id, false) == nil {
		t.Fatal("ended twice")
	}
	left, err := s.BeginFiles(shop)
	workerCheck(t, err)
	workerCheck(t, s.AbandonFiles(old.ID))
	works(true)
	workerCheck(t, s.AbandonFiles(shop.ID))
	works(false)
	var done, failed string
	workerCheck(t, s.db.QueryRow("SELECT (SELECT step FROM jobs WHERE id=?),(SELECT step FROM jobs WHERE id=?)", id, left).Scan(&done, &failed))
	if done != "complete" || failed != "failed" {
		t.Fatal(done, failed)
	}
	c := begun(t, s, "shop.test", "a")
	works(false)
	if owns, err := s.OwnsFolders(c.ID); err != nil || owns {
		t.Fatal("commands that repeat for each version make data", err)
	}
}
