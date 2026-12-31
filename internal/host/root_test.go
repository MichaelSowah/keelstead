// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

func refusedFolder(t *testing.T, m SiteManager, domain, folder string, revision int64, code site.FolderError) {
	t.Helper()
	before := read(t, m.host.database())
	_, err := m.ChangeFolder(t.Context(), domain, folder, revision)
	if !errors.Is(err, code) || !errors.Is(err, agent.Refusal(code)) {
		t.Fatalf("%q: %v", folder, err)
	}
	if !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal("refusal changed the inventory", code)
	}
}

func TestChangeContainerFolder(t *testing.T) {
	ctx := t.Context()
	m, d := folderLab(t, "docker", "")
	refusedFolder(t, m, stageSource, "", 1, site.FolderSame)
	refusedFolder(t, m, stageSource, ".", 1, site.FolderSame) // The same directory.
	for _, revision := range []int64{0, 2} {
		if _, err := m.ChangeFolder(ctx, stageSource, "web", revision); err == nil || !strings.Contains(err.Error(), "revision changed") {
			t.Fatal(revision, err)
		}
	}
	if _, err := m.ChangeFolder(ctx, stageTarget, "web", 0); err == nil || !strings.Contains(err.Error(), "activate a release") {
		t.Fatal("changed the folder of a site without a release", err)
	}
	c, err := m.ChangeFolder(ctx, stageSource, "web", 1)
	must(t, err)
	if c.Image != sourceImage || c.Folder != "web" || c.Step != "ready" || len(d.checked) != 1 || d.checked[0] != "web" {
		t.Fatal(c.Candidate, d.checked)
	}
	again, err := m.ChangeFolder(ctx, stageSource, "web", 1)
	must(t, err)
	if again.ID != c.ID {
		t.Fatal("replaced an identical candidate")
	}
	if _, err = m.ChangeFolder(ctx, stageSource, "public", 1); err == nil || !strings.Contains(err.Error(), c.ID) {
		t.Fatal(err)
	}
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 1))
	refusedFolder(t, m, stageSource, "web", 2, site.FolderSame)
	c, err = m.ChangeFolder(ctx, stageSource, "", 2)
	must(t, err)
	if c.Folder != "" || c.Image != sourceImage {
		t.Fatal(c.Candidate)
	}
}

func TestChangeStaticFolder(t *testing.T) {
	ctx := t.Context()
	m, _, routes := staticFolderLab(t)
	const name = "web.test"
	_, err := m.Create(site.Spec{Domain: name, Type: "static", Health: "/"})
	must(t, err)
	src := folderBundle(t)
	c, err := m.Prepare(ctx, name, "static", src, 0, false)
	must(t, err)
	must(t, m.Activate(ctx, name, c.ID, "local", 0))
	s, err := m.recorded(name)
	must(t, err)
	// The bundle is already on the server.
	must(t, os.RemoveAll(src))
	refusedFolder(t, m, name, ".", 1, site.FolderSame)
	refusedFolder(t, m, name, "missing", 1, site.FolderMissing)
	refusedFolder(t, m, name, "empty", 1, site.FolderIndex)
	next, err := m.ChangeFolder(ctx, name, "dist", 1)
	must(t, err)
	if next.Digest != s.Active.Digest || next.Folder != "dist" || next.IndexHash == s.Active.IndexHash {
		t.Fatal(next.Candidate)
	}
	routes.reloads = 0
	must(t, m.Activate(ctx, name, next.ID, "local", 1))
	if routes.reloads != 1 {
		t.Fatal(routes.reloads)
	}
	dir, err := static.Directory(m.host.publicRoot(), s.ID, s.Active.Digest)
	must(t, err)
	must(t, os.Chmod(dir+"/public/index.html", 0600))
	must(t, os.WriteFile(dir+"/public/index.html", []byte("other"), 0600))
	if _, err = m.ChangeFolder(ctx, name, "", 2); err == nil {
		t.Fatal("served a damaged bundle")
	}
}

func TestChangeProxyFolder(t *testing.T) {
	ctx := t.Context()
	m, _, _ := staticFolderLab(t)
	l := &fileLab{T: t, SiteManager: m}
	const name = "api.test"
	_, err := m.Create(site.Spec{Domain: name, Type: "proxy", Health: "/ready"})
	must(t, err)
	live, dir := l.upstream(name, false), assetBundle(t, "one")
	l.deploy(name, live, nil, nil, 0)
	refusedFolder(t, m, name, "web", 1, site.FolderFiles)
	s := l.deploy(name, live, &dir, nil, 1)
	refusedFolder(t, m, name, "missing", 2, site.FolderMissing)
	refusedFolder(t, m, name, "admin", 2, site.FolderHealth)
	l.down.Store(true)
	if _, err = m.ChangeFolder(ctx, name, "web", 2); err == nil {
		t.Fatal("ignored failed readiness")
	}
	l.down.Store(false)
	must(t, m.cleanVersions(ctx)) // Keeps the files of a proxy.
	c, err := m.ChangeFolder(ctx, name, "web", 2)
	must(t, err)
	if c.Files != s.Active.Files || c.Origin != s.Active.Origin || c.Digest != s.Active.Digest || c.Served != (static.Served{Files: 2, Bytes: 7}) {
		t.Fatal(c)
	}
}

func TestPreviewFolder(t *testing.T) {
	m, d := folderLab(t, "php", "test")
	creates := d.creates
	plan, err := m.Preview(stageSource, sourceImage, choose("public"))
	must(t, err)
	if plan.Folder != "public" || len(d.checked) != 0 || d.creates != creates {
		t.Fatal(plan.Folder, d.checked, d.creates)
	}
	if _, err = m.Preview(stageSource, sourceImage, choose("/public")); err == nil || !strings.Contains(err.Error(), "leading slash") {
		t.Fatal(err)
	}
	c, err := m.LaunchFolder(t.Context(), stageSource, sourceImage, choose("web"), 1)
	must(t, err)
	must(t, m.Activate(t.Context(), stageSource, c.ID, "local", 1))
	plan, err = m.Preview(stageSource, sourceImage, nil)
	must(t, err)
	if plan.Folder != "web" {
		t.Fatal("a later deployment keeps the folder", plan.Folder)
	}
}
