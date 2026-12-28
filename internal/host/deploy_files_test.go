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
	"sync"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

const phpRepo = "ghcr.io/keelstead/php"

// deployLab has a site that runs its first files, and checks for the next ones.
type deployLab struct {
	*sourceLab
	first site.Site
	zip   string // The ID of the last one.
}

func page(text string, more map[string]string) map[string]string {
	files := map[string]string{"public/index.php": text, "storage/logs/.keep": "", "bootstrap/cache/.keep": ""}
	for name, v := range more {
		files[name] = v
	}
	return files
}

// newDeployLab may give the site commands that create files. Nothing runs them.
func newDeployLab(t *testing.T, commands ...site.Command) *deployLab {
	t.Helper()
	x := &deployLab{sourceLab: newSourceLab(t)}
	x.domain = "shop.test"
	_, err := x.Create(site.Spec{Domain: x.domain, Type: "php", Health: "/", Port: 8080})
	must(t, err)
	must(t, x.Authorize(x.domain, phpRepo))
	c := x.zipped(t, page("one", nil))
	r := commitOf(t, x.SiteManager, "unused")
	image, err := x.phpImage("8.5")
	must(t, err)
	r.Image, r.Tree.Files = image.Image, x.prepared(t)[0].Files
	r.Tree.Name, r.Tree.Commands = c.File, site.EncodeCommands(commands)
	x.tools.fileCommands = func(context.Context, *inventory.Store, fileRun) error { return nil }
	x.first = x.deploy(r)
	return x
}

// zipped checks a ZIP for the site.
func (x *deployLab) zipped(t *testing.T, files map[string]string) management.FileCheck {
	t.Helper()
	x.zip = x.upload(t, zipFiles(t, files))
	c := x.checked(t, x.now().ID, management.CheckInput{Source: "files", Upload: x.zip})
	if c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	return c
}

func (x *deployLab) review(t *testing.T, in management.Selection) management.DeploymentPlan {
	t.Helper()
	p, _, err := x.ManagementDeployment(t.Context(), x.now().ID, "update", in)
	must(t, err)
	return p
}

func (x *deployLab) refused(t *testing.T, in management.Selection, code string) {
	t.Helper()
	if _, _, err := x.ManagementDeployment(t.Context(), x.now().ID, "update", in); planCode(err) != code {
		t.Fatalf("%v instead of %s", err, code)
	}
}

func TestDeployFiles(t *testing.T) {
	x := newDeployLab(t)
	migrations := map[string]string{"database/migrations/2.php": "x", ".env.example": "APP_NAME=\nMAIL_HOST=\n", ".env": "X=1"}
	c := x.zipped(t, page("two", migrations))
	in := management.Selection{Prepared: c.ID, Backup: true}
	p := x.review(t, in)
	v := p.Project
	if v == nil || v.ID != c.ID || v.File != "shop.zip" || v.Files != c.Files || !slices.Equal(v.Migrations, []string{"database/migrations/2.php"}) ||
		!slices.Equal(noticeOf(*v, "variables_missing"), []string{"APP_NAME", "MAIL_HOST"}) || !slices.Equal(noticeOf(*v, "left_out"), []string{".env"}) {
		t.Fatalf("%+v", v)
	}
	image, err := x.phpImage("8.5")
	must(t, err)
	want := x.prepared(t)[0]
	if p.Release != strings.Split(image.Image, "@")[1] || p.CurrentPHP != "8.5" || v.PHP != "8.5" || !p.WithoutFiles ||
		p.CurrentCode.Files != x.first.Active.Tree.Files || *p.TargetCode != (management.Code{Files: want.Files, Origin: "zip", Name: "shop.zip"}) ||
		!slices.Equal(p.Folders, []management.WritableFolder{{Path: "bootstrap/cache", Kind: "version"}, {Path: "storage", Kind: "kept"}}) {
		t.Fatalf("%+v", p)
	}
	// A name that is saved meanwhile is no longer missing, and is another plan.
	must(t, x.set("APP_NAME"))
	if after := x.review(t, in); after.Plan == p.Plan || !slices.Equal(noticeOf(*after.Project, "variables_missing"), []string{"MAIL_HOST"}) {
		t.Fatalf("%+v", after.Project)
	}

	j, r := reviewDeployment(t, x.SiteManager, x.now(), "update", in)
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if out.State != agent.Success || x.Recover(j) != out {
		t.Fatal(out)
	}
	s := x.now()
	if s.Revision != 2 || s.Candidate.Open() || s.Active.Image != image.Image || s.Active.Folder != "public" {
		t.Fatalf("%+v", s.Active)
	}
	if got := s.Active.Tree.Choice(); got != (site.Tree{Files: want.Files, Folders: x.first.Active.Tree.Folders, Origin: "zip", Name: "shop.zip"}) {
		t.Fatalf("%+v", got)
	}
	saved := attemptsOf(t, x.SiteManager, j.ID)
	if len(saved) != 1 || saved[0].State != "complete" {
		t.Fatal(saved)
	}
	// The backup says itself what it lacks.
	receipts, err := x.localReceipts(s.ServerID)
	must(t, err)
	if len(receipts) == 0 || receipts[0].ID != saved[0].Archive || !slices.Equal(receipts[0].WithoutFiles, []string{x.domain}) {
		t.Fatalf("%+v", receipts)
	}
	// Somebody who asks for a backup of the site expects all of it.
	if _, err := x.Backup(t.Context(), x.domain, "test"); planCode(err) != string(site.FilesUnsaved) {
		t.Fatal(err)
	}
	// The ZIP has done its work. The one of another check stays.
	if _, err := x.Upload(t.Context(), x.zip); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	// The next review compares with these files.
	again := x.zipped(t, page("three", migrations))
	if p = x.review(t, management.Selection{Prepared: again.ID}); len(p.Project.Migrations) != 0 || p.WithoutFiles || p.CurrentCode.Files != want.Files {
		t.Fatalf("%+v", p)
	}
}

// What the operator approved is exactly what goes online, or nothing is.
func TestDeployFilesChanged(t *testing.T) {
	x := newDeployLab(t)
	run := func(change func(management.FileCheck), code string) {
		t.Helper()
		before := x.now()
		c := x.zipped(t, page("next", nil))
		in := management.Selection{Prepared: c.ID, Backup: true}
		j, r := reviewDeployment(t, x.SiteManager, before, "update", in)
		change(c)
		if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || out.Info != code || x.Recover(j).State != agent.Failed {
			t.Fatal(out)
		}
		if now := x.now(); now.Revision != before.Revision || now.Active != before.Active || now.Candidate.Open() || len(attemptsOf(t, x.SiteManager, j.ID)) != 0 {
			t.Fatalf("%+v", now)
		}
	}
	const stale = "prepared_changed"
	run(func(management.FileCheck) {
		x.zipped(t, page("newer", nil))
		x.zipped(t, page("newest", nil))
	}, stale)
	run(func(c management.FileCheck) { x.expire(t, c.ID) }, stale)
	run(func(management.FileCheck) { x.source(t, site.Source{Folder: "api"}) }, stale)
	x.source(t, site.Source{})
	damaged := ""
	run(func(management.FileCheck) {
		files := x.prepared(t)[0].Files
		app, err := tree.Dir(x.host.treeRoot(), files)
		must(t, err)
		damaged = filepath.Join(app, "public/index.php")
		must(t, os.Chmod(damaged, 0644))
		must(t, os.WriteFile(damaged, []byte("evil"), 0644))
	}, stale)
	// The same check for another version of the site needs a new review.
	run(func(management.FileCheck) {
		must(t, x.set("NEW"))
	}, "stale_plan")
	x.refused(t, management.Selection{Prepared: "11111111-1111-4111-8111-111111111111"}, stale)
	x.refused(t, management.Selection{Digest: updateDigest}, string(site.FilesOnly))
}

func (x *sourceLab) set(name string) error {
	_, err := x.ChangeSettings(x.domain, map[string]site.Setting{name: {Value: "1"}})
	return err
}

func (x *sourceLab) expire(t *testing.T, id string) {
	t.Helper()
	x.sql(t, "UPDATE prepared_files SET created_at=datetime('now','-1441 minutes') WHERE id=?", id)
}

// What the history shows of a version comes from its check and from nowhere else.
func TestDeployFilesOrigin(t *testing.T) {
	x := newDeployLab(t)
	deploy := func(id string, want site.Tree) {
		t.Helper()
		row := x.prepared(t)[0]
		if row.ID != id {
			t.Fatal(row)
		}
		// The source of the site says nothing about files that are here already.
		in := management.Selection{Prepared: id, Label: "another"}
		if p := x.review(t, in); p.TargetCode.Origin != want.Origin || p.TargetCode.Revision != want.Revision || p.TargetCode.Name != want.Name {
			t.Fatalf("%+v", p.TargetCode)
		}
		want.Files, want.Folders = row.Files, x.first.Active.Tree.Folders
		if got := applyDeployment(t, x.SiteManager, x.now(), "update", in).Active.Tree.Choice(); got != want {
			t.Fatalf("%+v instead of %+v", got, want)
		}
	}
	x.hub.Repo("acme/shop", false)
	commit := x.hub.Push("acme/shop", "one", page("from GitHub", nil))
	x.source(t, site.Source{Repository: "acme/shop", Branch: "main"})
	deploy(x.zipped(t, page("from a ZIP", nil)).ID, site.Tree{Origin: "zip", Name: "shop.zip"})
	c := x.checked(t, x.now().ID, management.CheckInput{Source: "git"})
	deploy(c.ID, site.Tree{Origin: "github", Revision: commit, Name: "acme/shop"})
	data, sent := zipFiles(t, page("from CI", nil)), strings.Repeat("c", 40)
	got, err := x.PrepareFiles(t.Context(), x.domain, FileSource{Origin: "ci", Revision: sent, Size: int64(len(data)), SHA256: sumOf(data)}, bytes.NewReader(data))
	must(t, err)
	deploy(got.ID, site.Tree{Origin: "ci", Revision: sent})
	// The commit that CI named is not one that GitHub had for this site.
	if online, err := x.online(t, sent, commit); err != nil || online[0] || !online[1] {
		t.Fatal(online, err)
	}
}

func (x *sourceLab) online(t *testing.T, commits ...string) (out []bool, err error) {
	t.Helper()
	id := x.now().ID
	for _, c := range commits {
		err = errors.Join(err, x.inventoryContext(t.Context(), false, func(db *inventory.Store, _ inventory.Server) error {
			was, e := db.WasOnline(t.Context(), id, "acme/shop", c)
			out = append(out, was)
			return e
		}))
	}
	return
}

// The check can go away while the backup runs. Then nothing starts.
func TestDeployFilesGoneMeanwhile(t *testing.T) {
	x := newDeployLab(t)
	c := x.zipped(t, page("two", nil))
	j, r := reviewDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: c.ID, Backup: true})
	creates, images := x.docker.creates, x.tools.images
	gone := false
	x.tools.images = func() []engine.PHPImage {
		if list := attemptsOf(t, x.SiteManager, j.ID); !gone && len(list) == 1 && list[0].State == "complete" {
			gone = true
			x.sql(t, "DELETE FROM prepared_files")
		}
		return images()
	}
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); !gone || out.State != agent.Failed || out.Info != "prepared_changed" {
		t.Fatal(gone, out)
	}
	if s := x.now(); s.Revision != 1 || s.Candidate.Open() || x.docker.creates != creates {
		t.Fatalf("%+v", s)
	}
}

// The agent and a terminal deploy two checks at the same moment. One of them is
// online afterwards, whole, and the other one says that something changed.
func TestTwoDeploymentsAtOnce(t *testing.T) {
	x := newDeployLab(t)
	for _, name := range []string{"left", "right"} {
		x.zipped(t, page(name, nil))
	}
	ready := x.prepared(t)
	outs := make([]agent.Result, 2)
	var group sync.WaitGroup
	for i, p := range ready {
		j, r := reviewDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: p.ID, Backup: true})
		group.Go(func() {
			for outs[i] = x.Execute(t.Context(), j, r, func() bool { return true }); outs[i].State == "waiting"; {
				time.Sleep(20 * time.Millisecond)
				outs[i] = x.Execute(t.Context(), j, r, func() bool { return true })
			}
		})
	}
	group.Wait()
	won := slices.IndexFunc(outs, func(r agent.Result) bool { return r.State == agent.Success })
	if won < 0 || outs[1-won].State != agent.Failed {
		t.Fatal(outs)
	}
	if s := x.now(); s.Revision != 2 || s.Active.Tree.Files != ready[won].Files || s.Candidate.Open() {
		t.Fatalf("%v %+v", outs, s)
	}
}
