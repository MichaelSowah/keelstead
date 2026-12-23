// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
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
	if _, err = m.LaunchFolder(ctx, stageSource, sourceImage, choose("web"), 1); !errors.Is(err, agent.Refusal("folder_upgrade")) || !errors.Is(err, inventory.ErrFolderSchema) {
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
