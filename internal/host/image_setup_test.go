// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func TestDockerSetup(t *testing.T) {
	h := emptyBoxLab(t)
	h.id = uuid.NewString()
	form := imageForm("/var/lib/gitea", "/etc/gitea")
	form.Start, form.Database, form.Daily = "gitea web", true, "02:00"
	form.Variables = []management.SetupVariable{{Name: "APP_SECRET", Value: setupPassword, Secret: true}}
	p, j, r := h.review(t, h.id, "setup", form)
	if len(p.Folders) != 2 || p.Folders[0].Path != "/var/lib/gitea" || p.Start != "gitea web" || p.StartChange != nil || p.Interrupts || len(management.Requires(p)) != 0 {
		t.Fatalf("%+v", p)
	}
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	s := h.settled(t)
	if !s.Managed || !s.OwnImage.Clients || s.Overlap || s.MemoryLimit() != 512 || s.Active.Tree.StartLine() != "gitea web" || s.Repository != stageRepo {
		t.Fatalf("%+v", s)
	}
	if url := envValue(t, h.docker.env, "DATABASE_URL"); !strings.HasPrefix(url, "postgresql://") || envValue(t, h.docker.env, "DB_HOST") == "" {
		t.Fatal("names of the database")
	}
	if envValue(t, h.docker.env, "APP_SECRET") != setupPassword {
		t.Fatal("lost a variable")
	}

	// What the pages of the site show.
	d, err := h.ManagementRelease(t.Context(), h.id, 1)
	must(t, err)
	if !slices.Equal(d.Artifact.Kept, []string{"/etc/gitea", "/var/lib/gitea"}) || d.Start != "gitea web" {
		t.Fatalf("%+v", d.Artifact)
	}
	page, err := h.ManagementFolders(t.Context(), h.id)
	must(t, err)
	if len(page.Folders) != 2 || page.Reason != "" {
		t.Fatalf("%+v", page)
	}
	if v := h.image(t); v == nil || *v != (management.ImageModel{Start: "gitea web", StopsFirst: true}) {
		t.Fatalf("%+v", v)
	}
}

func (h *boxLab) image(t *testing.T) (v *management.ImageModel) {
	t.Helper()
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) (err error) {
		v, err = imageModel(db, h.now(t))
		return
	}))
	return
}

// An image that needs more folders says which one, and the setup goes on with it.
func TestDockerSetupContinues(t *testing.T) {
	h := emptyBoxLab(t)
	h.id = uuid.NewString()
	h.docker.pull = func() error {
		s := h.now(t)
		list, err := s.Candidate.WritableFolders()
		must(t, err)
		if !slices.ContainsFunc(list, func(f site.Folder) bool { return f.Path == "/data" }) {
			return site.VolumeError{Path: "/data"}
		}
		return nil
	}
	j, out := h.run(t, h.id, "setup", imageForm())
	if out.State != agent.Failed || out.Info != "volume_missing" {
		t.Fatal(out)
	}
	if _, tried, err := h.ManagementRuntime(t.Context(), j.ID); err != nil || tried.Folder != "/data" {
		t.Fatalf("%+v %v", tried, err)
	}
	line := "node server.js"
	p, j, r := h.review(t, h.id, "setup-continue", &management.Setup{Writable: []management.WritableFolder{{Path: "/data", Kind: "kept"}}, Start: line})
	if len(p.Folders) != 1 || p.Start != line {
		t.Fatalf("%+v", p)
	}
	if out = h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	if s := h.settled(t); s.Active.Tree.StartLine() != line {
		t.Fatalf("%+v", s.Active.Tree)
	}
}

// A Docker site from before these choices changes nothing by itself. It takes
// part once somebody saves folders for it, and keeps its names for a database.
func TestOlderDockerSite(t *testing.T) {
	h := emptyBoxLab(t)
	s, err := h.SiteManager.Create(site.Spec{Domain: boxDomain, Type: "docker", Health: "/", Port: 8080})
	must(t, err)
	h.id = s.ID
	must(t, h.Authorize(boxDomain, stageRepo))
	c, err := h.Launch(t.Context(), boxDomain, imageOf(updateDigest), 0)
	must(t, err)
	must(t, h.Activate(t.Context(), boxDomain, c.ID, "local", 0))
	if s = h.settled(t); s.Managed || s.Active.Listed() || s.Active.HasContents() || s.StartTime() != site.ReadyTime {
		t.Fatalf("%+v", s)
	}
	// Two versions at once, as ever.
	if out := h.do(t, "update", management.Selection{Digest: secondDigest}); out.State != agent.Success {
		t.Fatal(out)
	}
	if v := h.box.change(nil); len(v.Both) != 1 {
		t.Fatal(v.Both)
	}
	h.box.change(func(v *boxState) { v.Both = nil })
	if v := h.image(t); v == nil || *v != (management.ImageModel{}) {
		t.Fatalf("%+v", v)
	}

	rows := []management.WritableFolder{{Path: "/data", Kind: "kept"}}
	if out := h.do(t, management.SaveFolders, management.Selection{Folders: rows}); out.State != agent.Success {
		t.Fatal(out)
	}
	if s = h.settled(t); !s.Managed || s.OwnImage.Clients || s.Active.Listed() {
		t.Fatalf("%+v", s)
	}
	p, _, err := h.ManagementDeployment(t.Context(), h.id, "update", management.Selection{Digest: thirdDigest})
	must(t, err)
	if !p.Interrupts || len(p.Folders) != 1 || p.Folders[0].Used {
		t.Fatalf("%+v", p)
	}
	if out := h.do(t, "update", management.Selection{Digest: thirdDigest}); out.State != agent.Success {
		t.Fatal(out)
	}
	if s = h.settled(t); !s.Active.Listed() {
		t.Fatalf("%+v", s.Active)
	}
	// The version without folders comes back. Its data stays.
	r, _, err := h.ManagementRollback(t.Context(), h.id)
	must(t, err)
	must(t, h.Rollback(t.Context(), boxDomain, r.CurrentRevision))
	h.box.change(func(v *boxState) { v.Both = nil }) // They share no folder.
	if s = h.settled(t); s.Active.Listed() {
		t.Fatalf("%+v", s.Active)
	}
	if _, err = os.Stat(filepath.Join(h.host.sites, s.ID, s.ID, "kept/+data")); err != nil {
		t.Fatal(err)
	}
}

func TestDockerNeedsInventory(t *testing.T) {
	h := setupHostLab(t, 38)
	form := imageForm("/data")
	form.Environment = uuid.NewString()
	if _, _, err := h.ManagementDeployment(t.Context(), form.Environment, "setup", management.Selection{Draft: uuid.NewString(), Setup: form}); !errors.Is(err, agent.Refusal("docker_upgrade")) {
		t.Fatal(err)
	}
	s, err := h.SiteManager.Create(site.Spec{Domain: boxDomain, Type: "docker", Health: "/", Port: 8080})
	must(t, err)
	page, err := h.ManagementFolders(t.Context(), s.ID)
	must(t, err)
	if page.Reason == "" {
		t.Fatalf("%+v", page)
	}
	line := "node x.js"
	if _, _, err = h.ManagementDeployment(t.Context(), s.ID, "runtime", management.Selection{Start: &line, Restart: true}); err == nil {
		t.Fatal("took a start command")
	}
}

// Only a Docker site has these settings, and a command must be one.
func TestStartCommandRefused(t *testing.T) {
	h := newBoxLab(t, "/data")
	for line, code := range map[string]string{"sh -c 'x'": string(site.StartShell), "node 'x": string(site.StartInvalid)} {
		if _, _, err := h.ManagementDeployment(t.Context(), h.id, "runtime", management.Selection{Start: &line, Restart: true}); planCode(err) != code {
			t.Error(line, err)
		}
	}
	line, on := "node x.js", true
	if p, _, err := h.ManagementDeployment(t.Context(), h.id, "runtime", management.Selection{Start: &line, Restart: true}); err != nil || !p.Interrupts || p.StartChange == nil || !slices.Contains(management.Requires(p), "password") {
		t.Fatalf("%+v %v", p, err)
	}
	other, _ := commandsLabAt(t, 39)
	s, err := other.recorded("store.test")
	must(t, err)
	if _, _, err = other.ManagementDeployment(t.Context(), s.ID, "runtime", management.Selection{Start: &line, Restart: true}); planCode(err) != "invalid" {
		t.Error(err)
	}
	if _, _, err = other.ManagementDeployment(t.Context(), s.ID, management.SaveOverlap, management.Selection{Overlap: &on}); planCode(err) != "invalid" {
		t.Error(err)
	}
}

// A staging copy has its own folders, names and limits like production, and
// gives its version back to it.
func TestDockerStaging(t *testing.T) {
	h := newBoxLab(t, "/data")
	prod := h.settled(t)
	in := management.Selection{StageDomain: stageTarget}
	prod = applyDeployment(t, h.SiteManager, prod, "stage-prepare", in)
	facts, err := h.ManagementStaging(t.Context(), prod.ID)
	must(t, err)
	in.Baseline = facts.BaselineID
	applyDeployment(t, h.SiteManager, prod, "stage-create", in)
	stage := func() site.Site {
		s, err := h.recorded(stageTarget)
		must(t, err)
		return s
	}
	st := applyDeployment(t, h.SiteManager, stage(), "stage-approve-repository", management.Selection{Repository: prod.Repository})
	if !st.Managed || st.Overlap != prod.Overlap || st.OwnImage.Clients != prod.OwnImage.Clients || st.MemoryLimit() != 512 {
		t.Fatalf("%+v", st)
	}
	p, _, err := h.ManagementDeployment(t.Context(), st.ID, "stage-launch", management.Selection{Digest: updateDigest})
	must(t, err)
	if len(p.Folders) != 1 || p.Interrupts {
		t.Fatalf("%+v", p)
	}
	st = applyDeployment(t, h.SiteManager, st, "stage-launch", management.Selection{Digest: updateDigest})
	st = applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	contents, err := st.Active.SavedContents()
	must(t, err)
	if len(contents.Mounts) != 1 || !strings.Contains(contents.Mounts[0].Source, st.ID) {
		t.Fatalf("%+v", contents)
	}

	// From now on a new version goes online at once.
	if p, _, err = h.ManagementDeployment(t.Context(), st.ID, "stage-launch", management.Selection{Digest: secondDigest}); err != nil || !p.Interrupts {
		t.Fatalf("%+v %v", p, err)
	}
	j, r := reviewDeployment(t, h.SiteManager, st, "stage-launch", management.Selection{Digest: secondDigest})
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	if st = stage(); st.Candidate.Open() || st.Active.Image != imageOf(secondDigest) {
		t.Fatalf("%+v", st)
	}
	if v := h.box.change(nil); len(v.Both) != 0 {
		t.Fatal(v.Both)
	}
	quickStart(t)
	h.box.change(func(v *boxState) { v.Dies = map[string]string{imageOf(thirdDigest): ""} })
	j, r = reviewDeployment(t, h.SiteManager, st, "stage-launch", management.Selection{Digest: thirdDigest})
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || out.Info != "container_stopped" {
		t.Fatal(out)
	}
	if now := stage(); now.Candidate.Open() || now.Active.ID != st.Active.ID || h.box.change(nil).Boxes[st.Active.ID].State != "running" {
		t.Fatalf("%+v", now)
	}

	prod = h.now(t)
	review, _, err := h.ManagementDeployment(t.Context(), prod.ID, "stage-promote", management.Selection{})
	must(t, err)
	if !review.Interrupts || len(review.Folders) != 1 {
		t.Fatalf("%+v", review)
	}
	j, r = reviewDeployment(t, h.SiteManager, prod, "stage-promote", management.Selection{})
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	after := h.now(t)
	if after.Active.Image != imageOf(secondDigest) || after.Active.Tree.Folders != prod.Active.Tree.Folders || after.Candidate.Open() {
		t.Fatalf("%+v", after)
	}
	contents, err = after.Active.SavedContents()
	must(t, err)
	if v := h.box.change(nil); len(v.Both) != 0 || !strings.Contains(contents.Mounts[0].Source, after.ID) {
		t.Fatal(v.Both, contents)
	}
}

// The data of the kept folders is in the backup of the site.
func TestDockerBackup(t *testing.T) {
	h := newBoxLab(t, "/data")
	s := h.settled(t)
	must(t, os.WriteFile(filepath.Join(h.host.sites, s.ID, s.ID, "kept/+data/app.db"), []byte("rows"), 0600))
	one, _, data := openBackup(t, h.SiteManager, h.key, boxDomain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	key := read(t, h.host.key())

	other := emptyBoxLab(t)
	var plan ImportPlan
	var err error
	for range 2 {
		plan, err = other.RestoreSite(t.Context(), one.ID, path, "copy.test", plan.Confirmation, bytes.NewReader(key))
		must(t, err)
	}
	got, err := other.recorded("copy.test")
	must(t, err)
	if !got.Managed || got.Active.Tree.Folders != s.Active.Tree.Folders && got.Candidate.Tree.Folders != s.Active.Tree.Folders {
		t.Fatalf("%+v", got)
	}
	if raw := string(read(t, filepath.Join(other.host.sites, got.ID, got.ID, "kept/+data/app.db"))); raw != "rows" {
		t.Fatal(raw)
	}
	older := setupHostLab(t, 38)
	if _, err = older.RestoreSite(t.Context(), one.ID, path, "copy.test", "", bytes.NewReader(key)); !errors.Is(err, site.ImageUpgrade) || !strings.Contains(err.Error(), "--to=39 first") {
		t.Fatal(err)
	}
}

type describedImage struct {
	*lookupDocker
	found engine.Description
	fail  error
}

func (d describedImage) Describe(context.Context, string, string) (engine.Description, error) {
	return d.found, d.fail
}

func TestImageDescription(t *testing.T) {
	m, base := deploymentLab(t)
	d := describedImage{lookupDocker: &lookupDocker{testDocker: base}}
	m.connect = func() (candidateEngine, error) { return d, nil }
	d.found = engine.Description{Ports: []int{3000}, Folders: []string{"/data"}, Start: "/start", Administrator: true}
	got, err := m.ManagementImage(t.Context(), "nginx:alpine")
	must(t, err)
	if got.Port != 3000 || got.Ports != nil || !slices.Equal(got.Folders, []string{"/data"}) || got.Start != "/start" || !got.Administrator {
		t.Fatalf("%+v", got)
	}
	d.found = engine.Description{Ports: []int{22, 3000}}
	if got, err = m.ManagementImage(t.Context(), "nginx:alpine"); err != nil || got.Port != 0 || len(got.Ports) != 2 || got.Folders == nil {
		t.Fatalf("%+v %v", got, err)
	}
	// Without a description the form still works.
	d.fail = engine.ErrRegistry
	if got, err = m.ManagementImage(t.Context(), "nginx:alpine"); err != nil || got.Digest != updateDigest || got.Folders != nil {
		t.Fatalf("%+v %v", got, err)
	}
	d.fail = engine.ErrImagePlatform
	if _, err = m.ManagementImage(t.Context(), "nginx:alpine"); !errors.Is(err, agent.Refusal("wrong_platform")) {
		t.Fatal(err)
	}
}

// The terminal has the same settings, and one command for a new version.
func TestDockerInTerminal(t *testing.T) {
	quickStart(t)
	h := newBoxLab(t, "/data")
	on := true
	v, err := h.ImageSettings(t.Context(), boxDomain, ImageChoice{Folders: []string{"/data", "/config"}})
	must(t, err)
	if !slices.Equal(v.Folders, []string{"/data", "/config"}) && !slices.Equal(v.Folders, []string{"/config", "/data"}) || !v.StopsFirst {
		t.Fatalf("%+v", v)
	}
	if _, err = h.ImageSettings(t.Context(), boxDomain, ImageChoice{Folders: []string{"/etc"}}); !errors.Is(err, site.FoldersInvalid) {
		t.Fatal(err)
	}
	must(t, h.DeployImage(t.Context(), boxDomain, imageOf(secondDigest), nil, 1))
	if s := h.settled(t); s.Revision != 2 || !strings.Contains(s.Active.Tree.Folders, "/config") {
		t.Fatalf("%+v", s)
	}
	h.says(imageOf(thirdDigest), "")
	if err = h.DeployImage(t.Context(), boxDomain, imageOf(thirdDigest), nil, 2); !errors.Is(err, errStoppedItself) {
		t.Fatal(err)
	}
	h.settled(t)
	must(t, h.ChangeStart(t.Context(), boxDomain, "node x.js", 2))
	h.settled(t)
	if v, err = h.ImageSettings(t.Context(), boxDomain, ImageChoice{Overlap: &on}); err != nil || !v.Overlap || v.StopsFirst || v.Start != "node x.js" {
		t.Fatalf("%+v %v", v, err)
	}
}
