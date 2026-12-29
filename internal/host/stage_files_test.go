// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const filesStage = "stage.test"

// staged makes a staging copy of the site without starting anything in it. The
// images of Keelstead need no approval of their own there.
func (x *deployLab) staged(t *testing.T) site.Site {
	t.Helper()
	in := management.Selection{StageDomain: filesStage}
	prod := applyDeployment(t, x.SiteManager, x.now(), "stage-prepare", in)
	facts, err := x.ManagementStaging(t.Context(), prod.ID)
	must(t, err)
	in.Baseline = facts.BaselineID
	applyDeployment(t, x.SiteManager, prod, "stage-create", in)
	st := x.stage(t)
	if st.Repository == "" || st.Repository != prod.Repository {
		t.Fatalf("%q instead of %q", st.Repository, prod.Repository)
	}
	return st
}

func (x *deployLab) stage(t *testing.T) site.Site {
	t.Helper()
	s, err := x.recorded(filesStage)
	must(t, err)
	return s
}

func (x *deployLab) stageOnline(t *testing.T, in management.Selection) site.Site {
	t.Helper()
	st := applyDeployment(t, x.SiteManager, x.stage(t), "stage-launch", in)
	if !st.Candidate.Open() {
		t.Fatalf("%+v", st.Candidate)
	}
	return applyDeployment(t, x.SiteManager, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
}

func (x *deployLab) stageRefused(t *testing.T, in management.Selection, code string) {
	t.Helper()
	if _, _, err := x.ManagementDeployment(t.Context(), x.stage(t).ID, "stage-launch", in); planCode(err) != code {
		t.Fatalf("%v instead of %s", err, code)
	}
}

// Only an image of Keelstead's own list that runs a site from files brings its
// approval. An image that the owner chose is approved for staging by the owner.
func TestStagingApprovesOnlyKeelsteadsImages(t *testing.T) {
	x := newDeployLab(t)
	prod := x.now()
	copied := func() site.Site {
		t.Helper()
		b, err := x.CloneBaseline(prod.Domain, filesStage, prod.Revision, "")
		must(t, err)
		st, err := x.AllocateStaging(t.Context(), prod.Domain, filesStage, b.ID)
		must(t, err)
		if st.Repository != x.stage(t).Repository {
			t.Fatalf("%q", st.Repository)
		}
		return st
	}
	// The site runs an image that is not on the list.
	images := x.tools.images
	x.tools.images = func() []engine.PHPImage {
		return slices.DeleteFunc(images(), func(p engine.PHPImage) bool { return p.Image == prod.Active.Image })
	}
	if st := copied(); st.Repository != "" {
		t.Fatalf("%q", st.Repository)
	}
	// Another try finishes the same copy, and approves once.
	x.tools.images = images
	for range 2 {
		if st := copied(); st.Repository != prod.Repository {
			t.Fatalf("%q", st.Repository)
		}
	}
	// The same image without files is one that the owner chose.
	prod.Active.Tree = site.Tree{}
	if x.runsOwnImage(prod) {
		t.Fatal("approves a chosen image")
	}
}

// Files that were checked for the site can be tried in staging first, also as
// the first ones there. The promotion puts exactly these online.
func TestTryFilesInStaging(t *testing.T) {
	x := newDeployLab(t)
	prod := x.now()
	x.staged(t)
	c := x.zipped(t, page("two", map[string]string{"database/migrations/9.php": "x"}))
	in := management.Selection{Prepared: c.ID}
	p, _, err := x.ManagementDeployment(t.Context(), x.stage(t).ID, "stage-launch", in)
	must(t, err)
	if p.Project == nil || p.Project.ID != c.ID || len(p.Project.Migrations) != 1 || p.TargetCode == nil || p.TargetCode.Name != "shop.zip" || p.CurrentCode != nil {
		t.Fatalf("%+v", p)
	}
	st := x.stageOnline(t, in)
	want := st.Active.Tree.Choice()
	if want.Files == prod.Active.Tree.Files || want.Folders != prod.Active.Tree.Folders || st.Active.Folder != "public" || x.now().Active != prod.Active {
		t.Fatalf("%+v", st.Active)
	}
	// Staging has its own folders. They begin with the files that were sent.
	if st.Active.Tree.Key == prod.Active.Tree.Key || st.Active.Tree.Contents == prod.Active.Tree.Contents {
		t.Fatal("shares a folder with production")
	}
	j, r := reviewDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{})
	p, _, err = x.ManagementDeployment(t.Context(), prod.ID, "stage-promote", management.Selection{})
	must(t, err)
	if p.CurrentCode.Files != prod.Active.Tree.Files || p.TargetCode.Files != want.Files {
		t.Fatalf("%+v", p)
	}
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if out.State != agent.Success || x.Recover(j) != out {
		t.Fatal(out)
	}
	now := x.now()
	if now.Revision != 2 || now.Active.Tree.Choice() != want || now.Active.Tree.Key == st.Active.Tree.Key {
		t.Fatalf("%+v", now.Active)
	}
	if list, err := x.ManagementReleases(t.Context(), prod.ID, 5); err != nil || list[0].Action != "promote" || list[0].Code.Files != want.Files {
		t.Fatalf("%+v %v", list, err)
	}
	receipts, err := x.ManagementBackups(t.Context(), prod.ID)
	must(t, err)
	if len(receipts.Items) != 1 {
		t.Fatalf("%+v", receipts)
	}
}

// Docker did not remove the version of a promotion or of the staging copy. The
// next promotion and the next copy wait for that. Nobody can activate or discard
// such a version, so nobody is told to.
func TestPromotionWaitsForARemoval(t *testing.T) {
	for _, where := range []string{"production", "staging"} {
		x := newDeployLab(t)
		x.SiteManager = x.forAgent()
		prod := x.now()
		x.staged(t)
		x.stageOnline(t, management.Selection{Prepared: x.zipped(t, page("two", nil)).ID})
		docker := &awayDocker{setupDocker: x.docker}
		x.connect = func() (candidateEngine, error) { return docker, nil }
		s, op, in := prod, "stage-promote", management.Selection{}
		if where == "staging" {
			s, op, in = x.stage(t), "stage-launch", management.Selection{Prepared: x.zipped(t, page("three", nil)).ID}
		}
		j, r := reviewDeployment(t, x.SiteManager, s, op, in)
		docker.at = "web server"
		if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || planCode(agent.Refusal(out.Info)) != "removal_pending" {
			t.Fatal(where, out)
		}
		for op, in := range map[string]management.Selection{"stage-promote": {}, "stage-prepare": {StageDomain: "other.test"}} {
			if where == "staging" && op == "stage-prepare" {
				continue // It does not look at the copy.
			}
			if _, _, err := x.ManagementDeployment(t.Context(), prod.ID, op, in); planCode(err) != "removal_pending" {
				t.Errorf("%s, %s: %v", where, op, err)
			}
		}
		// The next look after Docker came back removes it.
		docker.at, docker.away = "", false
		if _, _, err := x.ManagementDeployment(t.Context(), prod.ID, "stage-promote", management.Selection{}); err != nil {
			t.Error(where, err)
		}
	}
}

// A promotion that cannot start its files or their commands ends with the
// reason, and production goes on. Damaged files are found before the backup.
func TestPromotionSaysWhatIsWrong(t *testing.T) {
	x := newDeployLab(t, oldCache)
	prod := x.now()
	x.staged(t)
	st := x.stageOnline(t, management.Selection{Prepared: x.zipped(t, page("two", nil)).ID})
	backups := func() int {
		t.Helper()
		list, err := x.BackupHistory()
		must(t, err)
		return len(list)
	}
	file := filepath.Join(x.host.treeRoot(), st.Active.Tree.Files, "app", "public", "index.php")
	good := read(t, file)
	damage := func(text []byte) {
		t.Helper()
		must(t, os.Chmod(file, 0600))
		must(t, os.WriteFile(file, text, 0600))
		must(t, os.Chmod(file, 0444))
	}
	try := func(code string, backup bool) {
		t.Helper()
		before := backups()
		j, r := reviewDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{})
		out := x.Execute(t.Context(), j, r, func() bool { return true })
		if out != (agent.Result{State: agent.Failed, Info: code}) || x.Recover(j) != out {
			t.Fatal(out)
		}
		if now := x.now(); now.Active != prod.Active || now.Revision != prod.Revision || now.Candidate.Open() {
			t.Fatalf("%+v", now)
		}
		if made := backups() > before; made != backup {
			t.Fatal(code, "backup", made)
		}
	}
	damage([]byte("<?php bad"))
	try("prepared_changed", false)
	damage(good)
	x.docker.deploy.did = fails(oldCache.Text, ended(3))
	try(string(site.FilesCommand), true)
	// The same for the files of a migration, which are made before it.
	x.save(t, x.domain, site.CommandSet{Commands: projectSet().Commands, Files: []site.Command{oldCache}})
	try(string(site.FilesCommand), true)
	x.docker.deploy.did = nil
	applyDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{})
}

// Commands that create files have numbers of their own, and always run.
func TestReviewNamesNoFileCommand(t *testing.T) {
	x := newDeployLab(t, oldCache)
	x.save(t, x.domain, site.CommandSet{Commands: projectSet().Commands, Files: []site.Command{oldCache}})
	in := management.Selection{Prepared: x.zipped(t, page("two", nil)).ID}
	applyDeployment(t, x.SiteManager, x.now(), "update", in)
	p := x.review(t, in)
	if len(p.Commands) != 3 {
		t.Fatalf("%+v", p.Commands)
	}
	for _, c := range p.Commands {
		if c.Finished == c.File {
			t.Fatalf("%+v", c)
		}
	}
}

// Without a check, staging starts like production, and a check that is gone or
// belongs to another site is refused before anything starts.
func TestStagingRepeatsFiles(t *testing.T) {
	x := newDeployLab(t, oldCache)
	prod := x.now()
	x.staged(t)
	// It repeats the version, whatever was saved since then.
	x.save(t, filesStage, fileSet(newCache))
	in := management.Selection{Digest: releaseDigest(prod.Active)}
	p, _, err := x.ManagementDeployment(t.Context(), x.stage(t).ID, "stage-launch", in)
	must(t, err)
	if p.TargetCode == nil || p.TargetCode.Files != prod.Active.Tree.Files || p.Project != nil || !slices.Equal(fileLines(p), []string{oldCache.Text}) || len(p.Writable) != 2 {
		t.Fatalf("%+v", p)
	}
	if st := x.stageOnline(t, in); st.Active.Tree.Choice() != prod.Active.Tree.Choice() {
		t.Fatalf("%+v", st.Active)
	}
	// The image alone has no code.
	x.stageRefused(t, in, string(site.FilesOnly))
	x.stageRefused(t, management.Selection{Prepared: uuid.NewString()}, "prepared_changed")
	c := x.zipped(t, page("two", nil))
	other, err := x.Create(site.Spec{Domain: "other.test", Type: "php", Health: "/", Port: 8080})
	must(t, err)
	foreign := x.checked(t, other.ID, management.CheckInput{Source: "files", Upload: x.zip})
	if foreign.State != "ready" {
		t.Fatalf("%+v", foreign)
	}
	x.stageRefused(t, management.Selection{Prepared: foreign.ID}, "prepared_changed")
	// Another check can come after the review.
	j, r := reviewDeployment(t, x.SiteManager, x.stage(t), "stage-launch", management.Selection{Prepared: c.ID})
	x.age(t, checkPrefix+c.ID)
	x.sql(t, "UPDATE prepared_files SET created_at='2020-01-01 00:00:00'")
	before := x.stage(t)
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || out.Info != "prepared_changed" || !x.stage(t).Equal(before) {
		t.Fatal(out)
	}
}

// A promotion whose agent is killed at any call to the engine before the switch
// ends by itself: nothing of it is left, production goes on, and the next one
// needs no terminal.
func TestPromotionIsKilled(t *testing.T) {
	for _, set := range []site.CommandSet{{Files: []site.Command{oldCache}}, {Commands: projectSet().Commands, Files: []site.Command{oldCache}}} {
		x := newDeployLab(t, oldCache)
		x.save(t, x.domain, set)
		prod := x.now()
		x.staged(t)
		x.stageOnline(t, management.Selection{Prepared: x.zipped(t, page("two", nil)).ID})
		connect := x.connect
		try := func(name string) {
			t.Helper()
			j, r := reviewDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{})
			x.killed(t, j, r)
			x.connect, x.docker.deploy.at, x.docker.starting = connect, nil, nil
			started := len(x.docker.deploy.started)
			out := x.Recover(j)
			if out.State != agent.Failed || x.Recover(j) != out || len(x.docker.deploy.started) != started {
				t.Fatal(name, out)
			}
			now := x.now()
			if now.Active != prod.Active || now.Revision != prod.Revision || now.Candidate.Open() || len(x.docker.deploy.runs) != 0 || x.planned(t) != 0 {
				t.Fatalf("%s: %+v", name, now)
			}
			if _, _, err := x.ManagementDeployment(t.Context(), prod.ID, "stage-promote", management.Selection{}); err != nil {
				t.Fatal(name, "the next one", err)
			}
		}
		for _, step := range []string{"create", "start", "ended", "output", "remove"} {
			x.docker.deploy.at = func(at, line string) {
				if at == step && line == oldCache.Text {
					panic("killed")
				}
			}
			try("file command " + step)
		}
		x.docker.starting = func() error { panic("killed") }
		try("web server")
		x.connect = func() (candidateEngine, error) { return bridgeDocker{x.docker, func() { panic("killed") }}, nil }
		try("before the switch")
		x.docker.deploy.at = nil
		if s := applyDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{}); s.Revision != 2 {
			t.Fatal(s.Revision)
		}
	}
}
