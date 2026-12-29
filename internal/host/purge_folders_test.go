// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// goneLab has a site from files with data in all of its folders.
type goneLab struct {
	*filesLab
	s     site.Site
	dir   string
	purge purgeRunner
}

func newGoneLab(t *testing.T) *goneLab {
	t.Helper()
	h := newFilesLab(t)
	r := commitOf(t, h.SiteManager, "one", site.Folder{Path: "storage/app", Kept: true}, site.Folder{Path: "bootstrap/cache"})
	x := &goneLab{filesLab: h, s: h.deploy(r), purge: crashPurger(h.SiteManager)}
	x.dir = filepath.Join(h.host.sites, x.s.ApplicationID, x.s.ID)
	x.saveFolders(inventory.SiteFolder{Folder: site.Folder{Path: "storage/app", Kept: true}, LeaveOut: []string{"cache"}}, inventory.SiteFolder{Folder: site.Folder{Path: "bootstrap/cache"}})
	put(t, filepath.Join(x.dir, keptFolders, "storage+app"), map[string]string{"photos/a.jpg": "photo", "photos/b.jpg": "another", "cache/x": "made again"})
	hollow(t, filepath.Join(x.dir, keptFolders, "storage+app", "photos/big"))
	for _, name := range []string{addedFiles, temporaries, keptDownloads} {
		dir, err := h.host.siteStore(x.s, name)
		must(t, err)
		must(t, os.MkdirAll(filepath.Join(dir, "some/folder"), 0700))
		must(t, os.WriteFile(filepath.Join(dir, "some/file"), []byte("x"), 0600))
	}
	return x
}

func (x *goneLab) retired(t *testing.T) {
	t.Helper()
	must(t, x.Delete(t.Context(), x.domain, Confirmation(x.now())))
}

// saves makes the backup of the whole server that a removal needs.
func (x *goneLab) saves(t *testing.T) string {
	t.Helper()
	r, _, _ := openBackup(t, x.SiteManager, x.key, "")
	return r.ID
}

func (x *goneLab) has(t *testing.T, name string, want bool) {
	t.Helper()
	if _, err := os.Lstat(name); err == nil != want || err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(name, want, err)
	}
}

func (x *goneLab) tree(files string) string { return filepath.Join(x.host.treeRoot(), files) }

func TestPurgeSiteFromFiles(t *testing.T) {
	x := newGoneLab(t)
	// Another site has the same files and the same PHP image.
	r := site.Release{Image: x.s.Active.Image, Folder: x.s.Active.Folder, Names: true, Tree: x.s.Active.Tree}
	second := x.other(t, "second.test")
	r.Tree.Key = ""
	other := second.deploy(r)
	put(t, second.mount(other.Active, "/app/storage/app"), map[string]string{"mine.txt": "of the second site"})
	packages, err := x.host.siteStore(other, keptDownloads)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(packages, "package.zip"), []byte("x"), 0600))
	files := x.s.Active.Tree.Files

	x.retired(t)
	must(t, x.cleanVersions(t.Context()))
	x.has(t, x.tree(files), true)
	id := x.saves(t)
	page, err := x.ManagementServerBackups(t.Context())
	must(t, err)
	if len(page.Retired) != 1 || !slices.Equal(page.Retired[0].Kept, []string{"storage/app"}) {
		t.Fatalf("%+v", page.Retired)
	}
	p, err := x.purge.check(t.Context(), x.s.ID, id)
	must(t, err)
	shown := strings.Join(append(p.Preview.Resources, p.Remaining...), "\n")
	for _, want := range []string{"The kept folder storage/app, without a copy of cache in any backup, " + filepath.Join(x.dir, "kept/storage+app"), "remove the kept folder storage/app", "remove the folders of its versions", "remove what Composer downloaded for it"} {
		if !strings.Contains(shown, want) {
			t.Fatalf("no %q in\n%s", want, shown)
		}
	}
	if strings.Contains(strings.ToLower(shown), "uploads") {
		t.Fatal("calls them uploads\n", shown)
	}
	state, err := x.purge.confirm(t.Context(), x.s.ID, p.Token, func(p PurgeCheck) error {
		if len(p.State.Kept) != 1 || p.State.Shown("uploads") != "site folders" {
			t.Error(p.State)
		}
		return nil
	})
	must(t, err)
	if state.Finished == "" || !slices.Equal(state.Kept, []string{"storage/app"}) {
		t.Fatalf("%+v", state)
	}
	x.has(t, x.dir, false)
	x.has(t, x.tree(files), true)
	if left, _ := os.ReadDir(filepath.Join(x.host.sites, ".purge")); len(left) != 0 {
		t.Fatal(left)
	}
	if got := read(t, filepath.Join(second.mount(second.now().Active, "/app/storage/app"), "mine.txt")); string(got) != "of the second site" {
		t.Fatalf("%q", got)
	}
	x.has(t, filepath.Join(packages, "package.zip"), true)
	var audit bytes.Buffer
	must(t, x.ExportPurgeAudit(t.Context(), &audit))
	if n := strings.Count(audit.String(), `"Kept":["storage/app"]`); n != 2 {
		t.Fatal(n, audit.String())
	}
	// The second site can still save, deploy and leave as well.
	second.deploy(r)
	openBackup(t, x.SiteManager, x.key, "")
	must(t, x.Delete(t.Context(), second.domain, Confirmation(second.now())))
	p, err = x.purge.check(t.Context(), other.ID, x.saves(t))
	must(t, err)
	_, err = x.purge.confirm(t.Context(), other.ID, p.Token, approvePurge)
	must(t, err)
	x.has(t, x.tree(files), false)
	trees, replaced, err := tree.Trees(x.host.treeRoot())
	must(t, err)
	if len(trees)+len(replaced) != 0 {
		t.Fatal(trees, replaced)
	}
	openBackup(t, x.SiteManager, x.key, "")
}

// A backup that cannot hold everything is no reason to delete the rest.
func TestPurgeNeedsWholeKeptFolder(t *testing.T) {
	x := newGoneLab(t)
	kept := filepath.Join(x.dir, keptFolders, "storage+app")
	must(t, os.Symlink("/etc/passwd", filepath.Join(kept, "photos/link")))
	x.retired(t)
	must(t, x.cleanVersions(t.Context())) // The files of its version stay for the backup.
	id := x.saves(t)
	refused := func(id string, want ...string) {
		t.Helper()
		_, err := x.purge.check(t.Context(), x.s.ID, id)
		for _, w := range want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Fatalf("no %q in %v", w, err)
			}
		}
	}
	refused(id, "storage/app", "photos/link", "a link", "--waive-backup")
	must(t, os.Remove(filepath.Join(kept, "photos/link")))
	refused(id, "") // This backup was not complete, so it is no proof.
	id = x.saves(t)
	check := func() PurgeCheck {
		t.Helper()
		p, err := x.purge.check(t.Context(), x.s.ID, id)
		must(t, err)
		return p
	}
	for what, change := range map[string]func() func(){
		"file": func() func() {
			name := filepath.Join(kept, "photos/a.jpg")
			must(t, os.WriteFile(name, []byte("PHOTO"), 0600))
			return func() {}
		},
		"new file": func() func() {
			name := filepath.Join(kept, "new")
			must(t, os.WriteFile(name, nil, 0600))
			return func() { must(t, os.Remove(name)) }
		},
	} {
		p := check()
		back := change()
		if _, err := x.purge.confirm(t.Context(), x.s.ID, p.Token, approvePurge); err == nil {
			t.Fatal("deleted after a change:", what)
		}
		refused(id, "")
		back()
		id = x.saves(t)
	}
	// It changes while the owner reads the plan.
	p := check()
	_, err := x.purge.confirm(t.Context(), x.s.ID, p.Token, func(PurgeCheck) error {
		return os.WriteFile(filepath.Join(kept, "late"), nil, 0600)
	})
	if err == nil {
		t.Fatal("deleted a file that no backup has")
	}
	must(t, os.Remove(filepath.Join(kept, "late")))
	// A folder that nobody listed.
	strange := filepath.Join(x.dir, keptFolders, "other")
	must(t, os.Mkdir(strange, 0700))
	refused(id, strange)
	must(t, os.Rename(kept, filepath.Join(x.dir, keptFolders, "aside")))
	refused(id, "storage/app is missing")
	// Without a backup everything goes, and the plan says what is not there.
	p, err = x.purge.check(t.Context(), x.s.ID, "waive")
	must(t, err)
	if text := strings.Join(p.Preview.Resources, "\n"); !strings.Contains(text, "Already gone: the kept folder storage/app") || !strings.Contains(text, strange) {
		t.Fatal(text)
	}
	_, err = x.purge.confirm(t.Context(), x.s.ID, p.Token, approvePurge)
	must(t, err)
	x.has(t, x.dir, false)
	x.has(t, x.tree(x.s.Active.Tree.Files), false)
}

// A removal that was killed at any place can be finished, and nothing else goes.
func TestPurgeFoldersKilled(t *testing.T) {
	crashChild(t, os.Geteuid())
	x := newGoneLab(t)
	second := x.other(t, "second.test")
	r := site.Release{Image: x.s.Active.Image, Folder: x.s.Active.Folder, Names: true, Tree: x.s.Active.Tree}
	r.Tree.Key = ""
	other := second.deploy(r)
	put(t, second.mount(other.Active, "/app/storage/app"), map[string]string{"mine.txt": "of the second site"})
	x.retired(t)
	many := map[string]string{}
	for i := range 5000 {
		many[fmt.Sprintf("many/%d/%d", i%50, i)] = ""
	}
	put(t, filepath.Join(x.dir, keptFolders, "storage+app"), many)
	id := x.saves(t)
	last := 0
	for _, at := range []string{
		"intent:", "before:isolate", "after:isolate", "before:remove held folder", "partly:remove held folder", "partly:remove held folder", "after:remove held folder", "verified:remove held folder", "after:remove held folder",
		"after:remove held folder", "verified:remove held folder", "after:remove held entry", "after:remove empty holding", "before:finalize", "verified:finalize",
	} {
		p, err := x.purge.check(t.Context(), x.s.ID, id)
		must(t, err)
		if strings.Contains(strings.Join(p.Remaining, "\n"), "uploads") {
			t.Fatal(at, p.Remaining)
		}
		killAt(t, x.purge, x.s.ID, p, at)
		st := purgeStatusAfterKill(t, x.SiteManager, x.s.ID)
		if !slices.Equal(st.Kept, []string{"storage/app"}) || st.Finished == "" && st.Next < last {
			t.Fatalf("%s %+v", at, st)
		}
		last = st.Next
		// The other work of the server goes on meanwhile.
		must(t, x.cleanVersions(t.Context()))
		must(t, x.cleanFiles(t.Context()))
		x.has(t, x.tree(x.s.Active.Tree.Files), true)
		if got := read(t, filepath.Join(second.mount(second.now().Active, "/app/storage/app"), "mine.txt")); string(got) != "of the second site" {
			t.Fatalf("%q", got)
		}
	}
	x.has(t, x.dir, false)
	st := purgeStatusAfterKill(t, x.SiteManager, x.s.ID)
	if st.Finished == "" {
		t.Fatalf("%+v", st)
	}
	second.deploy(r)
	openBackup(t, x.SiteManager, x.key, "")
}

// A large folder does not keep the server from its work, and one that was
// removed in part is finished later.
func TestPurgeLargeFolder(t *testing.T) {
	x := newGoneLab(t)
	dir := filepath.Join(x.dir, keptFolders, "storage+app")
	many := map[string]string{}
	for i := range 3000 {
		many["many/"+string(rune('a'+i%26))+strings.Repeat("x", i%7)+"/"+time.Unix(int64(i), 0).UTC().Format("150405")] = ""
	}
	put(t, dir, many)
	before := purgeSlice
	purgeSlice = 20 * time.Millisecond
	if runtime.GOOS == "linux" { // Its files go much faster.
		purgeSlice = 300 * time.Microsecond
	}
	t.Cleanup(func() { purgeSlice = before })
	x.retired(t)
	p, err := x.purge.check(t.Context(), x.s.ID, "waive")
	must(t, err)
	parts := 0
	stop := errors.New("stop")
	x.purge.checkpoint = func(at string) error {
		if strings.HasPrefix(at, "partly") {
			if parts++; parts == 3 {
				return stop
			}
		}
		return nil
	}
	if _, err = x.purge.confirm(t.Context(), x.s.ID, p.Token, approvePurge); !errors.Is(err, stop) {
		t.Fatal(parts, err)
	}
	st, err := x.PurgeStatus(t.Context(), x.s.ID)
	must(t, err)
	if !st.Started {
		t.Fatalf("%+v", st)
	}
	// Somebody else works between two parts.
	worked := 0
	x.purge.checkpoint = func(at string) error {
		if strings.HasPrefix(at, "partly") {
			go func() {
				_ = x.withInventory(true, func(*inventory.Store, inventory.Server) error { worked++; return nil })
			}()
		}
		return nil
	}
	p, err = x.purge.check(t.Context(), x.s.ID, "waive")
	must(t, err)
	_, err = x.purge.confirm(t.Context(), x.s.ID, p.Token, approvePurge)
	must(t, err)
	x.has(t, x.dir, false)
	must(t, x.withInventory(true, func(*inventory.Store, inventory.Server) error {
		if worked == 0 {
			t.Error("nobody else could work")
		}
		return nil
	}))
}

// The step removes the folder that was reviewed, and no other one.
// A link in the uploads does not stop a backup any more, so it must not stop
// the last step either.
func TestPurgeUploadsWithLinks(t *testing.T) {
	x := newGoneLab(t)
	x.purge.readers.uploadUID = siteUser
	must(t, x.writeSite(x.domain, func(db *inventory.Store, s site.Site) error { return x.ensureUploads(db, &s, siteUser) }))
	uploads := filepath.Join(x.dir, "uploads")
	other := filepath.Join(t.TempDir(), "other")
	must(t, os.WriteFile(other, []byte("stays"), 0600))
	put(t, uploads, map[string]string{"a/one.txt": "1"})
	must(t, os.Symlink(other, filepath.Join(uploads, "a/link")))
	must(t, os.Link(filepath.Join(uploads, "a/one.txt"), filepath.Join(uploads, "a/two.txt")))
	must(t, unix.Mkfifo(filepath.Join(uploads, "pipe"), 0600))
	x.retired(t)
	id := x.saves(t)
	if _, err := x.purge.check(t.Context(), x.s.ID, id); err == nil || !strings.Contains(err.Error(), "uploads/a/link") || !strings.Contains(err.Error(), "--waive-backup") {
		t.Fatal(err)
	}
	p, err := x.purge.check(t.Context(), x.s.ID, "waive")
	must(t, err)
	_, err = x.purge.confirm(t.Context(), x.s.ID, p.Token, approvePurge)
	must(t, err)
	x.has(t, x.dir, false)
	x.has(t, other, true)
}

func TestPurgeSwappedFolder(t *testing.T) {
	x := newGoneLab(t)
	x.retired(t)
	p, err := x.purge.check(t.Context(), x.s.ID, "waive")
	must(t, err)
	var swapped string
	x.purge.checkpoint = func(at string) error {
		if swapped != "" || !strings.HasPrefix(at, "before") || !strings.Contains(at, "remove held folder") {
			return nil
		}
		found := filepath.Join(x.host.sites, ".purge")
		must(t, filepath.WalkDir(found, func(name string, d os.DirEntry, err error) error {
			if err == nil && d.Name() == "storage+app" {
				swapped = name
			}
			return err
		}))
		return errors.Join(os.Rename(swapped, swapped+"-x"), os.Mkdir(swapped, 0700), os.WriteFile(filepath.Join(swapped, "other"), nil, 0600))
	}
	if _, err = x.purge.confirm(t.Context(), x.s.ID, p.Token, approvePurge); err == nil {
		t.Fatal("took another folder")
	}
	x.has(t, filepath.Join(swapped, "other"), true)
}

// Damaged files of a retired site stop every backup of the server, so the way
// out must be one that works.
func TestBackupOfDamagedRetiredSite(t *testing.T) {
	x := newGoneLab(t)
	x.retired(t)
	page := filepath.Join(x.tree(x.s.Active.Tree.Files), "app/public/index.php")
	must(t, os.Chmod(page, 0600))
	must(t, os.WriteFile(page, []byte("damaged"), 0600))
	way := "keelstead site purge " + x.s.ID + " --check --waive-backup"
	if _, err := x.Backup(t.Context(), "", "test"); err == nil || !strings.Contains(err.Error(), way) || strings.Contains(err.Error(), "same ZIP") {
		t.Fatal(err)
	}
	full := blamed(&backup.Blame{SiteID: x.s.ID, Err: backup.ErrSpace}, []site.Site{x.s}, 0)
	if !strings.HasPrefix(full.Error(), "the retired site "+x.s.Domain) || !strings.Contains(full.Error(), way) || !errors.Is(full, backup.ErrSpace) {
		t.Fatal(full)
	}
	p, err := x.purge.check(t.Context(), x.s.ID, "waive")
	must(t, err)
	_, err = x.purge.confirm(t.Context(), x.s.ID, p.Token, approvePurge)
	must(t, err)
	x.saves(t)
}

// What the server has for a site besides its folder: checks, their files and
// the tokens it asks package hosts with.
func TestPurgeForgetsOnlyTheSite(t *testing.T) {
	x := newCleanLab(t)
	purge := crashPurger(x.SiteManager)
	s := x.first
	x.change(t, "access-add", composerSecret("private.example.com", "me", registryToken))
	x.zipped(t, page("two", nil))
	// After the check, which writes down what it has used.
	x.sql(t, "INSERT INTO access_uses(access_id,site_id) SELECT id,? FROM access_secrets", s.ID)
	other := x.trees(t)
	other = slices.DeleteFunc(other, func(name string) bool { return name == s.Active.Tree.Files })
	must(t, x.Delete(t.Context(), x.domain, Confirmation(x.now())))
	db, err := sql.Open("sqlite", x.host.database())
	must(t, err)
	defer db.Close()
	for _, table := range []string{"prepared_files", "access_uses"} {
		var n int
		must(t, db.QueryRow("SELECT count(*) FROM "+table+" WHERE site_id=?", s.ID).Scan(&n))
		if n != 0 {
			t.Fatal(table, n)
		}
	}
	// Somebody's container still has the first files.
	x.docker.used = []engine.UsedFolder{{Path: filepath.Join(x.host.treeRoot(), s.Active.Tree.Files, "app"), Created: time.Now()}}
	p, err := purge.check(t.Context(), s.ID, "waive")
	must(t, err)
	_, err = purge.confirm(t.Context(), s.ID, p.Token, approvePurge)
	must(t, err)
	if names := x.trees(t); len(other) != 1 || !slices.Equal(names, []string{s.Active.Tree.Files}) {
		t.Fatal(names, other)
	}
	// Also when nothing names them for a long time.
	first := filepath.Join(x.host.treeRoot(), s.Active.Tree.Files)
	long := time.Now().Add(-2 * waitingTime)
	must(t, os.Chtimes(first, long, long))
	must(t, x.cleanFiles(t.Context()))
	if _, err = os.Lstat(first); err != nil {
		t.Fatal("a container had them:", err)
	}
	x.docker.used = nil
	must(t, x.cleanFiles(t.Context()))
	if names := x.trees(t); len(names) != 0 {
		t.Fatal(names)
	}
	checks, err := x.host.checks()
	must(t, err)
	if slices.ContainsFunc(checks, func(c checkFile) bool { return c.rec.View.Site == s.ID }) {
		t.Fatal("a check of a site that is gone")
	}
	if len(x.saved(t)) != 1 {
		t.Fatal("the token of the server went as well")
	}
}

// A staging copy goes and production stays, and then production goes while
// another site has only checked the same files.
func TestPurgeLeavesTheOthers(t *testing.T) {
	x := newDeployLab(t)
	purge := crashPurger(x.SiteManager)
	files := x.first.Active.Tree.Files
	x.staged(t)
	st := x.stageOnline(t, management.Selection{Digest: releaseDigest(x.now().Active)})
	if st.Active.Tree.Files != files {
		t.Fatal("not the same files")
	}
	put(t, x.keptPath(x.now(), site.Folder{Path: "storage"}), map[string]string{"photo": "of production"})
	put(t, x.keptPath(st, site.Folder{Path: "storage"}), map[string]string{"photo": "of staging"})
	other := x.other(t, "other.test")
	c := x.checked(t, other.now().ID, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, page("one", nil)))})
	if c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	gone := func(s site.Site, id string) {
		t.Helper()
		must(t, x.Delete(t.Context(), s.Domain, Confirmation(s)))
		p, err := purge.check(t.Context(), s.ID, id)
		must(t, err)
		_, err = purge.confirm(t.Context(), s.ID, p.Token, approvePurge)
		must(t, err)
		must(t, x.cleanVersions(t.Context()))
		must(t, x.cleanFiles(t.Context()))
		if _, err = os.Lstat(filepath.Join(x.host.sites, s.ApplicationID, s.ID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		_, err = tree.Verify(t.Context(), x.host.treeRoot(), files)
		must(t, err)
	}
	gone(x.stage(t), "waive")
	if got := read(t, filepath.Join(x.keptPath(x.now(), site.Folder{Path: "storage"}), "photo")); string(got) != "of production" {
		t.Fatalf("%q", got)
	}
	gone(x.now(), "waive")
	if got := x.wait(t, c.ID); got.State != "ready" {
		t.Fatalf("%+v", got)
	}
}

// A new server gets a retired site with all its data, and can delete it as well.
func TestRestoreAndPurgeRetiredSite(t *testing.T) {
	x := newGoneLab(t)
	x.with(t, "plain.test")
	x.retired(t)
	b, _, data := openBackup(t, x.SiteManager, x.key, "")
	target, run := restoreFixture(t, x.SiteManager, b.ID, data)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	dir := filepath.Join(target.host.sites, x.s.ApplicationID, x.s.ID)
	if string(read(t, filepath.Join(dir, "kept/storage+app/photos/a.jpg"))) != "photo" {
		t.Fatal("no data")
	}
	sameHollow(t, filepath.Join(dir, "kept/storage+app/photos/big"))
	_, err = tree.Verify(t.Context(), target.host.treeRoot(), x.s.Active.Tree.Files)
	must(t, err)
	q, err := agent.Open(filepath.Join(target.host.data, "queue.db"), read(t, target.host.key()), target) // As its agent does.
	must(t, err)
	must(t, q.Close())
	purge := crashPurger(target)
	must(t, os.MkdirAll(filepath.Join(purge.readers.etc, "systemd/system/timers.target.wants"), 0755))
	must(t, os.MkdirAll(filepath.Join(purge.readers.etc, "caddy"), 0755))
	must(t, os.WriteFile(filepath.Join(purge.readers.etc, "caddy/Caddyfile"), []byte("# unrelated\n"), 0644))
	if _, err = purge.check(t.Context(), x.s.ID, b.ID); err == nil {
		t.Fatal("took the backup of another server")
	}
	r, err := target.Backup(t.Context(), "", "test")
	must(t, err)
	p, err := purge.check(t.Context(), x.s.ID, r.ID)
	must(t, err)
	_, err = purge.confirm(t.Context(), x.s.ID, p.Token, approvePurge)
	must(t, err)
	x.has(t, dir, false)
	x.has(t, filepath.Join(target.host.treeRoot(), x.s.Active.Tree.Files), false)
	x.has(t, x.dir, true)
}
