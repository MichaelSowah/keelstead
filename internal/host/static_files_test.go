// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
	"github.com/keelstead/keelstead/internal/tree"
)

type staticLab struct {
	*testing.T
	SiteManager
	key    age.Identity
	routes *testRoutes
}

func newStaticLab(t *testing.T, schema int) *staticLab {
	m, _, key := deploymentLabKey(t, schema)
	r := &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	m.router = r
	return &staticLab{t, m, key, r}
}

func (l *staticLab) folder(files map[string]string) string {
	l.Helper()
	dir, err := filepath.EvalSymlinks(l.TempDir())
	must(l.T, err)
	for name, text := range files {
		path := filepath.Join(dir, name)
		must(l.T, os.MkdirAll(filepath.Dir(path), 0755))
		must(l.T, os.WriteFile(path, []byte(text), 0644))
	}
	return dir
}

func (l *staticLab) site(name string) site.Site {
	l.Helper()
	s, err := l.recorded(name)
	must(l.T, err)
	return s
}

func (l *staticLab) register(name string, spa bool) site.Site {
	l.Helper()
	_, err := l.Create(site.Spec{Domain: name, Type: "static", Health: "/", SPA: spa})
	must(l.T, err)
	return l.site(name)
}

// online deploys and switches as the terminal does.
func (l *staticLab) online(name string, r DirectRelease) site.Site {
	l.Helper()
	revision := l.site(name).Revision
	r.Kind, r.Expected = "static", revision
	c, err := l.PrepareRelease(l.Context(), name, r)
	must(l.T, err)
	must(l.T, l.Activate(l.Context(), name, c.ID, "local", revision))
	return l.site(name)
}

// sent puts files where the locked helper leaves them after its check.
func (l *staticLab) sent(files map[string]string, links ...string) string {
	l.Helper()
	d, err := tree.Begin(l.host.treeRoot())
	must(l.T, err)
	defer d.Discard()
	for name, text := range files {
		must(l.T, d.File(name, false, int64(len(text)), strings.NewReader(text)))
	}
	for _, name := range links {
		must(l.T, d.Link(name, "index.html"))
	}
	digest, err := d.Publish(l.Context())
	must(l.T, err)
	return digest
}

func ptr[T any](v T) *T { return &v }

// Existing versions answer as before, also after a rollback. Only the next one
// gets the choices, with one reload.
func TestStaticFilesInventoryUpgrade(t *testing.T) {
	ctx := t.Context()
	l := newStaticLab(t, 36)
	pages := map[string]string{"index.html": "one", "404.html": "gone", "about.html": "about"}
	l.register("old.test", true)
	l.online("old.test", DirectRelease{Input: l.folder(pages)})
	pages["index.html"] = "two"
	old := l.online("old.test", DirectRelease{Input: l.folder(pages)})
	if old.HasChoices() || old.Active.Static.Chosen() {
		t.Fatal("choices on schema 36")
	}
	_, err := l.PrepareRelease(ctx, "old.test", DirectRelease{Kind: "static", Input: l.folder(pages), Expected: 2, Choice: StaticChoice{SPA: ptr(false)}})
	if !errors.Is(err, site.StaticUpgrade) || !strings.Contains(err.Error(), "--to=37") {
		t.Fatal(err)
	}
	early, _, alone := openBackup(t, l.SiteManager, l.key, "old.test")
	r, _, data := openBackup(t, l.SiteManager, l.key, "")
	a, stop := labAgent(t, l.SiteManager)
	a.call("pause", "", nil)
	stop()
	before := l.routes.file
	must(t, upgradeInventory(t, ctx, l.SiteManager, 37, r.ID))
	checkInventoryVersion(t, l.SiteManager, 37)
	saved := read(t, l.host.database())
	if changed, err := l.UpgradeInventoryTo(ctx, 37, "", nil, nil); err != nil || changed || !bytes.Equal(saved, read(t, l.host.database())) {
		t.Fatal(changed, err)
	}
	var out bytes.Buffer
	must(t, l.RecoverInventory(ctx, &out))
	if !strings.Contains(out.String(), "Schema 37 unchanged") {
		t.Fatal(out.String())
	}
	now := l.site("old.test")
	if now.HasChoices() || now.Active != old.Active || !now.SinglePage(now.Active) {
		t.Fatal(now.Active)
	}
	same, err := routing.Render([]site.Site{now})
	must(t, err)
	if !bytes.Equal(same.File, before.File) {
		t.Fatal("the upgrade changed the Caddyfile")
	}

	// A rollback between two old versions loads nothing.
	l.routes.reloads = 0
	must(t, l.Rollback(ctx, "old.test", 2))
	if l.routes.reloads != 0 || l.site("old.test").HasChoices() {
		t.Fatal(l.routes.reloads)
	}
	pages["index.html"] = "three"
	next := l.online("old.test", DirectRelease{Input: l.folder(pages)})
	// The site was a single page and stays one, so its 404.html is not used.
	if next.Active.Static != (site.Static{Rule: site.TerminalRule, Index: "index.html", SPA: true, Clean: true, Origin: "terminal"}) || l.routes.reloads != 1 {
		t.Fatal(next.Active.Static, l.routes.reloads)
	}
	must(t, l.Rollback(ctx, "old.test", 4))
	back := l.site("old.test")
	if back.Active.Static.Chosen() || !back.SinglePage(back.Active) || !back.HasChoices() || l.routes.reloads != 1 {
		t.Fatal(back.Active, l.routes.reloads)
	}
	must(t, l.Rollback(ctx, "old.test", 5))
	next = l.online("old.test", DirectRelease{Input: l.folder(pages), Choice: StaticChoice{SPA: ptr(false)}})
	if next.Active.Static.SPA || next.Active.Static.Missing != site.MissingPage {
		t.Fatal(next.Active.Static)
	}
	if other := l.online("old.test", DirectRelease{Input: l.folder(pages), Choice: StaticChoice{Missing: ptr(false)}}); other.Active.Static.Missing != site.NoMissingPage {
		t.Fatal(other.Active.Static)
	}
	pages["index.html"] = "four"
	if other := l.online("old.test", DirectRelease{Input: l.folder(pages)}); other.Active.Static.Missing != site.NoMissingPage {
		t.Fatal("the next version turned the page on again", other.Active.Static)
	}
	if l.routes.reloads != 1 {
		t.Fatal("a switch between versions with choices loaded the rules again")
	}

	// Backups from before the upgrade open afterwards.
	for _, name := range []string{"copy.test"} {
		path := filepath.Join(t.TempDir(), "site.tar")
		must(t, os.WriteFile(path, alone, 0600))
		plan := ImportPlan{}
		for range 2 {
			plan, err = l.RestoreSite(ctx, early.ID, path, name, plan.Confirmation, bytes.NewReader(read(t, l.host.key())))
			must(t, err)
		}
		if s := l.site(name); s.Active.Static.Chosen() && !s.Active.Static.SPA {
			t.Fatal(s.Active.Static)
		}
	}
	target, run := restoreFixture(t, l.SiteManager, r.ID, data)
	checkInventoryVersion(t, target, inventory.NewestVersion)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	checkInventoryVersion(t, target, 36)
}

// A repair has to notice every change in the new tables.
func TestStaticFilesRecoveryEvidence(t *testing.T) {
	l := newStaticLab(t, 37)
	l.register("files.test", false)
	first := l.online("files.test", DirectRelease{Input: l.folder(map[string]string{"index.html": "one"})})
	s := l.online("files.test", DirectRelease{Input: l.folder(map[string]string{"index.html": "two"})})
	must(t, l.writeSite("files.test", func(db *inventory.Store, s site.Site) error { return db.RecordRemoved(s, first.Active.Digest) }))
	f := recoveryFile{path: l.host.database(), check: inventory.CheckRecoveryLayout}
	for _, stmt := range []string{"UPDATE release_static SET spa=1 WHERE job_id='" + s.Active.ID + "'", "DELETE FROM release_static", "DELETE FROM removed_files"} {
		func() {
			release, err := f.reserve(t.Context())
			must(t, err)
			defer release()
			q := inspect.Queries(f.tx)
			before, err := f.recoveryState(t.Context(), q, 37)
			must(t, err)
			_, err = f.tx.ExecContext(t.Context(), stmt)
			must(t, err)
			if after, err := f.recoveryState(t.Context(), q, 37); err != nil || before.records == after.records {
				t.Error("missed", stmt, err)
			}
		}()
	}
}

// Only the public folder of a checked tree gets into the store, under the rule
// for sent files. What is left out has a name, and a backup keeps the rule.
func TestStaticFromTree(t *testing.T) {
	ctx := t.Context()
	l := newStaticLab(t, 37)
	l.register("files.test", false)
	files := map[string]string{
		"package.json": "{}", "src/secret.js": "source", ".env": "KEY=1", "dist/index.html": "start", "dist/about.html": "about", "dist/404.html": "gone",
		"dist/.well-known/assetlinks.json": "[]", "dist/.DS_Store": "x", "dist/css/.hidden": "x", "dist/css/site.css": "a{}",
	}
	from := func(files map[string]string, folder string, links ...string) *SentFiles {
		return &SentFiles{Tree: l.sent(files, links...), Folder: folder, Origin: "zip", Name: "site.zip"}
	}
	preview, err := l.PrepareRelease(ctx, "files.test", DirectRelease{Kind: "static", Sent: from(files, "dist"), Dry: true})
	must(t, err)
	if entries, err := os.ReadDir(l.host.publicRoot()); err == nil && len(entries) != 0 {
		t.Fatal("a preview wrote files")
	}
	if !slices.Equal(preview.LeftOut, []string{".DS_Store", "css/.hidden"}) {
		t.Fatal(preview.LeftOut)
	}
	s := l.online("files.test", DirectRelease{Sent: from(files, "dist")})
	want := site.Static{Rule: site.UploadRule, Index: "index.html", Missing: site.MissingPage, Clean: true, Origin: "zip", Name: "site.zip", Folder: "dist"}
	if s.Active.Static != want || s.Active.Folder != "" || s.Active.Digest != preview.Digest {
		t.Fatal(s.Active)
	}
	b, err := static.Verify(ctx, l.host.publicRoot(), s.ID, s.Active.Digest, site.UploadRule)
	must(t, err)
	var names []string
	for _, f := range b.Files {
		names = append(names, f.Path)
	}
	if !slices.Equal(names, []string{".well-known/assetlinks.json", "404.html", "about.html", "css/site.css", "index.html"}) {
		t.Fatal(names)
	}
	if _, err = static.Verify(ctx, l.host.publicRoot(), s.ID, s.Active.Digest, site.TerminalRule); err == nil {
		t.Fatal("the strict rule accepts .well-known")
	}
	_, err = l.ChangeFolder(ctx, "files.test", "css", s.Revision)
	if !errors.Is(err, site.StaticFolder) {
		t.Fatal(err)
	}

	// Its backup opens on a new server, and the files are checked there with the
	// rule of their version.
	r, _, data := openBackup(t, l.SiteManager, l.key, "")
	target, run := restoreFixture(t, l.SiteManager, r.ID, data)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	if _, err = static.Verify(ctx, target.host.publicRoot(), s.ID, s.Active.Digest, site.UploadRule); err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		sent *SentFiles
		want error
	}{
		"program":       {from(map[string]string{"index.html": "a", "form.php": "<?php"}, ""), site.StaticProgram},
		"link":          {from(map[string]string{"index.html": "a"}, ".", "b.html"), site.StaticLink},
		"no start page": {from(map[string]string{"readme.html": "a"}, "."), site.StaticIndex},
		"no folder":     {from(files, "build"), site.FolderMissing},
	} {
		before := len(l.stored(s))
		if _, err := l.PrepareRelease(ctx, "files.test", DirectRelease{Kind: "static", Sent: c.sent, Expected: s.Revision}); !errors.Is(err, c.want) {
			t.Error(name, err)
		}
		if len(l.stored(s)) != before {
			t.Error(name, "wrote files")
		}
	}
	// The tree is private, and somebody changed a file in it.
	damaged := from(map[string]string{"index.html": "mine"}, ".")
	app, err := tree.Dir(l.host.treeRoot(), damaged.Tree)
	must(t, err)
	must(t, os.Chmod(filepath.Join(app, "index.html"), 0600))
	must(t, os.WriteFile(filepath.Join(app, "index.html"), []byte("evil"), 0600))
	if _, err = l.PrepareRelease(ctx, "files.test", DirectRelease{Kind: "static", Sent: damaged, Expected: s.Revision}); err == nil {
		t.Fatal("published a changed file")
	}
}

func (l *staticLab) stored(s site.Site) []os.DirEntry {
	l.Helper()
	entries, err := os.ReadDir(filepath.Join(l.host.publicRoot(), s.ID))
	must(l.T, err)
	return entries
}

func (l *staticLab) names(s site.Site) (names []string) {
	for _, e := range l.stored(s) {
		names = append(names, e.Name())
	}
	return
}

// A backup after a clean-up lists what is gone and opens on a new server.
// Files that are missing without a record stay an error everywhere.
func TestStaticRemovedVersions(t *testing.T) {
	ctx := t.Context()
	l := newStaticLab(t, 37)
	l.register("files.test", false)
	folders := map[string]string{}
	var versions []site.Site
	for _, text := range []string{"one", "two", "three"} {
		folders[text] = l.folder(map[string]string{"index.html": text})
		versions = append(versions, l.online("files.test", DirectRelease{Input: folders[text]}))
	}
	s, gone := versions[2], versions[0].Active.Digest
	remove := func(digest string) {
		t.Helper()
		dir, err := static.Directory(l.host.publicRoot(), s.ID, digest)
		must(t, err)
		must(t, os.RemoveAll(dir))
	}
	must(t, l.writeSite("files.test", func(db *inventory.Store, s site.Site) error {
		if db.RecordRemoved(s, s.Active.Digest) == nil {
			t.Error("removed the files online")
		}
		return db.RecordRemoved(s, gone)
	}))
	// A stop here leaves the files and the record. The backup already leaves
	// them out.
	_, manifest, data := openBackup(t, l.SiteManager, l.key, "")
	if !slices.Equal(manifest.Environments[0].Removed, []string{gone}) || strings.Contains(string(data), "static/"+gone) {
		t.Fatal(manifest.Environments[0].Removed)
	}
	remove(gone)
	r, manifest, data := openBackup(t, l.SiteManager, l.key, "")
	if len(manifest.Environments[0].Revisions) != 3 || !slices.Equal(manifest.Environments[0].Removed, []string{gone}) {
		t.Fatal("lost the history", manifest.Environments[0])
	}
	if err := l.Rollback(ctx, "files.test", 3); err != nil {
		t.Fatal("a version with files:", err)
	}
	must(t, l.Rollback(ctx, "files.test", 4))
	one, _, alone := openBackup(t, l.SiteManager, l.key, "files.test")

	target, run := restoreFixture(t, l.SiteManager, r.ID, data)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	if _, err = static.Verify(ctx, target.host.publicRoot(), s.ID, s.Active.Digest, site.TerminalRule); err != nil {
		t.Fatal(err)
	}
	must(t, target.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		list, err := db.RemovedFiles(ctx, s)
		if !slices.Equal(list, []string{gone}) {
			t.Error("the new server does not know what is gone", list)
		}
		return err
	}))
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, alone, 0600))
	copied := ImportPlan{}
	for range 2 {
		copied, err = l.RestoreSite(ctx, one.ID, path, "copy.test", copied.Confirmation, bytes.NewReader(read(t, l.host.key())))
		must(t, err)
	}

	// The same files again bring the version back.
	l.online("files.test", DirectRelease{Input: folders["one"]})
	_, manifest, _ = openBackup(t, l.SiteManager, l.key, "")
	i := slices.IndexFunc(manifest.Environments, func(e backup.Environment) bool { return e.Site.ID == s.ID })
	if len(manifest.Environments[i].Removed) != 0 {
		t.Fatal(manifest.Environments[i].Removed)
	}
	remove(versions[1].Active.Digest)
	if _, err = l.Backup(ctx, "files.test", "test"); err == nil {
		t.Fatal("a backup without files that nobody removed")
	}
}

// A rollback to a version whose files are gone says so and changes nothing.
func TestStaticRollbackToRemoved(t *testing.T) {
	l := newStaticLab(t, 37)
	l.register("files.test", false)
	first := l.online("files.test", DirectRelease{Input: l.folder(map[string]string{"index.html": "one"})})
	s := l.online("files.test", DirectRelease{Input: l.folder(map[string]string{"index.html": "two"})})
	must(t, l.writeSite("files.test", func(db *inventory.Store, s site.Site) error { return db.RecordRemoved(s, first.Active.Digest) }))
	before := l.routes.file
	if err := l.Rollback(t.Context(), "files.test", s.Revision); !errors.Is(err, site.StaticRemoved) {
		t.Fatal(err)
	}
	if now := l.site("files.test"); now.Revision != s.Revision || !equal(before, l.routes.file) {
		t.Fatal(now.Revision)
	}
}

// Nothing reads a private static site through Caddy, so its files are compared
// with their list.
func TestPrivateStaticCheck(t *testing.T) {
	ctx := t.Context()
	l := newStaticLab(t, 37)
	l.register("files.test", false)
	s := l.online("files.test", DirectRelease{Input: l.folder(map[string]string{"index.html": "one", "about.html": "about"})})
	page := func(name, text string) {
		path := filepath.Join(l.host.publicRoot(), s.ID, s.Active.Digest, "public", name)
		must(t, os.Chmod(path, 0644))
		must(t, os.WriteFile(path, []byte(text), 0444))
		must(t, os.Chmod(path, 0444))
	}
	private := s
	private.Private = true
	must(t, l.verify(ctx, private))
	must(t, l.privateIndex(private))
	page("about.html", "other")
	must(t, l.verify(ctx, s)) // A public one is read through Caddy.
	if l.verify(ctx, private) == nil {
		t.Fatal("accepted a changed file")
	}
	must(t, l.privateIndex(private))
	page("index.html", "two")
	items := []site.Site{private}
	l.observe(items)
	if items[0].Live.Health != "unhealthy" {
		t.Fatal(items[0].Live)
	}
	private.Stopped = true
	must(t, l.verify(ctx, private))
}

// Staging and production serve what was tested, under the rule and with the
// choices of its version. So does a copy on another server.
func TestStaticStagingKeepsChoices(t *testing.T) {
	ctx := t.Context()
	l := newStaticLab(t, 37)
	l.register("files.test", false)
	files := map[string]string{"start.html": "start", "404.html": "gone", ".well-known/a.txt": "known"}
	send := func(choice StaticChoice) DirectRelease {
		return DirectRelease{Sent: &SentFiles{Tree: l.sent(files), Folder: ".", Origin: "github", Revision: "abc", Name: "gh-pages"}, Choice: choice}
	}
	s := l.online("files.test", send(StaticChoice{Index: ptr("start.html")}))
	b, err := l.CloneBaseline("files.test", "stage.test", 1, "")
	must(t, err)
	st, err := l.AllocateStaging(ctx, "files.test", "stage.test", b.ID)
	must(t, err)
	if st.Candidate.Static != s.Active.Static || st.Candidate.IndexHash != s.Active.IndexHash {
		t.Fatal(st.Candidate)
	}
	must(t, l.Activate(ctx, "stage.test", st.Candidate.ID, "local", 0))
	files["start.html"] = "second"
	tested := l.online("stage.test", send(StaticChoice{SPA: ptr(true)}))
	if tested.Active.Static.Index != "start.html" || !tested.Active.Static.SPA || tested.Active.Static.Missing != "" {
		t.Fatal(tested.Active.Static)
	}
	_, err = l.Promote(ctx, previewPromotion(t, l.SiteManager, PromotionRequest{Stage: "stage.test", Production: "files.test", Baseline: b.ID, StageRevision: 2, Version: "test"}), io.Discard)
	must(t, err)
	s = l.site("files.test")
	if s.Active.Static != tested.Active.Static || s.Active.IndexHash != tested.Active.IndexHash {
		t.Fatal(s.Active)
	}
	must(t, l.checkFiles(ctx, s, s.Active))

	r, _, data := openBackup(t, l.SiteManager, l.key, "files.test")
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	restore := func(to SiteManager, confirm string) (ImportPlan, error) {
		return to.RestoreSite(ctx, r.ID, path, "copy.test", confirm, bytes.NewReader(read(t, l.host.key())))
	}
	if _, err = restore(newStaticLab(t, 36).SiteManager, ""); !errors.Is(err, site.StaticUpgrade) {
		t.Fatal("an older inventory cannot save these choices:", err)
	}
	other := newStaticLab(t, 37)
	plan, err := restore(other.SiteManager, "")
	must(t, err)
	_, err = restore(other.SiteManager, plan.Confirmation)
	must(t, err)
	if copied := other.site("copy.test"); copied.Active.Static != s.Active.Static {
		t.Fatal(copied.Active.Static)
	}
}

// Retiring and removing a site for good also works when some of its files are
// already gone, and leaves no row behind.
func TestStaticPurgeAfterRemoval(t *testing.T) {
	l := newStaticLab(t, 37)
	l.register("files.test", false)
	first := l.online("files.test", DirectRelease{Input: l.folder(map[string]string{"index.html": "one"})})
	s := l.online("files.test", DirectRelease{Input: l.folder(map[string]string{"index.html": "two"})})
	must(t, l.writeSite("files.test", func(db *inventory.Store, s site.Site) error { return db.RecordRemoved(s, first.Active.Digest) }))
	must(t, os.RemoveAll(filepath.Join(l.host.publicRoot(), s.ID, first.Active.Digest)))
	must(t, l.Delete(t.Context(), s.Domain, Confirmation(s)))
	x := crashPurger(l.SiteManager)
	r, _, _ := openBackup(t, l.SiteManager, l.key, "")
	check, err := x.check(t.Context(), s.ID, r.ID)
	must(t, err)
	state, err := x.confirm(t.Context(), s.ID, check.Token, approvePurge)
	must(t, err)
	if state.Finished == "" {
		t.Fatal(state)
	}
	rows := siteRows(t, l.host.database(), s.ID)
	for _, name := range []string{"release_static", "removed_files"} {
		if len(rows[name]) != 0 {
			t.Error(name, rows[name])
		}
	}
	if _, err = os.Lstat(filepath.Join(l.host.publicRoot(), s.ID)); !os.IsNotExist(err) {
		t.Error("files stay behind", err)
	}
}
