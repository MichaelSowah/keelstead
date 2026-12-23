// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

func upgradeFolders(t *testing.T, m SiteManager, key age.Identity) {
	t.Helper()
	upgradeForNode(t, m, key)
	for _, target := range []int{27, 28} {
		r, _, _ := openBackup(t, m, key, "")
		_, err := m.UpgradeInventoryTo(t.Context(), target, r.ID, nil, acceptUpgrade)
		must(t, err)
	}
}

func folderLab(t *testing.T, kind, runtime string) (SiteManager, *stageDocker) {
	t.Helper()
	testutil.RequireInspector(t)
	m, d, _, key := stagingWithIdentity(t, kind, runtime)
	var err error
	m.host.data, err = filepath.EvalSymlinks(m.host.data)
	must(t, err)
	m.host.sites, err = filepath.EvalSymlinks(m.host.sites)
	must(t, err)
	upgradeFolders(t, m, key)
	return m, d
}

func choose(v string) *string { return &v }

func TestFolderInventoryUpgrade(t *testing.T) {
	testutil.RequireInspector(t)
	ctx := t.Context()
	m, _, _, key := stagingWithIdentity(t, "docker", "")
	var err error
	m.host.data, err = filepath.EvalSymlinks(m.host.data)
	must(t, err)
	upgradeForNode(t, m, key)
	r, _, _ := openBackup(t, m, key, "")
	if _, err = m.UpgradeInventoryTo(ctx, 28, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "27") {
		t.Fatal("skipped schema 27", err)
	}
	_, err = m.UpgradeInventoryTo(ctx, 27, r.ID, nil, acceptUpgrade)
	must(t, err)
	before := read(t, m.host.database())
	if _, err = m.LaunchFolder(ctx, stageSource, sourceImage, choose("web"), 1); !errors.Is(err, agent.Refusal("folder_upgrade")) || !errors.Is(err, site.FolderUpgrade) {
		t.Fatal(err)
	}
	if !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal("refusal wrote to the inventory")
	}
	r, _, _ = openBackup(t, m, key, "")
	a, stop := labAgent(t, m)
	if _, err = m.UpgradeInventoryTo(ctx, 28, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "pause") {
		t.Fatal(err)
	}
	a.call("pause", "", nil)
	queue := read(t, m.host.data+"/queue.db")
	changed, err := m.UpgradeInventoryTo(ctx, 28, r.ID, nil, acceptUpgrade)
	must(t, err)
	if !changed || !bytes.Equal(queue, read(t, m.host.data+"/queue.db")) {
		t.Fatal("missing upgrade or changed queue")
	}
	stop()
	before = read(t, m.host.database())
	if changed, err = m.UpgradeInventoryTo(ctx, 28, "", nil, nil); err != nil || changed || !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal(changed, err)
	}
	for _, old := range []int{26, 27} {
		if _, err = m.UpgradeInventoryTo(ctx, old, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "downgrade") {
			t.Fatal(old, err)
		}
	}
	checkInventoryVersion(t, m, 28)
	// Recovery and both backup scopes accept the new schema.
	var out bytes.Buffer
	must(t, m.RecoverInventory(ctx, &out))
	if !strings.Contains(out.String(), "Schema 28 unchanged") {
		t.Fatal(out.String())
	}
	for _, scope := range []string{"", stageSource} {
		openBackup(t, m, key, scope)
	}
}

func TestReadyCandidateIdentity(t *testing.T) {
	ctx := t.Context()
	m, d := folderLab(t, "docker", "")
	next := stageRepo + "@sha256:" + strings.Repeat("b", 64)
	c, err := m.LaunchFolder(ctx, stageSource, next, choose("web"), 1)
	must(t, err)
	if c.Folder != "web" {
		t.Fatal(c)
	}
	settled := func(want string) {
		t.Helper()
		s, err := m.recorded(stageSource)
		must(t, err)
		if s.Candidate.ID != c.ID || s.Candidate.Folder != want || !s.Candidate.Open() {
			t.Fatal(s.Candidate)
		}
	}
	settled("web")
	before, creates, removes := read(t, m.host.database()), d.creates, d.removes
	refused := func(folder *string) {
		t.Helper()
		_, err := m.LaunchFolder(ctx, stageSource, next, folder, 1)
		if err == nil || !strings.Contains(err.Error(), c.ID) || !strings.Contains(err.Error(), "web") {
			t.Fatal(err)
		}
		if !bytes.Equal(before, read(t, m.host.database())) || creates != d.creates || removes != d.removes {
			t.Fatal("refusal changed the waiting candidate")
		}
	}
	// Without an option the active folder counts, and it has none.
	for _, folder := range []*string{choose("public"), choose("Web"), choose("."), choose(""), nil} {
		refused(folder)
	}
	// A lost reply repeats the identical request.
	again, err := m.LaunchFolder(ctx, stageSource, next, choose("web"), 1)
	must(t, err)
	if again.ID != c.ID || creates != d.creates {
		t.Fatal("replaced an identical candidate")
	}
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 1))
	// Later deployments keep the active folder until told otherwise.
	c, err = m.Launch(ctx, stageSource, stageRepo+"@sha256:"+strings.Repeat("c", 64), 2)
	must(t, err)
	settled("web")
	must(t, m.Discard(stageSource, c.ID))
	c, err = m.LaunchFolder(ctx, stageSource, next, choose(""), 2)
	must(t, err)
	settled("")
}

func TestReadyBundleIdentity(t *testing.T) {
	ctx := t.Context()
	m, _ := folderLab(t, "docker", "")
	const name = "files.test"
	_, err := m.Create(site.Spec{Domain: name, Type: "static", Health: "/"})
	must(t, err)
	src, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	for _, dir := range []string{"", "/web", "/other"} {
		must(t, os.MkdirAll(src+dir, 0700))
		must(t, os.WriteFile(src+dir+"/index.html", []byte("page "+dir), 0600))
	}
	c, err := m.PrepareFolder(ctx, name, "static", src, choose("web"), 0, false)
	must(t, err)
	before := read(t, m.host.database())
	for _, folder := range []*string{choose("other"), choose(""), nil} {
		if _, err = m.PrepareFolder(ctx, name, "static", src, folder, 0, false); err == nil || !strings.Contains(err.Error(), c.ID) || !strings.Contains(err.Error(), "web") {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal("refusal changed the waiting candidate")
	}
	again, err := m.PrepareFolder(ctx, name, "static", src, choose("web"), 0, false)
	must(t, err)
	if again.ID != c.ID {
		t.Fatal("replaced an identical candidate")
	}
}

func TestPreviousRevisionFolder(t *testing.T) {
	ctx := t.Context()
	m, _ := folderLab(t, "docker", "")
	release := func(image string, folder *string, rev int64) {
		t.Helper()
		c, err := m.LaunchFolder(ctx, stageSource, image, folder, rev)
		must(t, err)
		must(t, m.Activate(ctx, stageSource, c.ID, "local", rev))
	}
	at := func(rev int64, folder string) {
		t.Helper()
		s, err := m.recorded(stageSource)
		must(t, err)
		if s.Revision != rev || s.Active.Folder != folder || s.Active.Image != sourceImage {
			t.Fatalf("revision %d folder %q image %s", s.Revision, s.Active.Folder, s.Active.Image)
		}
	}
	// The same image throughout: none, public, web, web again.
	release(sourceImage, choose("public"), 1)
	release(sourceImage, choose("web"), 2)
	must(t, m.Lifecycle(ctx, stageSource, "restart", 3))
	at(4, "web")
	must(t, m.Rollback(ctx, stageSource, 4))
	at(5, "public")
	must(t, m.Rollback(ctx, stageSource, 5))
	at(6, "web")
	release(sourceImage, choose(""), 6)
	at(7, "")
	release(sourceImage, choose("web"), 7)
	must(t, m.Rollback(ctx, stageSource, 8))
	at(9, "")
}

func TestPromoteFolderOnly(t *testing.T) {
	ctx := t.Context()
	testutil.RequireInspector(t)
	m, _, b, key := stagingWithIdentity(t, "docker", "")
	var err error
	m.host.data, err = filepath.EvalSymlinks(m.host.data)
	must(t, err)
	upgradeFolders(t, m, key)
	must(t, m.Authorize(stageTarget, stageRepo))
	c, err := m.LaunchStaging(ctx, stageSource, stageTarget, b.ID)
	must(t, err)
	must(t, m.Activate(ctx, stageTarget, c.ID, "local", 0))
	o := PromotionRequest{Stage: stageTarget, Production: stageSource, Baseline: b.ID, StageRevision: 1, Version: "test"}
	if _, err = m.Promote(ctx, o, &bytes.Buffer{}); !errors.Is(err, errSameRelease) {
		t.Fatal(err)
	}
	c, err = m.LaunchFolder(ctx, stageTarget, sourceImage, choose("web"), 1)
	must(t, err)
	must(t, m.Activate(ctx, stageTarget, c.ID, "local", 1))
	o.StageRevision = 2
	o = previewPromotion(t, m, o)
	_, err = m.Promote(ctx, o, &bytes.Buffer{})
	must(t, err)
	s, err := m.recorded(stageSource)
	must(t, err)
	if s.Revision != 2 || s.Active.Folder != "web" || s.Active.Image != sourceImage {
		t.Fatal(s.Active)
	}
	must(t, m.Rollback(ctx, stageSource, 2))
	s, err = m.recorded(stageSource)
	must(t, err)
	if s.Active.Folder != "" {
		t.Fatal(s.Active)
	}
}

// Schema 28 alone changes neither routes nor plans.
func TestFolderSchemaKeepsRoutes(t *testing.T) {
	testutil.RequireInspector(t)
	m, _, _, key := stagingWithIdentity(t, "docker", "")
	var err error
	m.host.data, err = filepath.EvalSymlinks(m.host.data)
	must(t, err)
	view := func() (string, string) {
		items, err := m.List()
		must(t, err)
		r, err := routing.Render(items)
		must(t, err)
		return string(r.File), planHash(items)
	}
	upgradeForNode(t, m, key)
	file, plan := view()
	for _, target := range []int{27, 28} {
		r, _, _ := openBackup(t, m, key, "")
		_, err := m.UpgradeInventoryTo(t.Context(), target, r.ID, nil, acceptUpgrade)
		must(t, err)
		if f, p := view(); f != file || p != plan {
			t.Fatal("changed at", target)
		}
	}
}

// Every refusal leaves the previous release serving and nothing behind.
func TestFolderRefusals(t *testing.T) {
	ctx := t.Context()
	m, d := folderLab(t, "php", "test")
	next := stageRepo + "@sha256:" + strings.Repeat("b", 64)
	for _, code := range []site.FolderError{site.FolderMissing, site.FolderLink, site.FolderUnreadable, site.FolderUnsupported} {
		d.folderErr = code
		creates := d.creates
		_, err := m.LaunchFolder(ctx, stageSource, next, choose("public"), 1)
		if !errors.Is(err, code) || !errors.Is(err, agent.Refusal(code)) || !strings.Contains(err.Error(), code.Error()) || d.creates != creates {
			t.Fatal(code, err)
		}
		s, err := m.recorded(stageSource)
		must(t, err)
		if s.Revision != 1 || s.Active.Image != sourceImage || s.Candidate.Open() || s.Candidate.Failure != "folder check failed" {
			t.Fatal(s.Candidate)
		}
	}
	d.folderErr = nil
	for _, bad := range []string{"/public", "..", "public/"} {
		if _, err := m.LaunchFolder(ctx, stageSource, next, choose(bad), 1); err == nil {
			t.Fatal(bad)
		}
	}
	_, err := m.ChangeSettings(stageSource, map[string]site.Setting{"SERVER_ROOT": {Value: "/app/web"}})
	must(t, err)
	if _, err = m.LaunchFolder(ctx, stageSource, next, choose("public"), 1); !errors.Is(err, agent.Refusal("folder_setting")) {
		t.Fatal(err)
	}
	_, err = m.ChangeSettings(stageSource, map[string]site.Setting{"SERVER_ROOT": {Unset: true}})
	must(t, err)
	d.checked = nil
	c, err := m.LaunchFolder(ctx, stageSource, next, choose("public"), 1)
	must(t, err)
	if len(d.checked) != 1 || d.checked[0] != "public" || d.last.Candidate.Folder != "public" {
		t.Fatal(d.checked, d.last.Candidate)
	}
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 1))
	if _, err = m.ChangeSettings(stageSource, map[string]site.Setting{"SERVER_ROOT": {Value: "/app/web"}}); !errors.Is(err, site.FolderSetting) {
		t.Fatal(err)
	}
	// PHP commands stay in the application directory.
	d.checked = nil
	_, err = m.Run(ctx, stageSource, RunOptions{Args: []string{"php", "artisan"}}, &bytes.Buffer{})
	must(t, err)
	_, err = m.Run(ctx, stageSource, RunOptions{Image: next, Args: []string{"php", "artisan"}}, &bytes.Buffer{})
	must(t, err)
	if d.command.Candidate.Folder != "" || len(d.checked) != 0 {
		t.Fatal(d.command.Candidate, d.checked)
	}
	if _, err = m.Run(ctx, stageSource, RunOptions{Image: next, Folder: choose("public"), Args: []string{"php"}}, &bytes.Buffer{}); err == nil {
		t.Fatal("accepted a folder with no effect")
	}
}

func TestRunFolder(t *testing.T) {
	ctx := t.Context()
	run := func(m SiteManager, d *stageDocker, o RunOptions, want string) {
		t.Helper()
		o.Args = []string{"work"}
		d.command = site.Site{}
		_, err := m.Run(ctx, stageSource, o, &bytes.Buffer{})
		must(t, err)
		if got := d.command.Candidate.Folder; got != want {
			t.Fatalf("started in %q, want %q", got, want)
		}
	}
	refuse := func(m SiteManager, d *stageDocker, o RunOptions, want error) {
		t.Helper()
		o.Args = []string{"work"}
		d.command = site.Site{}
		if _, err := m.Run(ctx, stageSource, o, &bytes.Buffer{}); err == nil || want != nil && !errors.Is(err, want) || d.command.ID != "" {
			t.Fatal(err)
		}
	}
	m, d := folderLab(t, "docker", "")
	ambiguous := agent.Refusal("folder_ambiguous")
	run(m, d, RunOptions{}, "")
	run(m, d, RunOptions{Image: sourceImage}, "")
	refuse(m, d, RunOptions{Folder: choose("a")}, nil)
	refuse(m, d, RunOptions{Folder: choose("")}, nil)
	c, err := m.LaunchFolder(ctx, stageSource, sourceImage, choose("a"), 1)
	must(t, err)
	refuse(m, d, RunOptions{Image: sourceImage}, ambiguous) // Open candidate.
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 1))
	c, err = m.LaunchFolder(ctx, stageSource, sourceImage, choose("b"), 2)
	must(t, err)
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 2))
	run(m, d, RunOptions{}, "b")
	for _, folder := range []string{"a", "b", ""} {
		run(m, d, RunOptions{Image: sourceImage, Folder: choose(folder)}, folder)
	}
	refuse(m, d, RunOptions{Image: sourceImage}, ambiguous)
	d.folderErr = site.FolderMissing
	refuse(m, d, RunOptions{Image: sourceImage, Folder: choose("gone")}, agent.Refusal("folder_missing"))
	d.folderErr = nil
	must(t, m.Rollback(ctx, stageSource, 3))
	run(m, d, RunOptions{}, "a")
	c, err = m.LaunchFolder(ctx, stageSource, sourceImage, choose(""), 4)
	must(t, err)
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 4))
	run(m, d, RunOptions{}, "")
	refuse(m, d, RunOptions{Image: sourceImage}, ambiguous) // Earlier releases remain.
	m.connect = func() (candidateEngine, error) { return idleDocker{stageDocker: d}, nil }
	must(t, m.Reconcile(ctx))
	if len(d.swept) != 1 {
		t.Fatal(d.swept)
	}
}

// The candidate of a site that never served counts too.
func TestRunFolderFirstDeployment(t *testing.T) {
	ctx := t.Context()
	m, d := folderLab(t, "docker", "")
	const name = "first.test"
	_, err := m.Create(site.Spec{Domain: name, Type: "node", Port: 8080, Health: "/"})
	must(t, err)
	must(t, m.Authorize(name, stageRepo))
	d.runtime = node24
	c, err := m.LaunchFolder(ctx, name, sourceImage, choose("web"), 0)
	must(t, err)
	o := RunOptions{Image: sourceImage, Args: []string{"work"}}
	if _, err = m.Run(ctx, name, o, &bytes.Buffer{}); !errors.Is(err, site.FolderAmbiguous) {
		t.Fatal(err)
	}
	must(t, m.Discard(name, c.ID))
	_, err = m.Run(ctx, name, o, &bytes.Buffer{})
	must(t, err)
}

// idleDocker runs no workers.
type idleDocker struct {
	*stageDocker
	processEngine
}

func (idleDocker) CheckNoWorker(context.Context, site.Site) error { return nil }

func TestRunMigrationFolder(t *testing.T) {
	ctx := t.Context()
	m, d := folderLab(t, "docker", "")
	must(t, m.writeSite(stageSource, func(db *inventory.Store, s site.Site) error {
		key, err := os.ReadFile(m.host.key())
		if err != nil {
			return err
		}
		if s.Database, err = db.PlanDatabase(s, "app", key); err != nil {
			return err
		}
		return db.FinishDatabase(s)
	}))
	run := func(name, folder string) error {
		_, err := m.Run(ctx, stageSource, RunOptions{Image: sourceImage, Folder: choose(folder), Migration: true, MigrationID: name, BackupConfirmed: true, Args: []string{"migrate"}}, &bytes.Buffer{})
		return err
	}
	// A refused folder never uses up the migration ID.
	d.folderErr = site.FolderMissing
	if err := run("one", "gone"); !errors.Is(err, agent.Refusal("folder_missing")) {
		t.Fatal(err)
	}
	d.folderErr = nil
	history, err := m.Migrations(stageSource)
	must(t, err)
	if len(history) != 0 {
		t.Fatal(history)
	}
	must(t, run("one", "a"))
	if d.command.Candidate.Folder != "a" {
		t.Fatal(d.command.Candidate)
	}
	must(t, run("one", "a")) // Already applied.
	d.command = site.Site{}
	if err = run("one", "b"); err == nil || !strings.Contains(err.Error(), "in a") || d.command.ID != "" {
		t.Fatal(err)
	}
	history, err = m.Migrations(stageSource)
	must(t, err)
	if len(history) != 1 || history[0].Folder != "a" {
		t.Fatal(history)
	}
}

// folderBundle has three different index files and a file outside each folder.
func folderBundle(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	for name, body := range map[string]string{"index.html": "whole", "outside.txt": "outside", "dist/index.html": "dist", "dist/en/index.html": "english", "empty/note.txt": "x"} {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0700))
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0600))
	}
	return dir
}

func staticFolderLab(t *testing.T) (SiteManager, age.Identity, *testRoutes) {
	t.Helper()
	testutil.RequireInspector(t)
	m, key := backupFixture(t)
	var err error
	m.host.data, err = filepath.EvalSymlinks(m.host.data)
	must(t, err)
	upgradeFolders(t, m, key)
	return m, key, m.router.(*testRoutes)
}

func TestStaticFolders(t *testing.T) {
	ctx := t.Context()
	m, key, routes := staticFolderLab(t)
	const name = "web.test"
	s, err := m.Create(site.Spec{Domain: name, Type: "static", Health: "/", SPA: true})
	must(t, err)
	src := folderBundle(t)
	var digest string
	deploy := func(folder *string, revision int64) site.Site {
		t.Helper()
		c, err := m.PrepareFolder(ctx, name, "static", src, folder, revision, false)
		must(t, err)
		must(t, m.Activate(ctx, name, c.ID, "local", revision))
		s, err := m.recorded(name)
		must(t, err)
		if digest != "" && s.Active.Digest != digest {
			t.Fatal("the folder changed the bundle")
		}
		digest = s.Active.Digest
		return s
	}
	index := func(body string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(body))) }
	first := deploy(nil, 0)
	if first.Rooted || first.Active.IndexHash != index("whole") {
		t.Fatal(first.Active)
	}
	before := read(t, m.host.database())
	for folder, code := range map[string]error{"Dist": site.FolderMissing, "empty": site.FolderIndex} {
		_, err := m.PrepareFolder(ctx, name, "static", src, &folder, 1, false)
		if !errors.Is(err, code) || !errors.Is(err, agent.Refusal(string(code.(site.FolderError)))) {
			t.Fatal(folder, err)
		}
	}
	if !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal("refusal changed the inventory")
	}
	// Naming the top level is the same as no folder.
	same, err := m.PrepareFolder(ctx, name, "static", src, choose("."), 1, true)
	must(t, err)
	if !same.SameRelease(first.Active) {
		t.Fatal(same)
	}

	routes.reloads = 0
	dist := deploy(choose("dist"), 1)
	if !dist.Rooted || dist.Active.Folder != "dist" || dist.Active.IndexHash != index("dist") || routes.reloads != 1 {
		t.Fatal(dist.Active, routes.reloads)
	}
	english := deploy(choose("dist/en"), 2)
	if english.Active.IndexHash != index("english") {
		t.Fatal(english.Active)
	}
	must(t, m.Rollback(ctx, name, 3)) // dist
	if whole := deploy(choose(""), 4); whole.Active.Folder != "" || !whole.Rooted || whole.Active.IndexHash != index("whole") {
		t.Fatal(whole.Active)
	}
	must(t, m.Rollback(ctx, name, 5)) // dist again
	s, err = m.recorded(name)
	must(t, err)
	if s.Revision != 6 || s.Active.Folder != "dist" || s.Active.IndexHash != index("dist") || routes.reloads != 1 {
		t.Fatal(s.Active, routes.reloads)
	}

	// Staging, promotion and an import keep the folder of the one bundle.
	const stage = "stage.test"
	b, err := m.CloneBaseline(name, stage, 6, "")
	must(t, err)
	st, err := m.AllocateStaging(ctx, name, stage, b.ID)
	must(t, err)
	if st.Candidate.Folder != "dist" || st.Candidate.IndexHash != index("dist") || st.Candidate.Digest != digest {
		t.Fatal(st.Candidate)
	}
	must(t, m.Activate(ctx, stage, st.Candidate.ID, "local", 0))
	c, err := m.PrepareFolder(ctx, stage, "static", src, choose("dist/en"), 1, false)
	must(t, err)
	must(t, m.Activate(ctx, stage, c.ID, "local", 1))
	req := PromotionRequest{Stage: stage, Production: name, Baseline: b.ID, StageRevision: 2, Version: "test"}
	_, err = m.Promote(ctx, previewPromotion(t, m, req), io.Discard)
	must(t, err)
	s, err = m.recorded(name)
	must(t, err)
	if s.Revision != 7 || s.Active.Folder != "dist/en" || s.Active.IndexHash != index("english") || s.Active.Digest != digest {
		t.Fatal(s.Active)
	}

	// A host backup holds one copy of the bundle and every folder.
	r, manifest, data := openBackup(t, m, key, "")
	folders := map[string]bool{}
	for _, env := range manifest.Environments {
		if env.Site.ID == s.ID {
			for _, rev := range env.Revisions {
				folders[rev.Release.Folder] = true
			}
		}
	}
	if len(folders) != 3 {
		t.Fatal(folders)
	}
	target, try := restoreFixture(t, m, r.ID, data)
	plan, err := try("")
	must(t, err)
	_, err = try(plan.Confirmation)
	must(t, err)
	private := ""
	for _, v := range plan.Sites {
		if v.ID == s.ID {
			private = v.Domain
		}
	}
	restored, err := target.recorded(private)
	must(t, err)
	if !restored.Rooted || restored.Active.Folder != "dist/en" {
		t.Fatal(restored.Active)
	}
	restoredRoutes := target.router.(*testRoutes)
	restoredRoutes.reloads = 0
	must(t, target.Rollback(ctx, private, 7))
	restored, err = target.recorded(private)
	must(t, err)
	if restored.Active.Folder != "dist" || restored.Active.IndexHash != index("dist") || restoredRoutes.reloads != 0 {
		t.Fatal(restored.Active, restoredRoutes.reloads)
	}

	// One site restored on another host needs a schema that can save it.
	r, _, data = openBackup(t, m, key, name)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	restore := func(to SiteManager, confirm string) (ImportPlan, error) {
		return to.RestoreSite(ctx, r.ID, path, "copy.test", confirm, bytes.NewReader(read(t, m.host.key())))
	}
	old, _ := backupFixture(t)
	if _, err = restore(old, ""); !errors.Is(err, site.FolderUpgrade) {
		t.Fatal("imported a folder into an older inventory", err)
	}
	ready, _, _ := staticFolderLab(t)
	copied, err := restore(ready, "")
	must(t, err)
	_, err = restore(ready, copied.Confirmation)
	must(t, err)
	s, err = ready.recorded("copy.test")
	must(t, err)
	if s.Active.Folder != "dist/en" || s.Active.IndexHash != index("english") || !s.Rooted {
		t.Fatal(s.Active)
	}
}

// The first folder changes the route file. A crash must leave either the
// previous rules and release or the new ones, never a mix.
func TestStaticFolderJournal(t *testing.T) {
	ctx := t.Context()
	for _, phase := range []string{"before routes", "after routes", "committed"} {
		t.Run(phase, func(t *testing.T) {
			m, _, routes := staticFolderLab(t)
			const name = "journal.test"
			_, err := m.Create(site.Spec{Domain: name, Type: "static", Health: "/"})
			must(t, err)
			src := folderBundle(t)
			first, err := m.Prepare(ctx, name, "static", src, 0, false)
			must(t, err)
			must(t, m.Activate(ctx, name, first.ID, "local", 0))
			before := routes.file
			second, err := m.PrepareFolder(ctx, name, "static", src, choose("dist"), 1, false)
			must(t, err)
			must(t, m.writeSite(name, func(db *inventory.Store, s site.Site) error {
				from, to, _, e := configs(db, s, "local")
				if e != nil {
					return e
				}
				pending, e := db.BeginRoute(s, "local", "site.activate")
				if e != nil || phase == "before routes" {
					return e
				}
				if e = routes.Install(ctx, from, to, false); e != nil {
					return e
				}
				if phase == "committed" {
					return db.CommitRoute(pending)
				}
				return nil
			}))
			must(t, m.Reconcile(ctx))
			must(t, m.Reconcile(ctx))
			s, err := m.recorded(name)
			must(t, err)
			if phase == "committed" {
				if s.Active.ID != second.ID || !s.Rooted || bytes.Equal(before.File, routes.file.File) {
					t.Fatal(s)
				}
			} else {
				if s.Active.ID != first.ID || s.Rooted || !equal(before, routes.file) {
					t.Fatal(s)
				}
				must(t, m.Activate(ctx, name, second.ID, "local", 1))
			}
			routes.reloads = 0
			must(t, m.Rollback(ctx, name, 2))
			s, err = m.recorded(name)
			must(t, err)
			if s.Active.Folder != "" || s.Active.Digest != first.Digest || routes.reloads != 0 {
				t.Fatal(s.Active, routes.reloads)
			}
		})
	}
}
