// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

var (
	oldCache = site.Command{Text: "php old.php", Limit: 1}
	newCache = site.Command{Text: "php new.php", Limit: 2}
)

func fileSet(list ...site.Command) site.CommandSet { return site.CommandSet{Files: list} }

// list saves the writable folders of a site for its next version.
func (x *deployLab) list(t *testing.T, domain string, folders ...site.Folder) {
	t.Helper()
	s, err := x.recorded(domain)
	must(t, err)
	applyDeployment(t, x.SiteManager, s, management.SaveFolders, management.Selection{Folders: management.FolderRows(folders)})
}

func (x *deployLab) unapprove(t *testing.T) {
	t.Helper()
	x.sql(t, "UPDATE command_sets SET approved=0")
	x.sql(t, "UPDATE file_command_sets SET approved=0")
}

func fileLines(p management.DeploymentPlan) (out []string) {
	for _, c := range p.Commands {
		if c.File {
			out = append(out, c.Text)
		}
	}
	return
}

// The next version gets the folders and the commands as they are saved now, not
// those of the version online, and the review shows both.
func TestNextVersionTakesSavedFiles(t *testing.T) {
	x := formLab(t, fileSet(oldCache))
	first := x.first.Active
	if first.Tree.Commands != site.EncodeCommands([]site.Command{oldCache}) || !slices.Equal(x.docker.deploy.started, []string{oldCache.Text}) {
		t.Fatalf("%+v %v", first, x.docker.deploy.started)
	}
	x.save(t, x.domain, site.CommandSet{Migration: &site.Command{Text: migrateLine, Limit: 5}, Files: []site.Command{newCache}})
	x.list(t, x.domain, site.Folder{Path: "storage", Kept: true})
	in := management.Selection{Prepared: x.zipped(t, page("two", nil)).ID, Backup: true}
	p := x.review(t, in)
	if !slices.Equal(fileLines(p), []string{newCache.Text}) || p.Commands[0].Limit != 2 || !p.Commands[0].Include || len(p.Commands) != 2 || !p.Commands[1].Migration ||
		p.Set != 2 || !p.Approved || !p.BackupRequired || p.Database == "" || !reflect.DeepEqual(p.Writable, management.FolderRows([]site.Folder{{Path: "storage", Kept: true}})) {
		t.Fatalf("%+v", p)
	}
	// Nobody can leave out a command that creates files, and a migration behind
	// them still needs its backup.
	x.refused(t, management.Selection{Prepared: in.Prepared, Backup: true, Omit: []int{1}}, "stale_plan")
	x.refused(t, management.Selection{Prepared: in.Prepared}, "invalid")
	s := applyDeployment(t, x.SiteManager, x.now(), "update", in)
	if v := s.Active.Tree; v.Commands != site.EncodeCommands([]site.Command{newCache}) || v.Folders != site.EncodeFolders([]site.Folder{{Path: "storage", Kept: true}}) {
		t.Fatalf("%+v", v)
	}
	// The older version comes back with its own, also if nobody approved it again.
	x.unapprove(t)
	started := len(x.docker.deploy.started)
	s = x.goBack(t)
	if v := s.Active.Tree; v.Commands != first.Tree.Commands || v.Folders != first.Tree.Folders || v.Files != first.Tree.Files {
		t.Fatalf("%+v", v)
	}
	if slices.Contains(x.docker.deploy.started[started:], newCache.Text) {
		t.Fatal("ran a command of another version")
	}
}

// A review counts for exactly the saved folders and commands that it showed.
func TestSaveAfterReview(t *testing.T) {
	saves := map[string]struct {
		do   func(*deployLab)
		code string
	}{
		"commands":       {func(x *deployLab) { x.saveNow(t, fileSet(newCache)) }, "stale_plan"},
		"the same again": {func(x *deployLab) { x.saveNow(t, fileSet(oldCache)) }, "stale_plan"},
		"commands after them": {func(x *deployLab) {
			x.saveNow(t, site.CommandSet{Commands: []site.Command{{Text: clearLine, Limit: 1}}})
		}, "stale_plan"},
		"folders":      {func(x *deployLab) { x.saveList(t, site.Folder{Path: "storage", Kept: true}) }, "stale_plan"},
		"not approved": {func(x *deployLab) { x.unapprove(t) }, "commands_unapproved"},
	}
	for name, save := range saves {
		for _, late := range []bool{false, true} {
			when := map[bool]string{false: ", then the start", true: ", during the backup"}[late]
			t.Run(name+when, func(t *testing.T) {
				x := formLab(t, fileSet(oldCache))
				c := x.zipped(t, page("two", nil))
				j, r := reviewDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: c.ID, Backup: true})
				creates, started := x.docker.creates, len(x.docker.deploy.started)
				if late {
					x.pg.dump = func() error { save.do(x); return nil }
				} else {
					save.do(x)
				}
				if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || out.Info != save.code {
					t.Fatal(out)
				}
				if s := x.now(); s.Revision != 1 || s.Candidate.Open() || x.docker.creates != creates || len(x.docker.deploy.started) != started {
					t.Fatalf("%+v", s)
				}
			})
		}
	}
}

func (x *deployLab) goBack(t *testing.T) site.Site {
	t.Helper()
	p, b, err := x.ManagementRollback(t.Context(), x.now().ID)
	must(t, err)
	r := agent.Request{ID: uuid.NewString(), Operation: "rollback", Domain: x.domain, ExpectedRevision: p.CurrentRevision, PlanDigest: p.Digest}
	j := agent.Job{ID: r.ID, Domain: x.domain, Binding: b, Operation: "rollback", ExpectedRevision: p.CurrentRevision}
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	return x.now()
}

// saveNow saves commands as the agent does, while another request runs.
func (x *deployLab) saveNow(t *testing.T, set site.CommandSet) {
	t.Helper()
	x.saveFor(t, x.domain, set)
}

func (x *deployLab) saveFor(t *testing.T, domain string, set site.CommandSet) {
	t.Helper()
	db, err := inventory.Open(x.host.database(), false)
	must(t, err)
	defer db.Close()
	s, err := db.Site(domain)
	must(t, err)
	saved, err := db.Commands(s.ID)
	must(t, err)
	_, err = db.SaveCommands(s, set, saved.Number)
	must(t, err)
}

// formLab has a site that the form made, so it has a database.
func formLab(t *testing.T, set site.CommandSet) *deployLab {
	t.Helper()
	x := &deployLab{sourceLab: newSourceLab(t)}
	form := x.filesForm(t, page("one", nil))
	form.Domain = "shop.test"
	form.Migrate, form.Commands = false, &set
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", form); out.State != agent.Success {
		t.Fatal(out)
	}
	x.domain = form.Domain
	x.first = x.made(t, id)
	return x
}

// saveList writes the list as the agent does, while another request runs.
func (x *deployLab) saveList(t *testing.T, folders ...site.Folder) {
	t.Helper()
	x.sql(t, "UPDATE site_folders SET listed=0")
	for _, f := range folders {
		x.sql(t, "INSERT INTO site_folders(site_id,path,kept,listed) SELECT id,?,?,1 FROM sites WHERE domain=? ON CONFLICT DO UPDATE SET listed=1", f.Path, f.Kept, x.domain)
	}
}

// A restored site runs nothing before somebody confirms its commands, and a
// terminal follows the same rule.
func TestUnapprovedFileCommands(t *testing.T) {
	x := newDeployLab(t, oldCache)
	c := x.zipped(t, page("two", nil))
	x.unapprove(t)
	x.refused(t, management.Selection{Prepared: c.ID, Backup: true}, "commands_unapproved")
	if _, err := x.LaunchPrepared(t.Context(), x.domain, c.ID, nil, 1); planCode(err) != "commands_unapproved" {
		t.Fatal(err)
	}
	// Without such a command there is nothing to confirm.
	x.sql(t, "DELETE FROM file_command_sets")
	x.review(t, management.Selection{Prepared: c.ID, Backup: true})
}

// A staging copy begins with the list of production and then has its own. A
// promotion brings the files, and production keeps its own folders and commands.
func TestStagingHasItsOwnList(t *testing.T) {
	x := newDeployLab(t, oldCache)
	x.staged(t)
	storage := site.Folder{Path: "storage", Kept: true}
	st := x.stageOnline(t, management.Selection{Prepared: x.zipped(t, page("two", nil)).ID})
	if v := st.Active.Tree; v.Commands != x.first.Active.Tree.Commands || v.Folders != x.first.Active.Tree.Folders {
		t.Fatalf("%+v", v)
	}
	x.save(t, filesStage, fileSet(newCache))
	x.list(t, filesStage, storage)
	in := management.Selection{Prepared: x.zipped(t, page("three", nil)).ID}
	p, _, err := x.ManagementDeployment(t.Context(), st.ID, "stage-launch", in)
	must(t, err)
	if !slices.Equal(fileLines(p), []string{newCache.Text}) || len(p.Writable) != 1 {
		t.Fatalf("%+v", p)
	}
	st = x.stageOnline(t, in)
	if v := st.Active.Tree; v.Commands != site.EncodeCommands([]site.Command{newCache}) || v.Folders != site.EncodeFolders([]site.Folder{storage}) {
		t.Fatalf("%+v", v)
	}

	// Production saved something else since its last version.
	last := site.Command{Text: "php last.php", Limit: 3}
	x.save(t, x.domain, fileSet(last))
	p, _, err = x.ManagementDeployment(t.Context(), x.now().ID, "stage-promote", management.Selection{})
	must(t, err)
	if !slices.Equal(fileLines(p), []string{last.Text}) || len(p.Writable) != 2 || p.Set != 2 {
		t.Fatalf("%+v", p)
	}
	x.sql(t, "UPDATE file_command_sets SET approved=0 WHERE site_id=?", x.now().ID)
	if _, _, err = x.ManagementDeployment(t.Context(), x.now().ID, "stage-promote", management.Selection{}); planCode(err) != "commands_unapproved" {
		t.Fatal(err)
	}
	x.sql(t, "UPDATE file_command_sets SET approved=1")
	j, r := reviewDeployment(t, x.SiteManager, x.now(), "stage-promote", management.Selection{})
	x.save(t, x.domain, fileSet(last))
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || out.Info != "stale_plan" {
		t.Fatal(out)
	}
	now := applyDeployment(t, x.SiteManager, x.now(), "stage-promote", management.Selection{})
	if v := now.Active.Tree; v.Files != st.Active.Tree.Files || v.Commands != site.EncodeCommands([]site.Command{last}) || v.Folders != x.first.Active.Tree.Folders {
		t.Fatalf("%+v", v)
	}
}

// Production can want a folder that the tested files do not have.
func TestPromotionNeedsItsFolders(t *testing.T) {
	x := newDeployLab(t)
	x.staged(t)
	x.list(t, filesStage, site.Folder{Path: "storage", Kept: true})
	files := page("two", nil)
	delete(files, "bootstrap/cache/.keep")
	x.sql(t, "UPDATE site_folders SET listed=0 WHERE path='bootstrap/cache'")
	c := x.zipped(t, files)
	x.stageOnline(t, management.Selection{Prepared: c.ID})
	x.sql(t, "UPDATE site_folders SET listed=1 WHERE path='bootstrap/cache' AND site_id=?", x.now().ID)
	if _, _, err := x.ManagementDeployment(t.Context(), x.now().ID, "stage-promote", management.Selection{}); planCode(err) != string(site.FoldersMissing) {
		t.Fatal(err)
	}
}

// The transaction that records a version compares it with what is saved.
func TestVersionRecordsSavedFiles(t *testing.T) {
	x := newDeployLab(t, oldCache)
	begin := func(change func(*site.Release)) (err error) {
		t.Helper()
		must(t, x.writeSite(x.domain, func(db *inventory.Store, s site.Site) error {
			r := s.Active.Release()
			r.Saved = true
			change(&r)
			_, err = db.BeginRelease(s, r, s.Revision)
			return nil
		}))
		return
	}
	for name, change := range map[string]func(*site.Release){
		"other commands": func(r *site.Release) { r.Tree.Commands = site.EncodeCommands([]site.Command{newCache}) },
		"no commands":    func(r *site.Release) { r.Tree.Commands = "" },
		"other folders":  func(r *site.Release) { r.Tree.Folders = site.EncodeFolders(nil) },
	} {
		if err := begin(change); err == nil {
			t.Fatal("recorded", name)
		}
	}
	same := func(*site.Release) {}
	x.unapprove(t)
	if err := begin(same); err == nil {
		t.Fatal("recorded commands that nobody approved")
	}
	x.sql(t, "UPDATE command_sets SET approved=1")
	x.sql(t, "UPDATE file_command_sets SET approved=1")
	if err := begin(same); err != nil {
		t.Fatal(err)
	}
}

// The form of a new site brings the first folders and commands. A setup that
// stopped goes on with what is saved by then.
func TestContinueTakesSavedFiles(t *testing.T) {
	x := &deployLab{sourceLab: newSourceLab(t)}
	x.domain = "shop.test"
	form := x.filesForm(t, page("one", nil))
	form.Domain, form.Migrate = x.domain, false
	form.Commands = &site.CommandSet{Migration: &site.Command{Text: migrateLine, Limit: 5}, Files: []site.Command{oldCache}}
	form.Writable = []management.WritableFolder{keptRow("storage", "logs"), versionRow("bootstrap/cache")}
	id := uuid.NewString()
	p, j, r := x.setupHost.review(t, id, "setup", form)
	if len(p.Commands) != 2 || !slices.Equal(fileLines(p), []string{oldCache.Text}) || !p.Commands[0].File || !p.Commands[1].Migration || p.Set != 1 || !p.Approved || !reflect.DeepEqual(p.Writable, form.Writable) {
		t.Fatalf("%+v", p)
	}
	x.docker.deploy.did = func(line string) engine.CommandResult {
		if line == oldCache.Text {
			return ended(3)
		}
		return ended(0)
	}
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || out.Info != string(site.FilesCommand) || x.Recover(j) != out {
		t.Fatal(out)
	}
	if rows := x.folders().Folders; len(rows) != 2 || !slices.Equal(rows[1].LeaveOut, []string{"logs"}) {
		t.Fatalf("%+v", rows)
	}
	resume := func(given *management.Setup, line string, folders ...management.WritableFolder) site.Site {
		t.Helper()
		p, j, r := x.setupHost.review(t, id, "setup-continue", given)
		if !slices.Equal(fileLines(p), []string{line}) || !slices.Contains(p.Stages, "check") || len(p.Writable) != len(folders) || !reflect.DeepEqual(p.Writable, folders) {
			t.Fatalf("%+v", p)
		}
		out := x.Execute(t.Context(), j, r, func() bool { return true })
		s, err := x.recorded(x.domain)
		must(t, err)
		if (out.State == agent.Success) != (line == newCache.Text) {
			t.Fatal(line, out)
		}
		return s
	}
	resume(nil, oldCache.Text, versionRow("bootstrap/cache"), keptRow("storage", "logs"))
	// Another check can bring another list.
	other := x.checked(t, id, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, page("two", nil)))})
	resume(&management.Setup{Prepared: other.ID, Writable: []management.WritableFolder{keptRow("storage")}}, oldCache.Text, keptRow("storage"))
	x.unapprove(t)
	if _, _, err := x.ManagementDeployment(t.Context(), id, "setup-continue", management.Selection{Draft: uuid.NewString()}); planCode(err) != "commands_unapproved" {
		t.Fatal(err)
	}
	x.save(t, x.domain, site.CommandSet{Migration: &site.Command{Text: migrateLine, Limit: 5}, Files: []site.Command{newCache}})
	x.list(t, x.domain, site.Folder{Path: "not/there"})
	if _, _, err := x.ManagementDeployment(t.Context(), id, "setup-continue", management.Selection{Draft: uuid.NewString()}); planCode(err) != string(site.FoldersMissing) {
		t.Fatal(err)
	}
	x.list(t, x.domain, site.Folder{Path: "bootstrap/cache"})
	s := resume(nil, newCache.Text, versionRow("bootstrap/cache"))
	if v := s.Active.Tree; s.Revision != 1 || v.Commands != site.EncodeCommands([]site.Command{newCache}) || v.Folders != site.EncodeFolders([]site.Folder{{Path: "bootstrap/cache"}}) {
		t.Fatalf("%+v", v)
	}
	if got := x.docker.deploy.started; !slices.Equal(got, []string{oldCache.Text, oldCache.Text, oldCache.Text, newCache.Text, migrateLine}) {
		t.Fatal(got)
	}
}

// A check makes every folder that the next version needs, also for the files
// that are online and for the staging copy, whose list is its own.
func TestChecksMakeSavedFolders(t *testing.T) {
	x := newDeployLab(t)
	x.staged(t)
	storage, made := site.Folder{Path: "storage", Kept: true}, site.Folder{Path: "var/new"}
	x.list(t, x.domain, storage, made)
	x.list(t, filesStage, storage, site.Folder{Path: "var/try"})
	sent := page("two", map[string]string{"vendor/acme/tool/tool.php": "sent", "composer.json": "{}", "app/tool.php": "own"})
	c := x.zipped(t, sent)
	if !reflect.DeepEqual(c.Writable, management.FolderRows([]site.Folder{storage, made})) {
		t.Fatalf("%+v", c.Writable)
	}
	has := func(s site.Site, folder string) {
		t.Helper()
		folders, err := s.Active.WritableFolders()
		must(t, err)
		if !slices.ContainsFunc(folders, func(f site.Folder) bool { return f.Path == folder }) {
			t.Fatalf("%+v", folders)
		}
	}
	has(x.stageOnline(t, management.Selection{Prepared: c.ID}), "var/try")
	has(applyDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: c.ID}), "var/new")

	x.list(t, x.domain, storage, made, site.Folder{Path: "var/later"})
	c = x.checked(t, x.now().ID, management.CheckInput{Source: "online"})
	if c.State != "ready" || c.Packages.State != "sent" {
		t.Fatalf("%+v", c)
	}
	before := x.now().Active.Tree
	s := applyDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: c.ID})
	has(s, "var/later")
	if s.Active.Tree.Files == before.Files || s.Active.Tree.Origin != "zip" || s.Active.Tree.Name != before.Name {
		t.Fatalf("%+v", s.Active.Tree)
	}
	app, err := tree.Dir(x.host.treeRoot(), s.Active.Tree.Files)
	must(t, err)
	for name, want := range sent {
		if got := string(read(t, filepath.Join(app, name))); got != want {
			t.Fatal(name, got)
		}
	}
	// A file is where a folder must be.
	c = x.checked(t, x.now().ID, management.CheckInput{Source: "online", Writable: []management.WritableFolder{{Path: "app/tool.php/x", Kind: management.VersionFolder}}})
	if c.State != "failed" || c.Refusal == nil || c.Refusal.Code != "writable_file" || c.Refusal.Entry != "app/tool.php" {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	// The same list needs no other files.
	if c = x.checked(t, x.now().ID, management.CheckInput{Source: "online"}); x.prepared(t)[0].Files != s.Active.Tree.Files {
		t.Fatalf("%+v", c)
	}
}

// Whatever comes between reading the saved commands and recording the version
// would have to write without the lock. The transaction notices that too.
func TestSaveBeforeTheRecord(t *testing.T) {
	starts := map[string]func(*testing.T) (*deployLab, string, func() error){
		"update": func(t *testing.T) (*deployLab, string, func() error) {
			x := newDeployLab(t, oldCache)
			j, r := reviewDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: x.zipped(t, page("two", nil)).ID})
			return x, x.domain, func() error { return asked(x.Execute(t.Context(), j, r, func() bool { return true })) }
		},
		"staging": func(t *testing.T) (*deployLab, string, func() error) {
			x := newDeployLab(t, oldCache)
			x.staged(t)
			j, r := reviewDeployment(t, x.SiteManager, x.stage(t), "stage-launch", management.Selection{Prepared: x.zipped(t, page("two", nil)).ID})
			return x, filesStage, func() error { return asked(x.Execute(t.Context(), j, r, func() bool { return true })) }
		},
		"terminal": func(t *testing.T) (*deployLab, string, func() error) {
			x := newDeployLab(t, oldCache)
			c := x.zipped(t, page("two", nil))
			return x, x.domain, func() error {
				_, err := x.LaunchPrepared(t.Context(), x.domain, c.ID, nil, x.now().Revision)
				return err
			}
		},
	}
	for name, start := range starts {
		t.Run(name, func(t *testing.T) {
			refused := 0
			for at := 1; ; at++ {
				x, domain, run := start(t)
				latest := func() site.Candidate {
					s, err := x.recorded(domain)
					must(t, err)
					if s.Candidate.Open() {
						return s.Candidate
					}
					return s.Active
				}
				images, calls, before, early := x.tools.images, 0, latest().ID, false
				x.tools.images = func() []engine.OwnImage {
					if calls++; calls == at {
						early = latest().ID == before
						x.saveFor(t, domain, fileSet(newCache))
					}
					return images()
				}
				err := run()
				if calls < at {
					must(t, err)
					break
				}
				if v := latest(); early && (err != nil) != (v.ID == before) || err == nil && early && v.Tree.Commands != site.EncodeCommands([]site.Command{newCache}) {
					t.Fatalf("saved at %d: %v %+v", at, err, v)
				}
				if early && err != nil {
					if refused++; err.Error() != "stale_plan" && planCode(err) != "stale_plan" {
						t.Fatal(err)
					}
				}
			}
			if refused == 0 {
				t.Fatal("never refused")
			}
		})
	}
}

func asked(out agent.Result) error {
	if out.State != agent.Success {
		return errors.New(out.Info)
	}
	return nil
}
