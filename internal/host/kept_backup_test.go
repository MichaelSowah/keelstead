// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// put writes files into a kept folder as the site would.
func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		at := filepath.Join(dir, name)
		must(t, os.MkdirAll(filepath.Dir(at), 0755))
		must(t, os.WriteFile(at, []byte(text), 0600))
	}
	must(t, filepath.WalkDir(dir, func(name string, _ os.DirEntry, err error) error {
		return errors.Join(err, os.Lchown(name, siteUser, siteGroup))
	}))
}

func (h *filesLab) saveFolders(list ...inventory.SiteFolder) {
	h.t.Helper()
	must(h.t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		s, err := db.Site(h.domain)
		must(h.t, err)
		return db.SaveFolders(s, list)
	}))
}

func (h *filesLab) saved() (list []inventory.SiteFolder) {
	h.t.Helper()
	must(h.t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) (err error) {
		list, err = db.Folders(h.now().ID)
		return
	}))
	return
}

// contents reads every file in a folder, and checks who owns it.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	must(t, filepath.WalkDir(dir, func(name string, d os.DirEntry, err error) error {
		must(t, err)
		info, err := d.Info()
		must(t, err)
		if st := info.Sys().(*syscall.Stat_t); int(st.Uid) != siteUser || int(st.Gid) != siteGroup {
			t.Error("wrong owner", name, st.Uid, st.Gid)
		}
		if !d.IsDir() {
			got[strings.TrimPrefix(name, dir+"/")] = string(read(t, name))
		}
		return nil
	}))
	return got
}

func on(m SiteManager, h *filesLab, domain string) *filesLab {
	x := *h.setupHost
	x.SiteManager = m
	return &filesLab{&x, h.t, domain}
}

func TestRestoreKeptFolders(t *testing.T) {
	h := newFilesLab(t)
	one := commitOf(t, h.SiteManager, "one")
	s := h.deploy(one)
	kept := h.mount(s.Active, "/app/storage")
	put(t, kept, map[string]string{"app/photo.jpg": "of the site", "app/seed.txt": "changed by the site", "logs/app.log": "long", "framework/sessions/1": "secret"})
	must(t, os.Remove(filepath.Join(kept, "app/seed.txt")))
	must(t, os.Mkdir(filepath.Join(kept, "private"), 0700))
	must(t, os.Symlink("/etc/passwd", filepath.Join(kept, "app/link")))
	must(t, os.WriteFile(filepath.Join(kept, "app/run"), []byte("#!"), 0750))
	must(t, os.Chmod(filepath.Join(kept, "app/run"), 0750))
	storage := inventory.SiteFolder{Folder: site.Folder{Path: "storage", Kept: true}, LeaveOut: []string{"logs", "framework/sessions"}, Listed: true}
	cache := inventory.SiteFolder{Folder: site.Folder{Path: "bootstrap/cache"}, Listed: true}
	h.saveFolders(storage, cache)
	// A folder that left the list still has data of the site.
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error { return db.RecordKeptFolder(s.ID, "old/files") }))
	h.saveFolders(storage, cache)
	put(t, filepath.Join(filepath.Dir(kept), "old+files"), map[string]string{"left.txt": "still here"})
	// What an earlier version made is not in the backup.
	put(t, filepath.Join(filepath.Dir(kept), ".gone-x"), map[string]string{"x": "x"})

	r, m, data := openBackup(t, h.SiteManager, h.key, "")
	want := []KeptWarning{{h.domain, backup.KeptFolder{Path: "storage", Named: []backup.Named{{Path: "app/link", Reason: backup.NamedLink}}, Count: 1}}}
	if !reflect.DeepEqual(r.Kept, want) {
		t.Fatalf("%+v", r.Kept)
	}
	points, err := h.ManagementServerBackups(t.Context())
	must(t, err)
	if got := points.Items[0].Kept; !reflect.DeepEqual(got, []management.KeptWarning{{Site: h.domain, Folder: "storage", Count: 1, NotSaved: 1, Files: []management.KeptFile{{Path: "app/link", Reason: "link", Text: "not saved: a link"}}}}) {
		t.Fatalf("%+v", got)
	}
	for _, e := range m.Entries {
		if strings.Contains(e.Name, "gone") || strings.Contains(e.Name, "sessions") || strings.Contains(e.Name, "logs") {
			t.Error("saved", e.Name)
		}
	}

	target, run := restoreFixture(t, h.SiteManager, r.ID, data)
	plan, err := run("")
	must(t, err)
	if entries, err := os.ReadDir(target.host.sites); err == nil && len(entries) > 0 || !reflect.DeepEqual(plan.Kept, want) {
		t.Fatal("the preview changed the server", plan.Kept)
	}
	h.docker.creates = 0
	plan, err = run(plan.Confirmation)
	must(t, err)
	back := on(target, h, h.domain)
	now := back.now()
	if now.Stopped || len(plan.NotStarted) != 0 || h.docker.creates != 1 {
		t.Fatal(now.Stopped, plan.NotStarted)
	}
	place := back.mount(now.Active, "/app/storage")
	files := map[string]string{"app/photo.jpg": "of the site", "app/run": "#!"}
	if !strings.HasPrefix(place, target.host.sites) || !reflect.DeepEqual(contents(t, place), files) {
		t.Fatal(place, contents(t, place))
	}
	for name, mode := range map[string]os.FileMode{"": 0700, "private": 0700, "app/run": 0750, "app/photo.jpg": 0600} {
		if info, err := os.Stat(filepath.Join(place, name)); err != nil || info.Mode().Perm() != mode {
			t.Error(name, info.Mode(), err)
		}
	}
	// Folders of the project come back empty, also those that were left out.
	if _, err = os.Stat(filepath.Join(place, "framework/views/one")); err != nil {
		t.Error(err)
	}
	if got := contents(t, filepath.Join(filepath.Dir(place), "old+files")); got["left.txt"] != "still here" {
		t.Fatal(got)
	}
	if got := back.saved(); !reflect.DeepEqual(got, h.saved()) || len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	// The next version keeps the data too.
	next := back.deploy(commitOf(t, target, "two"))
	if got := contents(t, back.mount(next.Active, "/app/storage")); !reflect.DeepEqual(got, files) {
		t.Fatal(got)
	}
}

func TestRestoreOneSiteWithKeptFolders(t *testing.T) {
	h := newFilesLab(t)
	r := commitOf(t, h.SiteManager, "one")
	s := h.deploy(r)
	put(t, h.mount(s.Active, "/app/storage"), map[string]string{"app/photo.jpg": "of the site", "logs/app.log": "long"})
	storage := inventory.SiteFolder{Folder: site.Folder{Path: "storage", Kept: true}, LeaveOut: []string{"logs"}, Listed: true}
	// The next version gets another list. That is saved for the copy too.
	h.saveFolders(storage, inventory.SiteFolder{Folder: site.Folder{Path: "public/build", Kept: true}, Listed: true})
	set := site.CommandSet{Files: []site.Command{{Text: "php artisan config:cache", Limit: 5}}}
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		_, err := db.SaveCommands(s, site.CommandSet{Files: []site.Command{{Text: "php artisan old", Limit: 5}}}, 0)
		if err == nil {
			_, err = db.SaveCommands(s, set, 1)
		}
		return err
	}))
	b, _, data := openBackup(t, h.SiteManager, h.key, h.domain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	restore := func(to SiteManager, ctx context.Context, name, confirm string) (ImportPlan, error) {
		return to.RestoreSite(ctx, b.ID, path, name, confirm, bytes.NewReader(read(t, h.host.key())))
	}
	target := newFilesLab(t)
	before := read(t, target.host.database())
	plan, err := restore(target.SiteManager, t.Context(), "copy.test", "")
	must(t, err)
	if !bytes.Equal(before, read(t, target.host.database())) {
		t.Fatal("the preview changed the inventory")
	}
	_, err = restore(target.SiteManager, t.Context(), "copy.test", plan.Confirmation)
	must(t, err)
	back := on(target.SiteManager, target, "copy.test")
	now := back.now()
	files := map[string]string{"app/photo.jpg": "of the site", "app/seed.txt": "sent with one"}
	if got := contents(t, back.mount(now.Active, "/app/storage")); now.Active.Tree.Files != r.Tree.Files || !reflect.DeepEqual(got, files) {
		t.Fatal(got)
	}
	if got := back.saved(); !reflect.DeepEqual(got, h.saved()) {
		t.Fatalf("%+v, expected %+v", got, h.saved())
	}
	must(t, target.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		// Somebody has to look at the commands before they run here.
		if c, err := db.Commands(now.ID); err != nil || c.Approved || !slices.Equal(c.Files, set.Files) {
			t.Fatalf("%+v %v", c, err)
		}
		return nil
	}))
	next := back.deploy(commitOf(t, target.SiteManager, "two"))
	if got := contents(t, back.mount(next.Active, "/app/storage")); !reflect.DeepEqual(got, files) {
		t.Fatal(got)
	}

	// The same for a site that stays without a version.
	must(t, h.Lifecycle(t.Context(), h.domain, "stop", h.now().Revision))
	b, _, data = openBackup(t, h.SiteManager, h.key, h.domain)
	must(t, os.WriteFile(path, data, 0600))
	plan, err = restore(target.SiteManager, t.Context(), "second.test", "")
	must(t, err)
	_, err = restore(target.SiteManager, t.Context(), "second.test", plan.Confirmation)
	must(t, err)
	back = on(target.SiteManager, target, "second.test")
	next = back.deploy(commitOf(t, target.SiteManager, "three"))
	if got := contents(t, back.mount(next.Active, "/app/storage")); !reflect.DeepEqual(got, files) {
		t.Fatal("the first version replaced the data", got)
	}

	// An older inventory cannot hold any of it.
	older := setupHostLab(t, 32)
	if _, err = restore(older.SiteManager, t.Context(), "copy.test", ""); !errors.Is(err, site.FilesUpgrade) {
		t.Fatal(err)
	}
}

// A site can have data in a kept folder and run a finished image, which never
// uses it.
func TestRestoreImageWithKeptFolder(t *testing.T) {
	h := newFilesLab(t)
	plain := h.with(t, "plain.test")
	s, err := h.recorded(plain)
	must(t, err)
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		return db.RecordKeptFolder(s.ID, "storage")
	}))
	_, err = h.host.siteStore(s, keptFolders)
	must(t, err)
	dir := h.keptPath(s, site.Folder{Path: "storage"})
	put(t, dir, map[string]string{"a": "b"})
	b, _, data := openBackup(t, h.SiteManager, h.key, "")
	target, run := restoreFixture(t, h.SiteManager, b.ID, data)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	if back, err := target.recorded(plain); err != nil || back.Stopped || contents(t, target.keptPath(back, site.Folder{Path: "storage"}))["a"] != "b" {
		t.Fatal(back.Stopped, err)
	}
}

// Files that were only tried do not make a site one from files.
func TestMixedSitesInBackups(t *testing.T) {
	h := newFilesLab(t)
	_, err := h.Create(site.Spec{Domain: "tried.test", Type: "php", Health: "/", Port: 8080})
	must(t, err)
	must(t, h.Authorize("tried.test", stageRepo))
	tried := on(h.SiteManager, h, "tried.test")
	c, err := tried.launch(commitOf(t, h.SiteManager, "one"))
	must(t, err)
	must(t, h.Discard(tried.domain, c.ID))
	c, err = h.Launch(t.Context(), tried.domain, stageRepo+"@sha256:"+strings.Repeat("e", 64), 0)
	must(t, err)
	must(t, h.Activate(t.Context(), tried.domain, c.ID, "local", 0))
	h.with(t, "plain.test")
	h.deploy(commitOf(t, h.SiteManager, "one"))
	for _, name := range []string{tried.domain, "plain.test", h.domain} {
		_, m, _ := openBackup(t, h.SiteManager, h.key, name)
		if e := m.Environments[0]; (len(e.Kept) == 1) != (name == h.domain) || (e.Files != "") != (name == h.domain) {
			t.Error(name, e.Kept, e.Files)
		}
	}
	r, _, data := openBackup(t, h.SiteManager, h.key, "")
	target, run := restoreFixture(t, h.SiteManager, r.ID, data)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	for _, name := range []string{tried.domain, "plain.test", h.domain} {
		if s, err := target.recorded(name); err != nil || s.Stopped || s.Active.ContainerID == "" {
			t.Error(name, s.Stopped, err)
		}
	}
	now := tried.now()
	must(t, h.Delete(t.Context(), tried.domain, Confirmation(now)))
}

// Without the data of a site nothing pretends to be its backup.
func TestBackupOfMissingKeptFolder(t *testing.T) {
	h := newFilesLab(t)
	h.with(t, "plain.test")
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	kept := h.mount(s.Active, "/app/storage")
	refused := func(want string) {
		t.Helper()
		_, err := h.Backup(t.Context(), h.domain, "test")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(err)
		}
		_, err = h.Backup(t.Context(), "", "test")
		var partial *PartialBackup
		if err == nil || !strings.Contains(err.Error(), h.domain+": the kept folder storage") || !errors.As(err, &partial) || len(partial.Saved) != 1 {
			t.Fatal(err)
		}
	}
	must(t, os.Rename(kept, kept+"-x"))
	refused("missing at " + kept)
	must(t, os.Symlink(kept+"-x", kept))
	refused("unexpected owner or type")
}

func TestKeptFoldersNeedRoom(t *testing.T) {
	h := newFilesLab(t)
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	put(t, h.mount(s.Active, "/app/storage"), map[string]string{"app/big": strings.Repeat("x", 4<<20), "logs/big": strings.Repeat("x", 4<<20)})
	h.saveFolders(inventory.SiteFolder{Folder: site.Folder{Path: "storage", Kept: true}, LeaveOut: []string{"logs"}, Listed: true})
	with := func(room int64) context.Context {
		return backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
			return backup.Capacity{Device: 1, Total: 10 << 30, Available: uint64(1<<30 + room)}, nil
		})
	}
	// The file is copied twice, and what is left out not at all.
	if _, err := h.Backup(with(9500<<10), h.domain, "test"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadDir(h.host.backups())
	must(t, err)
	if _, err := h.Backup(with(8<<20), h.domain, "test"); !errors.Is(err, backup.ErrSpace) {
		t.Fatal(err)
	}
	if after, err := os.ReadDir(h.host.backups()); err != nil || len(after) != len(before) {
		t.Fatal("wrote something", after, err)
	}
	b, _, data := openBackup(t, h.SiteManager, h.key, "")
	target, _ := newServer(t)
	target, _ = target.withRestore(t, h.SiteManager, b.ID, data)
	path := filepath.Join(t.TempDir(), "restore.tar")
	must(t, os.WriteFile(path, data, 0600))
	pristine := read(t, target.host.database())
	restore := func(room int64) error {
		_, err := target.Restore(with(room), b.ID, path, "", bytes.NewReader(read(t, h.host.key())))
		return err
	}
	// The archive is copied, and unpacked beside the copy.
	must(t, restore(2*int64(len(data))))
	if err = restore(2*int64(len(data)) - 1); !errors.Is(err, backup.ErrSpace) {
		t.Fatal(err)
	}
	// Between unpacking and copying other programs can fill the disk.
	entries := []backup.Entry{{Name: backup.KeptMember(s.ID, "storage"), Directory: true}, {Name: backup.KeptMember(s.ID, "storage") + "/a", Size: 1 << 20}}
	must(t, h.host.treesFit(with(1<<20+2*fileCost), "", nil, entries))
	var full *archive.Refusal
	if err = h.host.treesFit(with(1<<20+2*fileCost-1), "", nil, entries); !errors.As(err, &full) {
		t.Fatal(err)
	}
	if err = copyKept(with(1<<20), t.TempDir(), filepath.Join(t.TempDir(), "x"), backup.KeptMember(s.ID, "storage"), entries); !errors.Is(err, backup.ErrSpace) {
		t.Fatal(err)
	}
	if !bytes.Equal(pristine, read(t, target.host.database())) {
		t.Fatal("changed the server")
	}
}

// Stopped or refused, a restored folder is there completely or not at all.
func TestRestoreKeptFolderIsWhole(t *testing.T) {
	h := newFilesLab(t)
	s := h.now()
	tmp := t.TempDir()
	member := backup.KeptMember("source", "storage")
	put(t, filepath.Join(tmp, member), map[string]string{"a": "b", "sub/c": "d"})
	entries := []backup.Entry{{Name: member, Directory: true, Mode: 0700}, {Name: member + "/a", Size: 1, Mode: 0600}, {Name: member + "/sub", Directory: true, Mode: 0500}, {Name: member + "/sub/c", Size: 1, Mode: 0400}, {Name: member + "x", Directory: true}}
	list := []backup.KeptFolder{{Path: "storage"}}
	dir := h.keptPath(s, site.Folder{Path: "storage"})
	there := func() (names []string) {
		all, err := os.ReadDir(filepath.Dir(dir))
		must(t, err)
		for _, e := range all {
			if !strings.HasPrefix(e.Name(), away) {
				names = append(names, e.Name())
			}
		}
		return
	}
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if err := h.host.restoreKept(stopped, tmp, s, "source", list, entries); !errors.Is(err, context.Canceled) || len(there()) != 0 {
		t.Fatal(err, there())
	}
	if err := h.host.restoreKept(t.Context(), tmp, s, "source", list, append(entries, backup.Entry{Name: member + "/none"})); err == nil || len(there()) != 0 {
		t.Fatal(err, there())
	}
	flush := flushFolder
	flushFolder = func(*os.File) error { return syscall.EIO }
	err := h.host.restoreKept(t.Context(), tmp, s, "source", list, entries)
	flushFolder = flush
	if !errors.Is(err, syscall.EIO) || len(there()) != 0 {
		t.Fatal(err, there())
	}
	must(t, h.host.restoreKept(t.Context(), tmp, s, "source", list, entries))
	if got := contents(t, dir); !reflect.DeepEqual(got, map[string]string{"a": "b", "sub/c": "d"}) || !slices.Equal(there(), []string{"storage"}) {
		t.Fatal(got, there())
	}
	// It never replaces a folder that is there.
	put(t, dir, map[string]string{"a": "newer"})
	if err := h.host.restoreKept(t.Context(), tmp, s, "source", list, entries); err == nil || string(read(t, filepath.Join(dir, "a"))) != "newer" {
		t.Fatal(err)
	}
	all, err := os.ReadDir(filepath.Dir(dir))
	must(t, err)
	for _, e := range all { // For the clean-up of the test.
		_ = os.Chmod(filepath.Join(filepath.Dir(dir), e.Name(), "sub"), 0700)
	}
}

func TestKeptFoldersMatchTheInventory(t *testing.T) {
	h := newFilesLab(t)
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		must(t, checkKept(db, s.ID, []backup.KeptFolder{{Path: "storage", Count: 3}}))
		for _, list := range [][]backup.KeptFolder{nil, {{Path: "other"}}, {{Path: "storage"}, {Path: "other"}}} {
			if checkKept(db, s.ID, list) == nil {
				t.Error("accepted", list)
			}
		}
		return nil
	}))
}

// A restore that fails or is killed leaves no data behind that nobody finds.
func TestUnfinishedRestoreOfOneSite(t *testing.T) {
	h := newFilesLab(t)
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	put(t, h.mount(s.Active, "/app/storage"), map[string]string{"app/photo.jpg": "of the site"})
	h.saveFolders(inventory.SiteFolder{Folder: site.Folder{Path: "public/media", Kept: true}, Listed: true})
	b, m, data := openBackup(t, h.SiteManager, h.key, h.domain)
	if len(m.Environments[0].Kept) != 1 {
		t.Fatal(m.Environments[0].Kept)
	}
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	target := newFilesLab(t)
	restore := func(confirm string) (ImportPlan, error) {
		return target.RestoreSite(t.Context(), b.ID, path, "copy.test", confirm, bytes.NewReader(read(t, h.host.key())))
	}
	plan, err := restore("")
	must(t, err)
	names := func(dir string) (list []string) {
		entries, err := os.ReadDir(dir)
		if !errors.Is(err, os.ErrNotExist) {
			must(t, err)
		}
		for _, e := range entries {
			list = append(list, e.Name())
		}
		return
	}
	before := names(target.host.sites)
	// The data is in place, but the inventory never gets the site.
	flush := flushFolder
	stop, cancel := context.WithCancel(t.Context())
	defer cancel()
	flushFolder = func(f *os.File) error { defer cancel(); return flush(f) }
	_, err = target.RestoreSite(stop, b.ID, path, "copy.test", plan.Confirmation, bytes.NewReader(read(t, h.host.key())))
	flushFolder = flush
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	left := names(target.host.sites)
	if len(left) != len(before)+1 || !slices.ContainsFunc(left, func(n string) bool { return strings.HasPrefix(n, away) }) {
		t.Fatal(left)
	}
	must(t, target.host.removeAway(t.Context(), time.Minute))
	if left = names(target.host.sites); !slices.Equal(left, before) {
		t.Fatal(left)
	}
	// After a kill the next clean-up does the same.
	killed := func(id string) string {
		tmp, err := os.MkdirTemp(target.host.data, importPrefix)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(tmp, importedSite), []byte(id), 0600))
		return tmp
	}
	lost, own := uuid.NewString(), target.now()
	put(t, filepath.Join(target.host.sites, lost, lost, keptFolders, ".new-x"), map[string]string{"photo.jpg": "half"})
	put(t, filepath.Join(target.host.sites, own.ApplicationID, own.ID, keptFolders, "storage"), map[string]string{"photo.jpg": "own"})
	outside := filepath.Join(target.host.sites, "../../outside")
	must(t, os.Mkdir(outside, 0700))
	tmp := []string{killed(lost), killed(own.ID), killed("../../outside"), killed("")}
	must(t, target.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
		return target.sweepLeft(t.Context(), db, h, ticketScope{})
	}))
	for _, dir := range append(tmp, filepath.Join(target.host.sites, lost)) {
		if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Error("left", dir, err)
		}
	}
	if _, err = os.Lstat(outside); err != nil {
		t.Fatal("took a folder away that is not of a site", err)
	}
	if got := read(t, filepath.Join(target.host.sites, own.ApplicationID, own.ID, keptFolders, "storage", "photo.jpg")); string(got) != "own" {
		t.Fatal(string(got))
	}
	_, err = restore(plan.Confirmation)
	must(t, err)
	if got := contents(t, on(target.SiteManager, target, "copy.test").mount(on(target.SiteManager, target, "copy.test").now().Active, "/app/storage")); got["app/photo.jpg"] != "of the site" {
		t.Fatal(got)
	}
}

// A change of the site waits until its data is copied, and the next site is
// copied while that runs.
func TestBackupNamesItsStep(t *testing.T) {
	h := newFilesLab(t)
	h.deploy(commitOf(t, h.SiteManager, "one"))
	var steps []string
	_, err := h.Backup(agent.WithProgress(t.Context(), func(s string) { steps = append(steps, s) }), h.domain, "test")
	must(t, err)
	if !slices.Contains(steps, "copying storage of "+h.domain) {
		t.Fatal(steps)
	}
	if _, _, err = tree.Trees(h.host.treeRoot()); err != nil {
		t.Fatal(err)
	}
}
