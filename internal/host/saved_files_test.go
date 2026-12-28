// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// cacheOnly has no folder whose data a backup would miss.
var cacheOnly = []site.Folder{{Path: "bootstrap/cache"}}

// other is the same lab for another site on the same server.
func (h *filesLab) other(t *testing.T, domain string) *filesLab {
	t.Helper()
	_, err := h.Create(site.Spec{Domain: domain, Type: "php", Health: "/", Port: 8080})
	must(t, err)
	must(t, h.Authorize(domain, stageRepo))
	return &filesLab{h.setupHost, t, domain}
}

func savedFiles(m backup.Manifest) (names []string) {
	for _, e := range m.Entries {
		if name, ok := strings.CutPrefix(e.Name, "files/"); ok {
			names = append(names, name)
		}
	}
	return names
}

func TestRestoreFilesOnNewServer(t *testing.T) {
	h := newFilesLab(t)
	h.with(t, "plain.test")
	old, now := commitOf(t, h.SiteManager, "one", cacheOnly...), commitOf(t, h.SiteManager, "two", cacheOnly...)
	old.Image = stageRepo + "@sha256:" + strings.Repeat("d", 64)
	h.deploy(old)
	s := h.deploy(now)
	second := h.other(t, "second.test")
	second.deploy(now)
	// A site that never had a version has no files either.
	h.other(t, "empty.test")

	r, m, data := openBackup(t, h.SiteManager, h.key, "")
	if len(r.WithoutFiles) != 0 || !slices.Equal(savedFiles(m), []string{now.Tree.Files}) {
		t.Fatal(r.WithoutFiles, savedFiles(m))
	}
	for _, env := range m.Environments {
		if env.Files != env.Site.Active.Tree.Files || env.WithoutFiles {
			t.Error(env.Site.Domain, env.Files, env.WithoutFiles)
		}
	}

	target, run := restoreFixture(t, h.SiteManager, r.ID, data)
	target.tools.packages.install = func(context.Context, *tree.Draft, packageRequest, func(string)) (packageReport, error) {
		t.Error("ran Composer")
		return packageReport{}, errors.New("no packages")
	}
	plan, err := run("")
	must(t, err)
	if _, err = os.Lstat(target.host.treeRoot()); !errors.Is(err, os.ErrNotExist) || len(plan.WithoutFiles) != 0 {
		t.Fatal("the preview changed the server", err, plan.WithoutFiles)
	}
	h.docker.creates, h.docker.pulls = 0, 0
	plan, err = run(plan.Confirmation)
	must(t, err)
	if len(plan.NotStarted) != 0 || h.docker.creates != 3 {
		t.Fatal(plan.NotStarted, h.docker.creates)
	}
	if h.docker.pulls != 2 { // The one of plain.test, and one for both others.
		t.Fatal("needs an image of a version that is not in the backup", h.docker.pulls)
	}
	if list, err := tree.Verify(t.Context(), target.host.treeRoot(), now.Tree.Files); err != nil || !list.Installed {
		t.Fatal(list, err)
	}
	for _, name := range []string{h.domain, second.domain} {
		back, err := target.recorded(name)
		must(t, err)
		if back.Stopped || back.Active.Tree.Files != now.Tree.Files || back.Active.Tree.Key == "" || back.Active.Tree.Contents == s.Active.Tree.Contents {
			t.Fatal(name, back.Active)
		}
		here := &filesLab{h.setupHost, t, name}
		for _, place := range []string{"/app", "/app/bootstrap/cache"} {
			dir := here.mount(back.Active, place)
			if !strings.HasPrefix(dir, filepath.Dir(target.host.sites)) {
				t.Error("a folder of another server", dir)
			}
			if _, err := os.Stat(dir); err != nil {
				t.Error(err)
			}
		}
	}
	// The files of the version before are not there.
	if err = target.Rollback(t.Context(), h.domain, 2); !errors.Is(err, site.FilesMissing) {
		t.Fatal("rolled back to files that no backup has", err)
	}
	if back, err := target.recorded(h.domain); err != nil || back.Revision != 2 || back.Stopped {
		t.Fatal(back, err)
	}
}

// The site with a mistake of its own stays stopped, with the reason. The others
// start.
func TestRestoreLeavesOneSiteStopped(t *testing.T) {
	h := newFilesLab(t)
	r := commitOf(t, h.SiteManager, "one", cacheOnly...)
	r.Tree.Commands = site.EncodeCommands([]site.Command{{Text: "php artisan optimize", Limit: 5}})
	h.deploy(r)
	good := h.other(t, "good.test")
	good.deploy(commitOf(t, h.SiteManager, "two", cacheOnly...))
	b, _, data := openBackup(t, h.SiteManager, h.key, "")
	target, _ := newServer(t)
	h.docker.deploy.inside = func(*labRun) engine.CommandResult { return ended(1) }
	target, run := target.withRestore(t, h.SiteManager, b.ID, data)
	plan, err := run("")
	must(t, err)
	plan, err = run(plan.Confirmation)
	must(t, err)
	if len(plan.NotStarted) != 1 || plan.NotStarted[0].Domain != h.domain || !strings.Contains(plan.NotStarted[0].Reason, site.FilesCommand.Error()) {
		t.Fatal(plan.NotStarted)
	}
	if back, err := target.recorded(h.domain); err != nil || !back.Stopped {
		t.Fatal(back, err)
	}
	if back, err := target.recorded(good.domain); err != nil || back.Stopped {
		t.Fatal(back, err)
	}
	if _, err = tree.Verify(t.Context(), target.host.treeRoot(), r.Tree.Files); err != nil {
		t.Fatal("its files are not there", err)
	}
}

// A site can have data in a kept folder and run a finished image, which never
// uses it. The restore says that the data is missing, and starts the site.
func TestRestoreImageWithKeptFolder(t *testing.T) {
	h := newFilesLab(t)
	plain := h.with(t, "plain.test")
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		s, err := db.Site(plain)
		must(t, err)
		return db.RecordKeptFolder(s.ID, "storage")
	}))
	b, _, data := openBackup(t, h.SiteManager, h.key, "")
	target, run := restoreFixture(t, h.SiteManager, b.ID, data)
	plan, err := run("")
	must(t, err)
	plan, err = run(plan.Confirmation)
	must(t, err)
	if back, err := target.recorded(plain); err != nil || back.Stopped || !slices.Equal(plan.WithoutFiles, []string{plain}) {
		t.Fatal(back.Stopped, plan.WithoutFiles, err)
	}
}

// Whoever stops a restore stops all of it.
func TestRestoreStoppedInACommand(t *testing.T) {
	h := newFilesLab(t)
	r := commitOf(t, h.SiteManager, "one", cacheOnly...)
	r.Tree.Commands = site.EncodeCommands([]site.Command{{Text: "php artisan optimize", Limit: 5}})
	h.deploy(r)
	b, _, data := openBackup(t, h.SiteManager, h.key, "")
	target, _ := newServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	h.docker.deploy.inside = func(*labRun) engine.CommandResult { cancel(); return ended(1) }
	target, run := target.withRestore(t, h.SiteManager, b.ID, data)
	plan, err := run("")
	must(t, err)
	path := filepath.Join(t.TempDir(), "restore.tar")
	must(t, os.WriteFile(path, data, 0600))
	if plan, err = target.Restore(ctx, b.ID, path, plan.Confirmation, bytes.NewReader(read(t, h.host.key()))); !errors.Is(err, context.Canceled) || len(plan.NotStarted) != 0 {
		t.Fatal(plan.NotStarted, err)
	}
	if _, err = target.recorded(h.domain); err == nil {
		t.Fatal("restored in spite of that")
	}
}

// Many small files need more than their content. Files that are there need nothing.
func TestTreesFit(t *testing.T) {
	h := newFilesLab(t)
	r := commitOf(t, h.SiteManager, "one", cacheOnly...)
	list, err := tree.Read(h.host.treeRoot(), r.Tree.Files)
	must(t, err)
	tmp := t.TempDir()
	must(t, os.Mkdir(filepath.Join(tmp, "files"), 0700))
	f, err := os.Create(backup.FilesPath(tmp, r.Tree.Files))
	must(t, err)
	defer f.Close()
	must(t, tree.Save(t.Context(), h.host.treeRoot(), r.Tree.Files, f))
	fits := func(m SiteManager, room int64) error {
		ctx := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
			return backup.Capacity{Device: 1, Total: 10 << 30, Available: uint64(1<<30 + room)}, nil
		})
		return m.host.treesFit(ctx, tmp, map[string]backup.Environment{"a": {Files: r.Tree.Files}, "b": {Files: r.Tree.Files}, "c": {}})
	}
	need := list.Bytes + int64(len(list.Entries))*fileCost
	other := newFilesLab(t).SiteManager
	must(t, fits(other, need))
	if err = fits(other, need-1); err == nil {
		t.Fatal("no room for the entries")
	}
	must(t, fits(h.SiteManager, -1<<20))
}

func TestBackupOfDamagedFiles(t *testing.T) {
	h := newFilesLab(t)
	h.with(t, "plain.test")
	s := h.deploy(commitOf(t, h.SiteManager, "one", cacheOnly...))
	app, err := tree.Dir(h.host.treeRoot(), s.Active.Tree.Files)
	must(t, err)
	page := filepath.Join(app, "public/index.php")
	must(t, os.Chmod(page, 0600))
	must(t, os.WriteFile(page, []byte("bad"), 0600))
	must(t, os.Chmod(page, 0444))
	check := func(want string) {
		t.Helper()
		_, err := h.Backup(t.Context(), "", "test")
		var partial *PartialBackup
		if err == nil || !strings.Contains(err.Error(), h.domain) || !strings.Contains(err.Error(), want) || !errors.As(err, &partial) || len(partial.Saved) != 1 {
			t.Fatal(err)
		}
	}
	check("the files of its version")
	must(t, os.RemoveAll(filepath.Dir(app)))
	check("the files of its version")
}

func TestBackupNeedsRoomForFiles(t *testing.T) {
	h := newFilesLab(t)
	big := strings.Repeat("0123456789abcdef", 1<<19) // 8 MiB
	h.deploy(commitOf(t, h.SiteManager, big[:100], cacheOnly...))
	free := uint64(1<<30 + 6<<20)
	ctx := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
		return backup.Capacity{Device: 1, Total: 10 << 30, Available: free}, nil
	})
	if _, err := h.Backup(ctx, "", "test"); err != nil {
		t.Fatal(err)
	}
	d, err := tree.Begin(h.host.treeRoot())
	must(t, err)
	must(t, d.File("public/index.php", false, int64(len(big)), strings.NewReader(big)))
	must(t, d.Folder("bootstrap/cache"))
	name, err := d.Publish(t.Context())
	must(t, err)
	r := h.now().Active.Release()
	r.Tree.Files = name
	h.deploy(r)
	before, err := os.ReadDir(h.host.backups())
	must(t, err)
	if _, err = h.Backup(ctx, "", "test"); !errors.Is(err, backup.ErrSpace) {
		t.Fatal(err)
	}
	if after, err := os.ReadDir(h.host.backups()); err != nil || len(after) != len(before) {
		t.Fatal("wrote something", after, err)
	}

	// The same for a restore.
	b, _, data := openBackup(t, h.SiteManager, h.key, "")
	target, _ := newServer(t)
	target, _ = target.withRestore(t, h.SiteManager, b.ID, data)
	path := filepath.Join(t.TempDir(), "restore.tar")
	must(t, os.WriteFile(path, data, 0600))
	pristine := read(t, target.host.database())
	_, err = target.Restore(ctx, b.ID, path, "", bytes.NewReader(read(t, h.host.key())))
	var full *archive.Refusal
	if !errors.As(err, &full) || full.Code != archive.DiskFull || !bytes.Equal(pristine, read(t, target.host.database())) {
		t.Fatal(err)
	}
}

// The clean-up leaves what a backup reads and what a restore has just written.
func TestCleanupKeepsHeldFiles(t *testing.T) {
	h := newFilesLab(t)
	name := commitOf(t, h.SiteManager, "one").Tree.Files
	dir := filepath.Join(h.host.treeRoot(), name)
	var stream bytes.Buffer
	must(t, tree.Save(t.Context(), h.host.treeRoot(), name, &stream))
	tmp := t.TempDir()
	must(t, os.Mkdir(filepath.Join(tmp, "files"), 0700))
	must(t, os.WriteFile(backup.FilesPath(tmp, name), stream.Bytes(), 0600))
	release, err := h.host.loadTree(t.Context(), tmp, name)
	must(t, err)
	// Files that were there already can be old enough to go.
	past := time.Now().Add(-2 * waitingTime)
	must(t, os.Chtimes(dir, past, past))
	must(t, h.cleanFiles(t.Context()))
	if _, err = tree.Verify(t.Context(), h.host.treeRoot(), name); err != nil {
		t.Fatal("removed", err)
	}
	release()
	must(t, h.cleanFiles(t.Context()))
	if _, err = os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("nobody needs them, but they stay", err)
	}
}

// Another commit goes online, and the clean-up runs, while a backup copies.
func TestBackupDuringDeployment(t *testing.T) {
	h := newFilesLab(t)
	one, two := commitOf(t, h.SiteManager, "one", cacheOnly...), commitOf(t, h.SiteManager, "two", cacheOnly...)
	h.deploy(one)
	last := h.other(t, "z-last.test")
	last.deploy(two)
	var switched chan error
	ctx := agent.WithProgress(t.Context(), func(step string) {
		switch step {
		case "copying the files of " + h.domain:
			switched = make(chan error, 1)
			go func() {
				next, err := h.launch(two)
				if err == nil {
					err = h.Activate(context.Background(), h.domain, next.ID, "local", 1)
				}
				switched <- err
			}()
			must(t, h.cleanFiles(t.Context()))
		case "copying the files of " + last.domain:
			// The first site is saved, so its new version does not wait longer.
			must(t, <-switched)
			must(t, h.cleanFiles(t.Context()))
		}
	})
	r, err := h.Backup(ctx, "", "test")
	must(t, err)
	if switched == nil || h.now().Active.Tree.Files != two.Tree.Files {
		t.Fatal("no other version", h.now().Active)
	}
	m, _ := readBackup(t, h.SiteManager, h.key, r)
	for _, env := range m.Environments {
		want := one.Tree.Files
		if env.Site.Domain == last.domain {
			want = two.Tree.Files
		}
		if env.Files != want {
			t.Error(env.Site.Domain, env.Files)
		}
	}
	if len(savedFiles(m)) != 2 {
		t.Fatal(savedFiles(m))
	}
}

func TestRestoreOneSiteFromFiles(t *testing.T) {
	h := newFilesLab(t)
	release := commitOf(t, h.SiteManager, "one", cacheOnly...)
	h.deploy(release)
	h.tools.partial = true
	zip, _, unnamed := openBackup(t, h.SiteManager, h.key, h.domain)
	h.tools.partial = false
	source := site.Source{Repository: "acme/shop", Branch: "main", Folder: "app"}
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		s, err := db.Site(h.domain)
		must(t, err)
		return db.SaveSource(s, source, site.Source{})
	}))
	// Alone it is still refused, until its kept folders are saved too.
	if _, err := h.Backup(t.Context(), h.domain, "test"); !errors.Is(err, site.FilesUnsaved) {
		t.Fatal(err)
	}
	h.tools.partial = true
	r, m, data := openBackup(t, h.SiteManager, h.key, h.domain)
	if !slices.Equal(savedFiles(m), []string{release.Tree.Files}) || m.Environments[0].WithoutFiles {
		t.Fatal(savedFiles(m), m.Environments[0].WithoutFiles)
	}
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	restore := func(to SiteManager, ctx context.Context, id, path, confirm string) (ImportPlan, error) {
		return to.RestoreSite(ctx, id, path, "copy.test", confirm, bytes.NewReader(read(t, h.host.key())))
	}
	older := setupHostLab(t, 32)
	if _, err := restore(older.SiteManager, t.Context(), r.ID, path, ""); !errors.Is(err, site.FilesUpgrade) {
		t.Fatal("restored files into an older inventory", err)
	}
	sent := filepath.Join(t.TempDir(), "zip.tar") // A site without a repository.
	must(t, os.WriteFile(sent, unnamed, 0600))
	if _, err := restore(older.SiteManager, t.Context(), zip.ID, sent, ""); !errors.Is(err, agent.Refusal(site.FilesUpgrade)) {
		t.Fatal("restored files into an older inventory", err)
	}
	target := newFilesLab(t)
	before := read(t, target.host.database())
	full := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
		return backup.Capacity{Device: 1, Total: 10 << 30, Available: 1 << 30}, nil
	})
	if _, err := restore(target.SiteManager, full, r.ID, path, ""); err == nil {
		t.Fatal("restored on a full disk")
	}
	plan, err := restore(target.SiteManager, t.Context(), r.ID, path, "")
	must(t, err)
	if trees, _, err := tree.Trees(target.host.treeRoot()); err != nil || len(trees) != 0 || !bytes.Equal(before, read(t, target.host.database())) {
		t.Fatal("the preview changed the server", trees, err)
	}
	_, err = restore(target.SiteManager, t.Context(), r.ID, path, plan.Confirmation)
	must(t, err)
	back, err := target.recorded("copy.test")
	must(t, err)
	if back.Active.Tree.Files != release.Tree.Files || back.Active.Tree.Contents == "" || back.Stopped {
		t.Fatal(back.Active)
	}
	if list, err := tree.Verify(t.Context(), target.host.treeRoot(), release.Tree.Files); err != nil || !list.Installed {
		t.Fatal(list, err)
	}
	must(t, target.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		if got, err := db.FileSource(back.ID); err != nil || got != source {
			t.Fatal(got, err)
		}
		return nil
	}))

	// With data in a kept folder it must not come back without it.
	h.deploy(commitOf(t, h.SiteManager, "two"))
	r, m, data = openBackup(t, h.SiteManager, h.key, h.domain)
	must(t, os.WriteFile(path, data, 0600))
	if !m.Environments[0].WithoutFiles {
		t.Fatal("not said")
	}
	fresh := newFilesLab(t)
	if _, err = restore(fresh.SiteManager, t.Context(), r.ID, path, ""); !errors.Is(err, agent.Refusal(site.FilesUnsaved)) {
		t.Fatal(err)
	}
}

// The inventory of a backup is input. A bad source goes no further.
func TestRestoreOneSiteWithBadRecords(t *testing.T) {
	for name, change := range map[string]string{
		"repository": "UPDATE file_sources SET repository='../../etc'",
		"branch":     "UPDATE file_sources SET branch='--upload-pack=x'",
		"folder":     "UPDATE file_sources SET folder='../other'",
	} {
		h := newFilesLab(t)
		h.tools.partial = true
		h.deploy(commitOf(t, h.SiteManager, "one", cacheOnly...))
		must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
			s, err := db.Site(h.domain)
			must(t, err)
			return db.SaveSource(s, site.Source{Repository: "acme/shop", Branch: "main", Folder: "app"}, site.Source{})
		}))
		raw, err := sql.Open("sqlite", h.host.database())
		must(t, err)
		_, err = raw.Exec(change)
		must(t, errors.Join(err, raw.Close()))
		r, _, data := openBackup(t, h.SiteManager, h.key, h.domain)
		path := filepath.Join(t.TempDir(), "site.tar")
		must(t, os.WriteFile(path, data, 0600))
		target := newFilesLab(t)
		if _, err = target.RestoreSite(t.Context(), r.ID, path, "copy.test", "", bytes.NewReader(read(t, h.host.key()))); err == nil {
			t.Error("accepted another", name)
		}
	}
}

// A stopped site comes back stopped and without a version, so without files.
func TestRestoreOneStoppedSite(t *testing.T) {
	h := newFilesLab(t)
	h.tools.partial = true
	h.deploy(commitOf(t, h.SiteManager, "one", cacheOnly...))
	must(t, h.Lifecycle(t.Context(), h.domain, "stop", h.now().Revision))
	r, _, data := openBackup(t, h.SiteManager, h.key, h.domain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	target := newFilesLab(t)
	restore := func(confirm string) (ImportPlan, error) {
		return target.RestoreSite(t.Context(), r.ID, path, "copy.test", confirm, bytes.NewReader(read(t, h.host.key())))
	}
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	if back, err := target.recorded("copy.test"); err != nil || back.Revision != 0 {
		t.Fatal(back, err)
	}
	if trees, _, err := tree.Trees(target.host.treeRoot()); err != nil || len(trees) != 0 {
		t.Fatal(trees, err)
	}
}
