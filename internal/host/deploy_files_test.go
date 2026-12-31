// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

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

// newDeployLab may give the site commands that create files.
func newDeployLab(t *testing.T, commands ...site.Command) *deployLab {
	t.Helper()
	x := &deployLab{sourceLab: newSourceLab(t)}
	x.domain = "shop.test"
	_, err := x.Create(site.Spec{Domain: x.domain, Type: "php", Health: "/", Port: 8080})
	must(t, err)
	must(t, x.Authorize(x.domain, phpRepo))
	c := x.zipped(t, page("one", nil))
	r := commitOf(t, x.SiteManager, "unused")
	image, err := x.image("php", "8.5")
	must(t, err)
	r.Image, r.Tree.Files = image.Image, x.prepared(t)[0].Files
	r.Tree.Name, r.Tree.Commands = c.File, site.EncodeCommands(commands)
	if len(commands) > 0 {
		x.save(t, x.domain, site.CommandSet{Files: commands})
	}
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

// What Keelstead supplies with a database is not missing, on every screen that
// says so. One value of the operator's own turns it off.
func TestSuppliedNamesAreNotMissing(t *testing.T) {
	x := newDeployLab(t)
	pg := &setupPostgres{}
	x.tools.database = pg
	must(t, x.writeSite(x.domain, func(db *inventory.Store, s site.Site) error {
		d, e := x.reserve(db, s, site.DatabaseChoice{Name: "shop", Engine: site.MySQL})
		if e == nil {
			_, e = x.provision(t.Context(), db, s, d)
		}
		return e
	}))
	files := page("two", map[string]string{".env.example": "APP_NAME=\nDB_CONNECTION=\nDB_HOST=\nDB_PASSWORD=\n"})
	missing := func() []string {
		t.Helper()
		c := x.zipped(t, files)
		p := x.review(t, management.Selection{Prepared: c.ID, Backup: true})
		check := noticeOf(c, "variables_missing")
		if review := noticeOf(*p.Project, "variables_missing"); !slices.Equal(check, review) {
			t.Fatal("two answers", check, review)
		}
		return check
	}
	if got := missing(); !slices.Equal(got, []string{"APP_NAME"}) {
		t.Fatal(got)
	}
	must(t, x.set("DB_HOST"))
	if got := missing(); !slices.Equal(got, []string{"APP_NAME", "DB_CONNECTION", "DB_PASSWORD"}) {
		t.Fatal(got)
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
	image, err := x.image("php", "8.5")
	must(t, err)
	want := x.prepared(t)[0]
	if p.Release != strings.Split(image.Image, "@")[1] || p.CurrentPHP != "8.5" || v.PHP != "8.5" ||
		p.CurrentCode.Files != x.first.Active.Tree.Files || *p.TargetCode != (management.Code{Files: want.Files, Origin: "zip", Name: "shop.zip", PHP: "8.5"}) ||
		!reflect.DeepEqual(p.Writable, []management.WritableFolder{versionRow("bootstrap/cache"), keptRow("storage")}) {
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
	receipts, err := x.localReceipts(s.ServerID)
	must(t, err)
	if len(receipts) == 0 || receipts[0].ID != saved[0].Archive {
		t.Fatalf("%+v", receipts)
	}
	// The ZIP has done its work. The one of another check stays.
	if _, err := x.Upload(t.Context(), x.zip); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	// The next review compares with these files.
	again := x.zipped(t, page("three", migrations))
	if p = x.review(t, management.Selection{Prepared: again.ID}); len(p.Project.Migrations) != 0 || p.CurrentCode.Files != want.Files {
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
	x.tools.images = func() []engine.OwnImage {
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

// filesForm is the form of a new site, after its files were checked.
func (x *sourceLab) filesForm(t *testing.T, files map[string]string) *management.Setup {
	t.Helper()
	in := management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, files))}
	c := x.checked(t, "", in)
	if c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	return newSiteForm(c)
}

func newSiteForm(c management.FileCheck) *management.Setup {
	f := laravelForm()
	f.Image, f.Digest = "", ""
	f.Prepared = c.ID
	f.Writable = management.FolderRows(twoFolders)
	return f
}

// site reads the one that the form made.
func (x *sourceLab) made(t *testing.T, id string) site.Site {
	t.Helper()
	s, err := x.recorded("shop.test")
	must(t, err)
	if s.ID != id {
		t.Fatal(s)
	}
	return s
}

func TestSetupFromFiles(t *testing.T) {
	x := newSourceLab(t)
	x.hub.Repo("acme/shop", false)
	commit := x.hub.Push("acme/shop", "one", page("one", map[string]string{"database/migrations/1.php": "x", ".env.example": "APP_KEY=\nMAIL_PASSWORD=\nMAIL_HOST=\n"}))
	c := x.checked(t, "", management.CheckInput{Source: "git", Repository: "acme/shop"})
	if c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	form := newSiteForm(c)
	form.Domain = "shop.test"
	id := uuid.NewString()
	p, j, r := x.review(t, id, "setup", form)
	image, err := x.image("php", "8.5")
	must(t, err)
	repository, digest, _ := strings.Cut(image.Image, "@")
	v := p.Project
	if v == nil || v.ID != c.ID || v.PHP != "8.5" || v.Commit.ID != commit || !slices.Equal(v.Migrations, []string{"database/migrations/1.php"}) || !slices.Equal(noticeOf(*v, "variables_missing"), []string{"MAIL_HOST"}) {
		t.Fatalf("%+v", v)
	}
	if p.Repository != repository || p.Release != digest || !reflect.DeepEqual(p.Writable, form.Writable) ||
		p.TargetCode == nil || p.TargetCode.Revision != commit || p.TargetCode.Name != "acme/shop" || p.CurrentCode != nil {
		t.Fatalf("%+v", p)
	}
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if out != (agent.Result{State: agent.Success, Info: "complete"}) || x.Recover(j) != out {
		t.Fatal(out, x.Recover(j))
	}
	if got, next := x.stages(t, j, out); got != allDone || next != "" {
		t.Fatal(got, next)
	}
	s := x.made(t, id)
	want := site.Tree{Files: s.Active.Tree.Files, Folders: site.EncodeFolders(twoFolders), Origin: "github", Revision: commit, Name: "acme/shop"}
	if s.Revision != 1 || s.Active.Image != image.Image || s.Active.Folder != "public" || s.Active.Tree.Choice() != want || !slices.Equal(x.trees(t), []string{want.Files}) {
		t.Fatalf("%+v", s.Active)
	}
	// Later checks start with the source of the form, which GitHub completed.
	files, err := x.ManagementFiles(t.Context(), id)
	if err != nil || files.Source != (site.Source{Repository: "acme/shop", Branch: "main"}) {
		t.Fatalf("%+v %v", files, err)
	}
	if on, err := x.WasOnlineHere(t, id, commit); err != nil || !on {
		t.Fatal(on, err)
	}
	if got := envValue(t, x.docker.env, "VIEW_COMPILED_PATH"); got != "/app/bootstrap/cache/views" {
		t.Fatal(got)
	}
	// The site is an ordinary one from files now.
	next := x.hub.Push("acme/shop", "two", page("two", nil))
	again := x.checked(t, id, management.CheckInput{Source: "git"})
	if s = applyDeployment(t, x.SiteManager, s, "update", management.Selection{Prepared: again.ID}); s.Active.Tree.Revision != next || s.Active.Tree.Folders != want.Folders {
		t.Fatalf("%+v", s.Active.Tree)
	}
}

func (x *sourceLab) WasOnlineHere(t *testing.T, id, commit string) (on bool, err error) {
	t.Helper()
	err = x.inventoryContext(t.Context(), false, func(db *inventory.Store, _ inventory.Server) (e error) {
		on, e = db.WasOnline(t.Context(), id, "acme/shop", commit)
		return
	})
	return
}

// What the form showed is what the site gets, or there is no site.
func TestSetupFilesChanged(t *testing.T) {
	x := newSourceLab(t)
	files := page("one", nil)
	refused := func(name, code string, change func(*management.Setup)) {
		t.Helper()
		form := x.filesForm(t, files)
		form.Domain, form.Environment = "shop.test", uuid.NewString()
		change(form)
		if _, _, err := x.ManagementDeployment(t.Context(), form.Environment, "setup", management.Selection{Draft: uuid.NewString(), Setup: form}); planCode(err) != code {
			t.Fatal(name, err)
		}
	}
	refused("nobody's check", "prepared_changed", func(f *management.Setup) { f.Prepared = uuid.NewString() })
	refused("the check of a site", "prepared_changed", func(f *management.Setup) {
		_, err := x.Create(site.Spec{Domain: "old.test", Type: "php", Health: "/", Port: 8080})
		must(t, err)
		old, err := x.recorded("old.test")
		must(t, err)
		f.Prepared = x.checked(t, old.ID, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, files))}).ID
	})
	refused("another root folder", string(site.FolderMissing), func(f *management.Setup) { folder := "web"; f.Folder = &folder })
	refused("a folder that is not there", string(site.FoldersMissing), func(f *management.Setup) {
		f.Writable = append(f.Writable, management.WritableFolder{Path: "var", Kind: "kept"})
	})
	late := func(name string, change func(*management.Setup)) {
		t.Helper()
		form := x.filesForm(t, files)
		form.Domain = "shop.test"
		_, j, r := x.review(t, uuid.NewString(), "setup", form)
		change(form)
		if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || out.Info != "prepared_changed" || x.Recover(j).State != agent.Failed {
			t.Fatal(name, out)
		}
		if _, err := x.recorded("shop.test"); !errors.Is(err, site.ErrMissing) {
			t.Fatal(name, err)
		}
	}
	late("two newer checks", func(*management.Setup) {
		for _, text := range []string{"two", "three", "four"} {
			x.filesForm(t, page(text, nil))
		}
		must(t, x.cleanFiles(t.Context()))
	})
	late("a day later", func(f *management.Setup) { x.age(t, checkPrefix+f.Prepared) })
	late("a changed file", func(*management.Setup) {
		for _, name := range x.trees(t) {
			file := filepath.Join(x.host.treeRoot(), name, "app", "public", "index.php")
			must(t, os.Chmod(file, 0600))
			must(t, os.WriteFile(file, []byte("bad"), 0600))
		}
	})
	for _, name := range x.trees(t) { // So that the next check writes them again.
		must(t, os.RemoveAll(filepath.Join(x.host.treeRoot(), name)))
	}
	late("another PHP image", func(*management.Setup) {
		images := labImages()
		images[1].Image = images[0].Image
		x.tools.images = func() []engine.OwnImage { return images }
	})
}

// The page of the job names the folders of a repository, which a ZIP does not have.
func TestSetupFromRepository(t *testing.T) {
	x := newSourceLab(t)
	x.hub.Repo("acme/shop", false)
	x.hub.Push("acme/shop", "one", page("one", nil))
	form := newSiteForm(x.checked(t, "", management.CheckInput{Source: "git", Repository: "acme/shop"}))
	form.Domain = "shop.test"
	x.docker.starting = func() error { return errors.New("the page fails") }
	id := uuid.NewString()
	j, out := x.run(t, id, "setup", form)
	if _, _, files, err := x.ManagementSetup(t.Context(), j.ID, id, nil, out.State, out.Info); err != nil || out.Info != "start_failed" || files != "github" {
		t.Fatal(out, files, err)
	}
}

// A setup that failed keeps its files for as long as it can be continued, also
// when the check is long gone. Another check can take their place.
func TestContinueSetupFromFiles(t *testing.T) {
	x := newSourceLab(t)
	form := x.filesForm(t, page("one", nil))
	form.Domain = "shop.test"
	x.docker.starting = func() error { return errors.New("the page fails") }
	id := uuid.NewString()
	j, out := x.run(t, id, "setup", form)
	if out.State != agent.Failed || out.Info != "start_failed" || x.Recover(j) != out {
		t.Fatal(out)
	}
	if list, next, files, err := x.ManagementSetup(t.Context(), j.ID, id, nil, out.State, out.Info); err != nil || files != "zip" || next != "continue" || len(list) == 0 {
		t.Fatal(list, next, files, err)
	}
	first := x.oneTree(t)
	x.docker.starting = nil
	for range 3 {
		x.filesForm(t, page("other sites", nil))
	}
	if _, err := x.ManagementCheck(t.Context(), form.Prepared); !errors.Is(err, site.ErrMissing) {
		t.Fatal("its check is still there", err)
	}
	past := time.Now().Add(-2 * waitingTime)
	must(t, os.Chtimes(filepath.Join(x.host.treeRoot(), first), past, past))
	must(t, x.cleanFiles(t.Context()))
	if !slices.Contains(x.trees(t), first) {
		t.Fatal("the files of an open setup are gone")
	}
	// The developer corrects the project and checks it for the site that exists.
	c := x.checked(t, id, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, page("two", nil)))})
	next := &management.Setup{Prepared: c.ID}
	p, j, r := x.review(t, id, "setup-continue", next)
	if p.Project == nil || p.Project.ID != c.ID || p.TargetCode.Files == first || !slices.Contains(p.Stages, "check") {
		t.Fatalf("%+v", p)
	}
	if out = x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success || x.Recover(j) != out {
		t.Fatal(out)
	}
	s := x.made(t, id)
	if s.Active.Tree.Files != x.prepared(t)[0].Files || s.Active.Tree.Folders != site.EncodeFolders(twoFolders) {
		t.Fatalf("%+v", s.Active.Tree)
	}
}

// Continue without another check uses the files that the form had.
func TestContinueWithTheSameFiles(t *testing.T) {
	x := newSourceLab(t)
	form := x.filesForm(t, page("one", nil))
	form.Domain = "shop.test"
	x.docker.starting = func() error { return errors.New("a wrong variable") }
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", form); out.State != agent.Failed {
		t.Fatal(out)
	}
	first := x.oneTree(t)
	x.docker.starting = nil
	p, j, r := x.review(t, id, "setup-continue", nil)
	if p.Project != nil || p.TargetCode == nil || p.TargetCode.Files != first {
		t.Fatalf("%+v", p)
	}
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	if s := x.made(t, id); s.Active.Tree.Files != first || s.Active.Tree.Name != "shop.zip" {
		t.Fatalf("%+v", s.Active.Tree)
	}
}

// A setup that stopped before it had a version names its files, also when their
// check is gone.
func TestCleanUpLeavesAnOpenSetup(t *testing.T) {
	x := &deployLab{sourceLab: newSourceLab(t)}
	form := x.filesForm(t, page("one", nil))
	form.Domain = "shop.test"
	x.pg.fail = func() error { return errors.New("no space") }
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", form); out.State != agent.Failed {
		t.Fatal(out)
	}
	first := x.oneTree(t)
	x.forget(t)
	must(t, x.cleanVersions(t.Context()))
	if got := x.oneTree(t); got != first {
		t.Fatal(got)
	}
	x.pg.fail = nil
	if _, out := x.run(t, id, "setup-continue", &management.Setup{Variables: form.Variables}); out.State != agent.Success {
		t.Fatal(out)
	}
	x.made(t, id)
}

// Other files need their own check and migration, even if those of the first ones
// are done. The first ones can go on only while they are there.
func TestContinueRepeatsForOtherFiles(t *testing.T) {
	x := newSourceLab(t)
	form := x.filesForm(t, page("one", nil))
	form.Domain = "shop.test"
	routes := &brokenRoutes{testRoutes: x.router.(*testRoutes), broken: true}
	x.router = routes
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", form); out.State != agent.Failed {
		t.Fatal(out)
	}
	routes.broken = false
	if p, _, _ := x.review(t, id, "setup-continue", nil); slices.Contains(p.Stages, "migrate") || len(p.Stages) == 0 {
		t.Fatalf("%+v", p)
	}
	must(t, os.RemoveAll(filepath.Join(x.host.treeRoot(), x.oneTree(t))))
	if _, _, err := x.ManagementDeployment(t.Context(), id, "setup-continue", management.Selection{}); planCode(err) != "prepared_changed" {
		t.Fatal(err)
	}
	c := x.checked(t, id, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, page("two", nil)))})
	p, j, r := x.review(t, id, "setup-continue", &management.Setup{Prepared: c.ID})
	if !p.Migrate {
		t.Fatal("does not migrate again")
	}
	for _, stage := range []string{"check", "migrate", "online"} {
		if !slices.Contains(p.Stages, stage) {
			t.Fatalf("no %s in %q", stage, p.Stages)
		}
	}
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	x.made(t, id)
}

// The agent is stopped in each stage. The files stay, and the setup goes on with
// them, although their check is gone by then.
func TestSetupFromFilesCrash(t *testing.T) {
	die := func() error { panic("killed") }
	for name, arm := range map[string]func(*sourceLab){
		"database": func(x *sourceLab) { x.pg.fail = die }, "check": func(x *sourceLab) { x.docker.pull = die },
		"start": func(x *sourceLab) { x.docker.starting = die }, "migrate": func(x *sourceLab) { x.docker.migrated = die },
	} {
		t.Run(name, func(t *testing.T) {
			x := newSourceLab(t)
			form := x.filesForm(t, page("one", nil))
			form.Domain = "shop.test"
			first := x.oneTree(t)
			id := uuid.NewString()
			_, j, r := x.review(t, id, "setup", form)
			arm(x)
			func() {
				defer func() {
					if recover() != "killed" {
						t.Fatal("not killed")
					}
				}()
				x.Execute(t.Context(), j, r, func() bool { return true })
			}()
			x.pg.fail, x.docker.pull, x.docker.starting, x.docker.migrated = nil, nil, nil, nil
			if out := x.Recover(j); out != (agent.Result{State: agent.Failed, Info: "setup_interrupted"}) || x.Recover(j) != out {
				t.Fatal(out)
			}
			x.age(t, checkPrefix+form.Prepared)
			past := time.Now().Add(-2 * waitingTime)
			must(t, os.Chtimes(filepath.Join(x.host.treeRoot(), first), past, past))
			must(t, x.cleanFiles(t.Context()))
			var again *management.Setup
			if name == "database" {
				again = &management.Setup{Variables: form.Variables}
			}
			// Tables may exist after a migration, so it runs again.
			p, _, _ := x.review(t, id, "setup-continue", again)
			if p.Migrate != (name == "migrate") {
				t.Fatalf("%+v", p)
			}
			if _, out := x.run(t, id, "setup-continue", again); out.State != agent.Success {
				t.Fatal(out)
			}
			if s := x.made(t, id); s.Active.Tree.Files != first || s.Active.Tree.Name != "shop.zip" {
				t.Fatalf("%+v", s.Active.Tree)
			}
		})
	}
}

// A clean-up that begins while the form is accepted finds the check held.
func TestCleanUpWaitsForANewSite(t *testing.T) {
	x := newSourceLab(t)
	form := x.filesForm(t, page("one", nil))
	form.Domain = "shop.test"
	first := x.oneTree(t)
	id := uuid.NewString()
	_, j, r := x.review(t, id, "setup", form)
	images, cleaned := x.tools.images, false
	x.tools.images = func() []engine.OwnImage {
		if !cleaned {
			cleaned = true
			x.age(t, checkPrefix+form.Prepared)
			past := time.Now().Add(-2 * waitingTime)
			must(t, os.Chtimes(filepath.Join(x.host.treeRoot(), first), past, past))
			must(t, x.cleanFiles(t.Context()))
		}
		return images()
	}
	_ = x.Execute(t.Context(), j, r, func() bool { return true })
	if !cleaned || !slices.Contains(x.trees(t), first) {
		t.Fatal("removed the files under the hand of the setup")
	}
	// Two forms that are accepted at the moment are not two running checks.
	for range maxChecks {
		free, err := x.holdCheck(t.Context(), x.filesForm(t, page("other", nil)).Prepared)
		must(t, err)
		defer free()
	}
	x.filesForm(t, page("other", nil))
}

// A rollback puts the older files online again. Once they are gone it is
// refused before anything happens, and the history says so in its row.
func TestRollbackOfFiles(t *testing.T) {
	x := newDeployLab(t)
	id := x.first.ID
	applyDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: x.zipped(t, page("two", nil)).ID})
	history := func() []management.Release {
		t.Helper()
		list, err := x.ManagementReleases(t.Context(), id, 25)
		must(t, err)
		return list
	}
	list := history()
	want := management.Code{Files: x.first.Active.Tree.Files, Origin: "zip", Name: "shop.zip", PHP: "8.5"}
	if len(list) != 2 || list[1].Code == nil || *list[1].Code != want || !*list[0].Kept || !*list[1].Kept {
		t.Fatalf("%+v", list)
	}
	back := func() (management.RollbackPlan, agent.Job, agent.Request) {
		t.Helper()
		p, b, err := x.ManagementRollback(t.Context(), id)
		must(t, err)
		r := agent.Request{ID: uuid.NewString(), Operation: "rollback", Domain: x.domain, ExpectedRevision: p.CurrentRevision, PlanDigest: p.Digest}
		return p, agent.Job{ID: r.ID, Domain: x.domain, Binding: b, Operation: "rollback", ExpectedRevision: p.CurrentRevision}, r
	}
	p, j, r := back()
	if !p.Eligible || *p.TargetCode != want {
		t.Fatalf("%+v", p)
	}
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success || x.Recover(j) != out {
		t.Fatal(out)
	}
	now := x.now()
	if now.Revision != 3 || now.Active.Tree.Choice() != x.first.Active.Tree.Choice() {
		t.Fatalf("%+v", now.Active)
	}
	// Its files go away between the review and the rollback, then for good.
	p, j, r = back()
	if !p.Eligible {
		t.Fatalf("%+v", p)
	}
	must(t, os.RemoveAll(filepath.Join(x.host.treeRoot(), p.TargetCode.Files)))
	before := x.now()
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || x.now().Active != before.Active || x.now().Revision != 3 {
		t.Fatal(out)
	}
	if p, _, _ = back(); p.Eligible || p.Refusal != string(site.FilesMissing) || p.TargetCode == nil {
		t.Fatalf("%+v", p)
	}
	if list = history(); *list[1].Kept || !*list[0].Kept || !*list[2].Kept {
		t.Fatalf("%+v", list)
	}
	// Whoever deploys the ZIP again gets the same files back.
	applyDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: x.zipped(t, page("two", nil)).ID})
	if list = history(); !*list[2].Kept {
		t.Fatalf("%+v", list)
	}
}

// In a terminal, root starts checked files privately and activates them, as an
// image.
func TestLaunchPrepared(t *testing.T) {
	x := newDeployLab(t)
	c := x.zipped(t, page("two", nil))
	if _, err := x.LaunchPrepared(t.Context(), x.domain, c.ID, nil, 4); err == nil {
		t.Fatal("started with another revision")
	}
	v, err := x.LaunchPrepared(t.Context(), x.domain, c.ID, nil, 1)
	must(t, err)
	if s := x.now(); s.Revision != 1 || s.Candidate.ID != v.ID || v.Step != "ready" || v.Tree.Name != "shop.zip" || v.Tree.Files == x.first.Active.Tree.Files || v.Folder != "public" {
		t.Fatalf("%+v", v)
	}
	must(t, x.Activate(t.Context(), x.domain, v.ID, "local", 1))
	if s := x.now(); s.Revision != 2 || s.Active.ID != v.ID {
		t.Fatalf("%+v", s.Active)
	}
	if _, err = x.LaunchPrepared(t.Context(), x.domain, uuid.NewString(), nil, 2); planCode(err) != "prepared_changed" {
		t.Fatal(err)
	}
	// Damaged files are refused before anything is recorded.
	c = x.zipped(t, page("three", nil))
	file := filepath.Join(x.host.treeRoot(), x.prepared(t)[0].Files, "app", "public", "index.php")
	must(t, os.Chmod(file, 0600))
	must(t, os.WriteFile(file, []byte("bad"), 0600))
	before := x.now()
	if _, err = x.LaunchPrepared(t.Context(), x.domain, c.ID, nil, 2); err == nil || x.now().Candidate != before.Candidate {
		t.Fatal(err, x.now().Candidate)
	}
}

// The first version of a site that a terminal registered has no folders yet. It
// gets those of the check.
func TestLaunchPreparedFirst(t *testing.T) {
	x := newSourceLab(t)
	_, err := x.Create(site.Spec{Domain: "shop.test", Type: "php", Health: "/", Port: 8080})
	must(t, err)
	image, err := x.image("php", "8.5")
	must(t, err)
	repository, _, _ := strings.Cut(image.Image, "@")
	must(t, x.Authorize("shop.test", repository))
	s, err := x.recorded("shop.test")
	must(t, err)
	c := x.checked(t, s.ID, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, page("one", nil))), Writable: []management.WritableFolder{{Path: "storage", Kind: "kept"}, {Path: "bootstrap/cache", Kind: "version"}}})
	if _, err = x.LaunchPrepared(t.Context(), "shop.test", c.ID, nil, 0); !errors.Is(err, site.FilesType) {
		t.Fatal(err)
	}
	root := "public"
	v, err := x.LaunchPrepared(t.Context(), "shop.test", c.ID, &root, 0)
	must(t, err)
	if v.Folder != root || v.Tree.Folders != site.EncodeFolders(twoFolders) {
		t.Fatalf("%+v", v)
	}
	// Another try before anything is online can have other folders.
	must(t, x.Discard("shop.test", v.ID))
	rows := []management.WritableFolder{{Path: "storage", Kind: "kept", LeaveOut: []string{"logs"}}, {Path: "var", Kind: "version", LeaveOut: []string{}}}
	c = x.checked(t, s.ID, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, page("two", nil))), Writable: rows})
	v, err = x.LaunchPrepared(t.Context(), "shop.test", c.ID, &root, 0)
	must(t, err)
	must(t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		if saved, err := listedFolders(db, s.ID); err != nil || !reflect.DeepEqual(saved, rows) {
			t.Fatalf("%+v %v", saved, err)
		}
		return nil
	}))
	must(t, x.Activate(t.Context(), "shop.test", v.ID, "local", 0))
	x.made(t, s.ID)
	// Now the saved list counts, whatever a check had.
	c = x.checked(t, s.ID, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, page("three", nil))), Writable: []management.WritableFolder{{Path: "other", Kind: "version"}}})
	again, err := x.LaunchPrepared(t.Context(), "shop.test", c.ID, nil, 1)
	must(t, err)
	if again.Tree.Files == v.Tree.Files || again.Tree.Folders != v.Tree.Folders {
		t.Fatalf("%+v", again)
	}
}
