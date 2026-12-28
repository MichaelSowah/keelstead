// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

func TestFilesInventoryUpgrade(t *testing.T) {
	ctx := t.Context()
	h, s := commandsLab(t)
	m := h.SiteManager
	update := deploying()
	review := func() (management.DeploymentPlan, string) {
		t.Helper()
		p, _, err := m.ManagementDeployment(ctx, s.ID, "update", update)
		must(t, err)
		current, err := m.recorded(s.Domain)
		must(t, err)
		sites, err := m.List()
		must(t, err)
		routes, err := routing.Render(sites)
		must(t, err)
		if current.Active != s.Active {
			t.Fatal(current.Active)
		}
		return p, string(routes.File)
	}
	plan, file := review()
	r, _, _ := openBackup(t, m, h.key, "")
	a, stop := labAgent(t, m)
	a.call("pause", "", nil)
	stop()
	changed, err := m.UpgradeInventoryTo(ctx, 33, r.ID, nil, acceptUpgrade)
	must(t, err)
	if !changed {
		t.Fatal("not upgraded")
	}
	checkInventoryVersion(t, m, 33)
	// A site from a finished image keeps its plan, version and Caddyfile.
	if after, now := review(); !reflect.DeepEqual(after, plan) || now != file {
		t.Fatalf("%+v\n%+v", plan, after)
	}
	before := read(t, m.host.database())
	if changed, err = m.UpgradeInventoryTo(ctx, 33, "", nil, nil); err != nil || changed || !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal(changed, err)
	}
	if _, err = m.UpgradeInventoryTo(ctx, 32, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatal(err)
	}
	var out bytes.Buffer
	must(t, m.RecoverInventory(ctx, &out))
	if !strings.Contains(out.String(), "Schema 33 unchanged") {
		t.Fatal(out.String())
	}
	for _, scope := range []string{"", s.Domain} {
		openBackup(t, m, h.key, scope)
	}
}

// filesLab has a private site for files, and a store on the disk.
type filesLab struct {
	*setupHost
	t      *testing.T
	domain string
}

// ownFolders lets a user who is not root give folders to the site.
func ownFolders(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		return
	}
	user, group := siteUser, siteGroup
	siteUser, siteGroup = os.Geteuid(), os.Getegid()
	t.Cleanup(func() { siteUser, siteGroup = user, group })
}

func newFilesLab(t *testing.T) *filesLab {
	t.Helper()
	ownFolders(t)
	h := &filesLab{setupHostLab(t, 33), t, "store.test"}
	_, err := h.Create(site.Spec{Domain: h.domain, Type: "php", Health: "/", Port: 8080})
	must(t, err)
	must(t, h.Authorize(h.domain, stageRepo))
	return h
}

var twoFolders = []site.Folder{{Path: "storage", Kept: true}, {Path: "bootstrap/cache"}}

// commitOf publishes a small project and returns it as a version. All have the
// same image.
func commitOf(t *testing.T, m SiteManager, page string, folders ...site.Folder) site.Release {
	t.Helper()
	d, err := tree.Begin(m.host.treeRoot())
	must(t, err)
	for name, text := range map[string]string{"public/index.php": page, "storage/app/seed.txt": "sent with " + page, "bootstrap/cache/base.php": page, "vendor/bin/tool": "x"} {
		must(t, d.File(name, name == "vendor/bin/tool", int64(len(text)), strings.NewReader(text)))
	}
	must(t, d.Folder("storage/framework/views/"+page))
	must(t, d.Link("public/storage", "../storage/app"))
	digest, err := d.Publish(t.Context())
	must(t, err)
	if folders == nil {
		folders = twoFolders
	}
	return site.Release{Image: sourceImage, Folder: "public", Names: true, Tree: site.Tree{Files: digest, Folders: site.EncodeFolders(folders), Origin: "zip"}}
}

func (h *filesLab) launch(r site.Release) (c site.Candidate, err error) {
	err = h.updateSite(h.t.Context(), h.domain, false, func(db *inventory.Store, s site.Site) (e error) {
		c, e = h.launchPrivate(h.t.Context(), db, s, r, s.Revision, "")
		return
	})
	return
}

func (h *filesLab) deploy(r site.Release) site.Site {
	h.t.Helper()
	c, err := h.launch(r)
	must(h.t, err)
	s := h.now()
	must(h.t, h.Activate(h.t.Context(), h.domain, c.ID, "local", s.Revision))
	return h.now()
}

func (h *filesLab) now() site.Site {
	h.t.Helper()
	s, err := h.recorded(h.domain)
	must(h.t, err)
	return s
}

func (h *filesLab) mount(c site.Candidate, target string) string {
	h.t.Helper()
	list, err := c.SavedContents()
	must(h.t, err)
	for _, m := range list.Mounts {
		if m.Target == target {
			return m.Source
		}
	}
	return ""
}

func TestTwoCommitsOnOneImage(t *testing.T) {
	h := newFilesLab(t)
	one, two := commitOf(t, h.SiteManager, "one"), commitOf(t, h.SiteManager, "two")
	one.Tree.Origin, one.Tree.Revision = "github", strings.Repeat("1", 40)
	two.Tree.Origin, two.Tree.Revision = "github", strings.Repeat("2", 40)
	first := h.deploy(one)
	app, err := tree.Dir(h.host.treeRoot(), one.Tree.Files)
	must(t, err)
	want := []site.Mount{{Source: app, Target: "/app"},
		{Source: h.mount(first.Active, "/app/bootstrap/cache"), Target: "/app/bootstrap/cache", Writable: true},
		{Source: filepath.Join(h.host.sites, first.ID, first.ID, "kept/storage"), Target: "/app/storage", Writable: true}}
	list, err := first.Active.SavedContents()
	must(t, err)
	if !reflect.DeepEqual(list.Mounts, want) || !slices.Equal(list.Values, []string{site.VisitorVariable + "=/storage /storage/*"}) {
		t.Fatalf("%+v", list)
	}
	// Docker got the list before the container was made.
	if h.docker.last.Candidate.Tree != first.Active.Tree {
		t.Fatal(h.docker.last.Candidate.Tree)
	}

	// A version that waits is only used again for the same files.
	waiting, err := h.launch(two)
	must(t, err)
	creates := h.docker.creates
	if again, err := h.launch(two); err != nil || again.ID != waiting.ID || h.docker.creates != creates {
		t.Fatal(again, err)
	}
	if _, err = h.launch(commitOf(t, h.SiteManager, "three")); err == nil || !strings.Contains(err.Error(), waiting.ID) {
		t.Fatal("used another commit for the one that waits", err)
	}
	must(t, h.Activate(t.Context(), h.domain, waiting.ID, "local", 1))
	// The release ID is the same, so the plan of a rollback names the commits.
	plan, _, err := h.ManagementRollback(t.Context(), first.ID)
	must(t, err)
	if !plan.Eligible || plan.CurrentRelease != plan.TargetRelease || !reflect.DeepEqual(plan.CurrentCode, &management.Code{Files: two.Tree.Files, Origin: "github", Revision: two.Tree.Revision}) ||
		!reflect.DeepEqual(plan.TargetCode, &management.Code{Files: one.Tree.Files, Origin: "github", Revision: one.Tree.Revision}) {
		t.Fatalf("%+v %+v %+v", plan, plan.CurrentCode, plan.TargetCode)
	}
	if s := h.now(); s.Active.ReleaseID != first.Active.ReleaseID || s.Active.Tree.Files != two.Tree.Files {
		t.Fatal(s.Active)
	}

	// A rollback finds the older commit, although the image is the same.
	must(t, h.Rollback(t.Context(), h.domain, 2))
	if s := h.now(); s.Revision != 3 || s.Active.Tree.Files != one.Tree.Files || h.mount(s.Active, "/app") != app {
		t.Fatal(s.Active)
	}
	// The site keeps its data and gets no other image.
	if _, err = h.Launch(t.Context(), h.domain, stageRepo+"@"+secondDigest, 3); !errors.Is(err, agent.Refusal(site.FilesOnly)) {
		t.Fatal(err)
	}
	if _, err = h.Run(t.Context(), h.domain, RunOptions{Image: sourceImage, Args: []string{"php", "-v"}}, io.Discard); !errors.Is(err, agent.Refusal(site.FilesOnly)) {
		t.Fatal(err)
	}
	// A command of the site sees the same files.
	seen := &commandSite{setupDocker: h.docker}
	h.connect = func() (candidateEngine, error) { return seen, nil }
	if _, err = h.Run(t.Context(), h.domain, RunOptions{Args: []string{"php", "-v"}}, io.Discard); err != nil || seen.tree != h.now().Active.Tree {
		t.Fatal(err, seen.tree)
	}
}

// commandSite remembers what a one-off command would get.
type commandSite struct {
	*setupDocker
	tree site.Tree
}

func (d *commandSite) Command(_ context.Context, s site.Site, _ site.Environment, _ []string, _ io.Writer) (int, error) {
	d.tree = s.Candidate.Tree
	return 0, nil
}

func TestVersionNeedsItsFiles(t *testing.T) {
	h := newFilesLab(t)
	good := commitOf(t, h.SiteManager, "one")
	refused := func(name string, r site.Release, want error) {
		t.Helper()
		creates := h.docker.creates
		if _, err := h.launch(r); !errors.Is(err, want) || h.docker.creates != creates || h.now().Candidate.Open() {
			t.Error(name, err)
		}
	}
	r := good
	r.Tree.Files = strings.Repeat("0", 64)
	refused("missing", r, site.FilesMissing)
	r = good
	r.Folder = "web"
	refused("root folder", r, site.FolderMissing)
	r = good
	r.Folder = "public/storage"
	r.Tree.Folders = "[]"
	refused("a link as root folder", r, site.FolderMissing)
	r = good
	r.Tree.Folders = site.EncodeFolders([]site.Folder{{Path: "cache"}})
	refused("a folder that is not there", r, site.FoldersMissing)
	d, err := tree.Begin(h.host.treeRoot())
	must(t, err)
	must(t, errors.Join(d.File("public/app.php", false, 0, strings.NewReader("")), d.Folder("storage"), d.Folder("bootstrap/cache"), d.Link("public/index.php", "../storage/index.php")))
	r = good
	r.Tree.Files, err = d.Publish(t.Context())
	must(t, err)
	refused("a program that the site can write", r, agent.Refusal(site.FoldersAddress))
	app, err := tree.Dir(h.host.treeRoot(), good.Tree.Files)
	must(t, err)
	must(t, os.Chmod(filepath.Join(app, "public"), 0755|os.ModeSetgid))
	must(t, os.Chmod(filepath.Join(app, "public"), 0777))
	if _, err = h.launch(good); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatal(err)
	}
}

func TestFoldersOfVersions(t *testing.T) {
	h := newFilesLab(t)
	one, two := commitOf(t, h.SiteManager, "one"), commitOf(t, h.SiteManager, "two")
	s := h.deploy(one)
	kept, made := h.mount(s.Active, "/app/storage"), h.mount(s.Active, "/app/bootstrap/cache")
	text := func(want string, path ...string) {
		t.Helper()
		if got, err := os.ReadFile(filepath.Join(path...)); err != nil || string(got) != want {
			t.Fatal(path, string(got), err)
		}
	}
	text("sent with one", kept, "app/seed.txt")
	text("one", made, "base.php")
	// The site writes into both, and the next version comes.
	must(t, os.WriteFile(filepath.Join(kept, "app/upload.txt"), []byte("mine"), 0600))
	must(t, os.WriteFile(filepath.Join(kept, "app/seed.txt"), []byte("mine"), 0600))
	must(t, os.WriteFile(filepath.Join(made, "config.php"), []byte("cache"), 0600))
	s = h.deploy(two)
	if h.mount(s.Active, "/app/storage") != kept || h.mount(s.Active, "/app/bootstrap/cache") == made {
		t.Fatal("wrong folders")
	}
	text("mine", kept, "app/seed.txt")
	text("mine", kept, "app/upload.txt")
	if i, err := os.Lstat(filepath.Join(kept, "framework/views/two")); err != nil || !i.IsDir() {
		t.Fatal("a missing folder was not added", err)
	}
	// Used again for the same files, image and variables.
	must(t, h.Rollback(t.Context(), h.domain, 2))
	s = h.now()
	if h.mount(s.Active, "/app/bootstrap/cache") != made {
		t.Fatal("made a folder that was there")
	}
	text("cache", made, "config.php")
	// A new variable, and the cache could hold the old one.
	_, err := h.ChangeSettings(h.domain, map[string]site.Setting{"APP_NAME": {Value: "new"}})
	must(t, err)
	s = h.deploy(one)
	fresh := h.mount(s.Active, "/app/bootstrap/cache")
	if fresh == made {
		t.Fatal("kept a cache with an old variable")
	}
	if _, err = os.Lstat(filepath.Join(fresh, "config.php")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	// The name of the folder tells nobody a value.
	if strings.Contains(fresh, "new") || filepath.Base(filepath.Dir(fresh)) != s.Active.Tree.Key || len(s.Active.Tree.Key) != 64 {
		t.Fatal(fresh)
	}
	// Data that is gone is never replaced by an empty folder.
	must(t, os.Rename(kept, kept+".away"))
	if _, err = h.launch(two); err == nil || !strings.Contains(err.Error(), "missing at") {
		t.Fatal(err)
	}
}

// A kept folder belongs to the site once a version went online. Before that a
// version that failed must not leave its files to the next one.
func TestFoldersBeforeTheFirstSwitch(t *testing.T) {
	h := newFilesLab(t)
	text := func(want string, file string) {
		t.Helper()
		if got, err := os.ReadFile(file); err != nil && want != "" || string(got) != want {
			t.Fatal(file, string(got), err)
		}
	}
	private := func(page string) (string, string) {
		t.Helper()
		c, err := h.launch(commitOf(t, h.SiteManager, page))
		must(t, err)
		return h.mount(c, "/app/storage"), c.ID
	}
	kept, id := private("one")
	must(t, os.WriteFile(filepath.Join(kept, "app/left.txt"), []byte("one"), 0600))
	must(t, h.Discard(h.domain, id))
	kept, id = private("two")
	text("sent with two", filepath.Join(kept, "app/seed.txt"))
	text("", filepath.Join(kept, "app/left.txt"))
	must(t, h.Discard(h.domain, id))
	// Killed between the two moves.
	must(t, os.Rename(kept, filepath.Join(filepath.Dir(kept), unmade+"x")))
	// Another list does not leave the folder of this version behind.
	other := commitOf(t, h.SiteManager, "none")
	other.Tree.Folders = site.EncodeFolders([]site.Folder{{Path: "bootstrap/cache"}})
	c, err := h.launch(other)
	must(t, err)
	if names, _ := os.ReadDir(filepath.Dir(kept)); slices.ContainsFunc(names, func(e os.DirEntry) bool { return e.Name() == "storage" }) {
		t.Fatal("left something", names)
	}
	must(t, h.Discard(h.domain, c.ID))
	kept, id = private("three")
	text("sent with three", filepath.Join(kept, "app/seed.txt"))
	if names, _ := os.ReadDir(filepath.Dir(kept)); len(names) != 1 {
		t.Fatal("left something", names)
	}
	must(t, h.Activate(t.Context(), h.domain, id, "local", 0))
	must(t, os.WriteFile(filepath.Join(kept, "app/upload.txt"), []byte("mine"), 0600))
	_, id = private("four")
	text("mine", filepath.Join(kept, "app/upload.txt"))
	text("sent with three", filepath.Join(kept, "app/seed.txt"))
	must(t, h.Discard(h.domain, id))

	// Data that was copied in, or that a command wrote, is wanted as well.
	owned := func(h *filesLab) {
		t.Helper()
		must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			if has, err := db.HasFiles(h.now().ID); err != nil || !has {
				t.Error("no data", err)
			}
			return nil
		}))
	}
	for name, change := range map[string]func(*filesLab){
		"copied": func(h *filesLab) {
			must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error { return db.RecordKeptFolder(h.now().ID, "storage") }))
		},
		"command": func(h *filesLab) {
			labSQL(t, h.SiteManager, "INSERT INTO jobs(id,operation,target,step,finished_at) VALUES('one','site.run','"+h.now().ID+"','exit-0',CURRENT_TIMESTAMP)")
		},
		"one-off": func(h *filesLab) {
			seen := &commandSite{setupDocker: h.docker}
			connect := h.connect
			h.connect = func() (candidateEngine, error) { return seen, nil }
			r := commitOf(t, h.SiteManager, "one")
			_, err := h.Run(t.Context(), h.domain, RunOptions{Image: r.Image, Args: []string{"php", "-v"}, version: &site.Candidate{Image: r.Image, Folder: r.Folder, Tree: r.Tree}}, io.Discard)
			must(t, err)
			h.connect = connect
			owned(h)
			// It got new folders, and this is what it wrote.
			must(t, os.WriteFile(filepath.Join(h.host.sites, h.now().ID, h.now().ID, "kept/storage/app/key"), []byte("one-off"), 0600))
		},
		"deployment": func(h *filesLab) {
			s := h.now()
			s.Candidate.Tree = commitOf(t, h.SiteManager, "one").Tree
			must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
				// It has no saved step here, and says so before it gets that far.
				_ = versionRun{m: h.SiteManager, db: db, site: s}.step(t.Context(), h.docker, site.NumberedCommand{Number: 1, Words: []string{"php"}})
				return nil
			}))
			owned(h)
		},
	} {
		h := newFilesLab(t)
		c, err := h.launch(commitOf(t, h.SiteManager, "one"))
		must(t, err)
		kept := h.mount(c, "/app/storage")
		must(t, os.WriteFile(filepath.Join(kept, "app/key"), []byte(name), 0600))
		must(t, h.Discard(h.domain, c.ID))
		change(h)
		_, err = h.launch(commitOf(t, h.SiteManager, "two"))
		must(t, err)
		text(name, filepath.Join(kept, "app/key"))
	}
}

// The site can put a link anywhere in its folder, also where root adds one.
func TestRootFollowsNoLink(t *testing.T) {
	h := newFilesLab(t)
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	kept, outside := h.mount(s.Active, "/app/storage"), t.TempDir()
	must(t, os.RemoveAll(filepath.Join(kept, "framework")))
	must(t, os.Symlink(outside, filepath.Join(kept, "framework")))
	must(t, os.RemoveAll(filepath.Join(kept, "app")))
	must(t, os.WriteFile(filepath.Join(kept, "app"), []byte("mine"), 0600))
	h.deploy(commitOf(t, h.SiteManager, "two"))
	if left, err := os.ReadDir(outside); err != nil || len(left) != 0 {
		t.Fatal("wrote through a link", left, err)
	}
	if target, err := os.Readlink(filepath.Join(kept, "framework")); err != nil || target != outside {
		t.Fatal(target, err)
	}
	// A link in place of the folder itself can only be put there by root.
	must(t, os.RemoveAll(kept))
	must(t, os.Symlink(outside, kept))
	if _, err := h.launch(commitOf(t, h.SiteManager, "three")); err == nil {
		t.Fatal("used a link as a kept folder")
	}
}

// A project can have a folder with any name, also one that we use beside it.
func TestFolderNamesOfOurOwn(t *testing.T) {
	h := newFilesLab(t)
	d, err := tree.Begin(h.host.treeRoot())
	must(t, err)
	names := []site.Folder{{Path: "ready"}, {Path: "new-cache"}, {Path: "new-data", Kept: true}, {Path: "ready.d", Kept: true}}
	for _, f := range names {
		must(t, d.File(f.Path+"/a", false, 1, strings.NewReader("a")))
	}
	must(t, d.File("public/index.php", false, 0, strings.NewReader("")))
	r := commitOf(t, h.SiteManager, "one", names...)
	r.Tree.Files, err = d.Publish(t.Context())
	must(t, err)
	first := h.deploy(r)
	for _, f := range names {
		must(t, os.WriteFile(filepath.Join(h.mount(first.Active, f.Target()), "mine"), nil, 0600))
	}
	// Used again. No path starts with a dot or has a plus sign.
	for _, own := range []string{madeReady, unmade + "x"} {
		if site.ValidFolder(own) == nil {
			t.Fatal("a site can have", own)
		}
	}
	second := h.deploy(r)
	for _, f := range names {
		if _, err := os.Lstat(filepath.Join(h.mount(second.Active, f.Target()), "mine")); err != nil {
			t.Error(f, err)
		}
	}
	kept := filepath.Join(h.host.sites, second.ID, second.ID, keptFolders)
	must(t, sweepDrafts(t.Context(), kept))
	if left, _ := os.ReadDir(kept); len(left) != 2 {
		t.Fatal(left)
	}
}

// Their limits are longer than that of any start.
var cacheCommands = site.EncodeCommands([]site.Command{{Text: "php artisan config:cache", Limit: 30}, {Text: "php artisan view:cache", Limit: 30}})

// Commands that create files always have an open job, their own time, and the
// folders of the version. Whatever starts the version adds that time.
func TestFileCommandsHaveAJob(t *testing.T) {
	h := newFilesLab(t)
	h.tools.additions = func(site.Site, site.Candidate) (site.Addition, error) {
		return site.Addition{Temporary: "/keelstead/tmp"}, nil
	}
	var runs []fileRun
	var fail error
	h.makingFiles(t, func(run fileRun, until time.Time) error {
		runs = append(runs, run)
		must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			open, err := db.OpenCommands()
			if !open[run.job] {
				t.Error("no open job", run.job)
			}
			return err
		}))
		if time.Until(until) < 59*time.Minute || time.Until(until) > time.Hour {
			t.Error("not the time of the commands", time.Until(until))
		}
		if len(run.commands) != 2 || run.commands[1].Words[2] != "view:cache" || run.commands[1].Duration() != 30*time.Minute {
			t.Errorf("%+v", run.commands)
		}
		if _, err := os.Stat(h.mount(run.site.Candidate, "/keelstead/tmp")); err != nil {
			t.Error(err)
		}
		return fail
	})
	once := func(name string) fileRun {
		t.Helper()
		if len(runs) != 1 {
			t.Fatal(name, len(runs))
		}
		run := runs[0]
		runs = nil
		return run
	}
	temporary := func(want ...string) {
		t.Helper()
		var left []string
		entries, _ := os.ReadDir(filepath.Join(h.host.sites, h.now().ID, h.now().ID, temporaries))
		for _, e := range entries {
			left = append(left, e.Name())
		}
		slices.Sort(want)
		if !slices.Equal(left, want) {
			t.Fatal("temporary folders", left, want)
		}
	}
	change := func() {
		t.Helper()
		_, err := h.ChangeSettings(h.domain, map[string]site.Setting{"APP_NAME": {Value: uuid.NewString()}})
		must(t, err)
	}
	r := commitOf(t, h.SiteManager, "one")
	r.Tree.Commands = cacheCommands
	// Until the site owns its kept folders they are filled anew, and the commands
	// run again, because they can write there too.
	private, err := h.launch(r)
	must(t, err)
	once("private")
	must(t, h.Discard(h.domain, private.ID))
	first := h.deploy(r)
	if once("deploy").job != first.Active.ID {
		t.Fatal("the job of another version")
	}
	temporary(first.Active.ID)

	// The same folders again need no command. New variables do.
	must(t, h.Lifecycle(t.Context(), h.domain, "restart", 1))
	if len(runs) != 0 {
		t.Fatal("ran again for the same folders")
	}
	change()
	must(t, h.Lifecycle(t.Context(), h.domain, "restart", 2))
	if once("restart").job != h.now().Active.ID {
		t.Fatal("the job of another version")
	}
	two := commitOf(t, h.SiteManager, "two")
	h.deploy(two)
	must(t, os.RemoveAll(filepath.Join(h.host.sites, first.ID, first.ID, madeFolders)))
	must(t, h.Rollback(t.Context(), h.domain, 4))
	once("rollback")
	must(t, h.Reconcile(t.Context()))
	temporary(h.now().Active.ID)
	for name, start := range map[string]func(s site.Site) error{
		"another port": func(s site.Site) error {
			v := s.Active.Serving
			v.Port = 9090
			return h.ChangeRuntime(t.Context(), h.domain, v, true, s.Revision)
		},
		"put online": func(s site.Site) error {
			labSQL(t, h.SiteManager, "INSERT INTO private_sites(site_id) VALUES('"+s.ID+"')")
			defer labSQL(t, h.SiteManager, "DELETE FROM private_sites")
			fail = errors.New("not today")
			err := h.PutOnline(t.Context(), h.domain, "shop.example.com", s.Revision)
			if !errors.Is(err, site.FilesCommand) {
				t.Fatal(err)
			}
			fail = nil
			return nil
		},
		"another main name": func(s site.Site) error {
			labSQL(t, h.SiteManager, "INSERT INTO site_names(site_id,name,serves,enabled) VALUES('"+s.ID+"','other.test',1,1)")
			defer labSQL(t, h.SiteManager, "DELETE FROM site_names")
			fail = errors.New("not today")
			m := h.SiteManager
			m.router = &routeLab{testRoutes: h.router.(*testRoutes)}
			err := m.ChangeMainName(t.Context(), h.domain, "other.test", s.Revision)
			if !errors.Is(err, site.FilesCommand) {
				t.Fatal(err)
			}
			fail = nil
			return nil
		},
	} {
		must(t, os.RemoveAll(filepath.Join(h.host.sites, first.ID, first.ID, madeFolders)))
		must(t, start(h.now()))
		once(name)
	}
	must(t, h.Reconcile(t.Context()))

	// A command of a version that is not there yet: its folders are made first,
	// under a job of their own.
	seen := &commandSite{setupDocker: h.docker}
	h.connect = func() (candidateEngine, error) { return seen, nil }
	three := commitOf(t, h.SiteManager, "three")
	three.Tree.Commands = cacheCommands
	version := &site.Candidate{Image: three.Image, Folder: three.Folder, Tree: three.Tree}
	ask := func() error {
		_, err := h.Run(t.Context(), h.domain, RunOptions{Image: three.Image, Args: []string{"php", "-v"}, version: version}, io.Discard)
		return err
	}
	steps := func(job string) (step string) {
		must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			open, err := db.HasOpenWork(h.now().ID)
			if open {
				t.Error("left open", job)
			}
			return err
		}))
		return jobOf(t, h.SiteManager, job)
	}
	fail = errors.New("the command failed")
	if err := ask(); !errors.Is(err, site.FilesCommand) {
		t.Fatal(err)
	}
	if got := steps(once("failed").job); got != "site.files failed" {
		t.Fatal(got)
	}
	temporary(h.now().Active.ID)
	fail = nil
	must(t, ask())
	if got := steps(once("made again").job); got != "site.files complete" {
		t.Fatal(got)
	}
	temporary(h.now().Active.ID)
	// The version itself uses what they made.
	waiting, err := h.launch(three)
	must(t, err)
	if len(runs) != 0 {
		t.Fatal("ran again")
	}
	temporary(h.now().Active.ID, waiting.ID)
	must(t, h.Discard(h.domain, waiting.ID))
	temporary(h.now().Active.ID)
	h.docker.starting = func() error { return errors.New("no memory") }
	if _, err = h.launch(three); err == nil || !strings.Contains(err.Error(), "no memory") {
		t.Fatal(err)
	}
	h.docker.starting = nil
	temporary(h.now().Active.ID)
}

func jobOf(t *testing.T, m SiteManager, id string) (job string) {
	t.Helper()
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	defer db.Close()
	must(t, db.QueryRow("SELECT operation||' '||step FROM jobs WHERE id=?", id).Scan(&job))
	return
}

// The program is killed while it makes the folders for a command. Its job and
// its temporary folder go at the next start of the agent, but not a folder that
// something still uses.
func TestLeftTemporaryFolders(t *testing.T) {
	h := newFilesLab(t)
	h.tools.additions = func(site.Site, site.Candidate) (site.Addition, error) {
		return site.Addition{Temporary: "/keelstead/tmp"}, nil
	}
	var job, folder string
	h.makingFiles(t, func(run fileRun, _ time.Time) error {
		job, folder = run.job, h.mount(run.site.Candidate, "/keelstead/tmp")
		panic("killed")
	})
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	r := commitOf(t, h.SiteManager, "two")
	r.Tree.Commands = cacheCommands
	func() {
		defer func() { _ = recover() }()
		_, _ = h.Run(t.Context(), h.domain, RunOptions{Image: r.Image, Args: []string{"php", "-v"}, version: &site.Candidate{Image: r.Image, Folder: r.Folder, Tree: r.Tree}}, io.Discard)
	}()
	there := func(want bool) {
		t.Helper()
		if _, err := os.Stat(folder); err == nil != want {
			t.Fatal(folder, err)
		}
		if _, err := os.Stat(h.mount(s.Active, "/keelstead/tmp")); err != nil {
			t.Fatal("removed the folder of the version that runs", err)
		}
	}
	there(true)
	if got := jobOf(t, h.SiteManager, job); got != "site.files making" {
		t.Fatal(got)
	}
	draft := filepath.Join(h.host.treeRoot(), ".new-left")
	must(t, os.Mkdir(draft, 0700))
	old := time.Now().Add(-time.Hour)
	must(t, os.Chtimes(draft, old, old))

	// A cron run of an older version still has its folder.
	run := activity.Run{ID: uuid.NewString(), Job: uuid.NewString(), Site: s.ID, Due: time.Now(), Started: time.Now()}
	must(t, h.host.withActivity(func(a *activity.Store) error { return a.BeginRun(run) }))
	h.sweepAtStart(t.Context())
	there(true)
	if got := jobOf(t, h.SiteManager, job); got != "site.files failed" {
		t.Fatal(got)
	}
	must(t, h.host.withActivity(func(a *activity.Store) error { return a.EndRun(run.ID, "ok", "", 0, time.Now()) }))
	// So does a command of a deployment that goes on without its agent.
	step := uuid.NewString()
	labSQL(t, h.SiteManager, "INSERT INTO jobs(id,operation,target,step) VALUES('"+step+"','site.command','"+s.ID+"','running')")
	h.sweepAtStart(t.Context())
	there(true)
	labSQL(t, h.SiteManager, "DELETE FROM jobs WHERE id='"+step+"'")
	// And a worker that finishes its last work.
	labSQL(t, h.SiteManager, "INSERT INTO schedulers(environment_id,generation,argv,grace_seconds,enabled,draining) VALUES('"+s.ID+"','"+uuid.NewString()+"','[\"php\"]',10,0,1)")
	h.sweepAtStart(t.Context())
	there(true)
	labSQL(t, h.SiteManager, "DELETE FROM schedulers")
	_, stop := labAgent(t, h.SiteManager)
	stop()
	there(false)
	if _, err := os.Stat(draft); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("left a draft of the store", err)
	}
}

// The program is killed at every write of the folders. The next start finishes
// or repeats the work, and never uses half of it.
func TestFoldersStop(t *testing.T) {
	h := newFilesLab(t)
	r := commitOf(t, h.SiteManager, "one")
	r.Tree.Commands = cacheCommands
	var ran int
	kill := true
	h.makingFiles(t, func(run fileRun, _ time.Time) error {
		ran++
		s, saved := run.site, h.now()
		if saved.Candidate.Tree != s.Candidate.Tree || s.Candidate.Tree.Contents == "" || saved.Candidate.Step != "creating" || h.docker.creates != 0 {
			t.Fatal("the list was not saved before the commands", saved.Candidate)
		}
		must(t, os.WriteFile(filepath.Join(h.mount(s.Candidate, "/app/bootstrap/cache"), "config.php"), []byte{byte('0' + ran)}, 0600))
		if kill {
			panic("killed")
		}
		return nil
	})
	func() {
		defer func() {
			if recover() != "killed" {
				t.Fatal("not killed")
			}
		}()
		_, _ = h.launch(r)
	}()
	must(t, h.Reconcile(t.Context()))
	if h.now().Candidate.Open() {
		t.Fatal(h.now().Candidate)
	}
	// Commands that did not end leave nothing that is used again.
	kill = false
	c, err := h.launch(r)
	must(t, err)
	cache := h.mount(c, "/app/bootstrap/cache")
	if got := read(t, filepath.Join(cache, "config.php")); ran != 2 || string(got) != "2" {
		t.Fatal(ran, string(got))
	}
	must(t, h.Activate(t.Context(), h.domain, c.ID, "local", 0))

	s := h.now()
	x := folderMaker{host: h.host, site: s}
	x.app, _ = tree.Dir(h.host.treeRoot(), r.Tree.Files)
	x.list, err = tree.Read(h.host.treeRoot(), r.Tree.Files)
	must(t, err)
	base := filepath.Join(h.host.sites, s.ID, s.ID)
	key := s.Active.Tree.Key
	again := func(name string, want bool) {
		t.Helper()
		if got, err := x.madeBefore(key, twoFolders); err != nil || got != want {
			t.Fatal(name, got, err)
		}
	}
	again("complete", true)
	must(t, os.Remove(filepath.Join(base, madeFolders, key, madeReady)))
	again("before the mark", false)
	must(t, os.MkdirAll(filepath.Join(base, madeFolders, unmade+"x", "half"), 0700))
	must(t, x.make(t.Context(), key, twoFolders))
	again("before the commands", false)
	must(t, x.ready(key, madeReady))
	again("marked", true)
	must(t, os.RemoveAll(filepath.Join(base, madeFolders, key, "bootstrap+cache")))
	again("a folder is gone", false)
	must(t, os.RemoveAll(filepath.Join(base, madeFolders, key)))
	again("nothing", false)
	must(t, h.host.removeAway(t.Context(), time.Minute))
	if left, _ := os.ReadDir(filepath.Join(base, madeFolders)); len(left) != 0 {
		t.Fatal("left a draft", left)
	}

	// A kept folder: half a draft, and a whole one that is not recorded.
	kept := filepath.Join(base, keptFolders)
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		uploads := site.Folder{Path: "media", Kept: true}
		must(t, os.MkdirAll(filepath.Join(kept, unmade+"x"), 0700))
		dir, err := x.keep(t.Context(), db, uploads)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(dir, "mine"), nil, 0600))
		labSQL(t, h.SiteManager, "DELETE FROM site_folders WHERE path='media'")
		_, err = x.keep(t.Context(), db, uploads)
		must(t, err)
		if _, err = os.Lstat(filepath.Join(dir, "mine")); err != nil {
			t.Fatal("filled twice", err)
		}
		made, err := db.KeptFolder(s.ID, "media")
		if !made {
			t.Fatal("not recorded")
		}
		return err
	}))
	if names, _ := os.ReadDir(kept); len(names) != 2 {
		t.Fatal(names)
	}
}

// Everything in a folder is on the disk before the folder gets its name.
func TestFoldersAreWritten(t *testing.T) {
	h := newFilesLab(t)
	flush := flushFolder
	t.Cleanup(func() { flushFolder = flush })
	var seen []string
	flushFolder = func(f *os.File) error {
		// Kept folders are written from the folder that holds them.
		must(t, filepath.WalkDir(f.Name(), func(name string, e os.DirEntry, err error) error {
			rel, _ := filepath.Rel(filepath.Join(h.host.sites, h.now().ID, h.now().ID), name)
			for i, part := range strings.Split(rel, "/") {
				if i == 1 && !strings.HasPrefix(part, unmade) {
					t.Error("has its name already", rel)
				}
			}
			if err == nil && !e.IsDir() {
				seen = append(seen, filepath.Base(name))
			}
			return err
		}))
		return flush(f)
	}
	_, err := h.launch(commitOf(t, h.SiteManager, "one"))
	must(t, err)
	slices.Sort(seen)
	if !slices.Equal(seen, []string{"base.php", "seed.txt"}) {
		t.Fatal(seen)
	}
	// What the commands wrote is on the disk before the mark that says so.
	r := commitOf(t, h.SiteManager, "two")
	r.Tree.Commands = cacheCommands
	ran, after := false, false
	h.makingFiles(t, func(fileRun, time.Time) error { ran = true; return nil })
	flushFolder = func(f *os.File) error {
		if ran {
			after = true
			if f.Name() != filepath.Dir(h.mount(h.now().Candidate, "/app/bootstrap/cache")) {
				t.Error("another folder", f.Name())
			}
			if _, err := os.Lstat(filepath.Join(f.Name(), madeReady)); err == nil {
				t.Error("marked too early")
			}
		}
		return flush(f)
	}
	must(t, h.Discard(h.domain, h.now().Candidate.ID))
	_, err = h.launch(r)
	must(t, err)
	if !ran || !after {
		t.Fatal("not written after the commands", ran, after)
	}
	// Without it nothing starts.
	h = newFilesLab(t)
	flushFolder = func(*os.File) error { return errors.New("the disk is broken") }
	if _, err = h.launch(commitOf(t, h.SiteManager, "one")); err == nil || !strings.Contains(err.Error(), "the disk is broken") || h.docker.creates != 0 {
		t.Fatal(err)
	}
}

// v0.4.6 adds its PHP settings here.
func TestAdditionToVersions(t *testing.T) {
	h := newFilesLab(t)
	text := "memory_limit=128M\n"
	h.tools.additions = func(site.Site, site.Candidate) (site.Addition, error) {
		return site.Addition{Name: "site.ini", Folder: "/keelstead/php", Text: []byte(text), Values: []string{"PHP_INI_SCAN_DIR=:/keelstead/php"}, Temporary: "/keelstead/tmp"}, nil
	}
	r := commitOf(t, h.SiteManager, "one")
	first := h.deploy(r)
	list, err := first.Active.SavedContents()
	must(t, err)
	ini, tmp := h.mount(first.Active, "/keelstead/php"), h.mount(first.Active, "/keelstead/tmp")
	if len(list.Mounts) != 5 || !slices.Contains(list.Values, "PHP_INI_SCAN_DIR=:/keelstead/php") || string(read(t, filepath.Join(ini, "site.ini"))) != text {
		t.Fatalf("%+v", list)
	}
	for _, m := range list.Mounts {
		if m.Target == "/keelstead/php" && m.Writable || m.Target == "/keelstead/tmp" && !m.Writable {
			t.Fatal(m)
		}
	}
	must(t, os.WriteFile(filepath.Join(tmp, "half an upload"), nil, 0600))
	second := h.deploy(r)
	next := h.mount(second.Active, "/keelstead/tmp")
	if left, err := os.ReadDir(next); err != nil || len(left) != 0 || next == tmp || h.mount(second.Active, "/keelstead/php") != ini {
		t.Fatal(left, err)
	}
	text = "memory_limit=256M\n"
	if third := h.deploy(r); h.mount(third.Active, "/keelstead/php") == ini || string(read(t, filepath.Join(ini, "site.ini"))) != "memory_limit=128M\n" {
		t.Fatal("changed the file of a version that runs")
	}
	must(t, os.Chmod(filepath.Join(ini, "site.ini"), 0644))
	text = "memory_limit=128M\n"
	if _, err = h.launch(r); err == nil {
		t.Fatal("used a file that was changed")
	}
	// A variable of the site with the same name is refused by name, before any
	// container, and in the form as soon as a version with it is online.
	if _, err = h.ChangeSettings(h.domain, map[string]site.Setting{"TMPDIR": {Value: "/uploads"}}); err != nil {
		t.Fatal(err)
	}
	must(t, os.Chmod(filepath.Join(ini, "site.ini"), 0444))
	add := h.tools.additions
	h.tools.additions = func(s site.Site, c site.Candidate) (site.Addition, error) {
		a, err := add(s, c)
		a.Values = append(a.Values, "TMPDIR=/keelstead/tmp")
		return a, err
	}
	creates := h.docker.creates
	if _, err = h.launch(r); !errors.Is(err, agent.Refusal(site.FilesSetting)) || !strings.Contains(err.Error(), "TMPDIR") || h.docker.creates != creates {
		t.Fatal(err)
	}
	if _, err = h.ChangeSettings(h.domain, map[string]site.Setting{"TMPDIR": {Unset: true}}); err != nil {
		t.Fatal(err)
	}
	h.deploy(r)
	if _, err = h.ChangeSettings(h.domain, map[string]site.Setting{"TMPDIR": {Value: "/uploads"}}); !errors.Is(err, site.FilesSetting) || !strings.Contains(err.Error(), "TMPDIR") {
		t.Fatal(err)
	}
	value := "/uploads"
	form := management.Selection{Name: "TMPDIR", Kind: "setting", Mode: "add", Value: &value, Draft: "test"}
	if _, _, err = h.ManagementDeployment(t.Context(), h.now().ID, "env-set", form); !errors.Is(err, agent.Refusal(site.FilesSetting)) {
		t.Fatal(err)
	}
	// The message must not send anybody to the image, which knows nothing of it.
	if text := site.FilesSetting.Error(); strings.Contains(text, "SERVER_ROOT") || strings.Contains(text, "image") {
		t.Error(text)
	}
	for name, bad := range map[string]site.Addition{
		"over the code":   {Name: "a", Folder: "/app/public"},
		"without a name":  {Folder: "/keelstead/php"},
		"a path":          {Name: "../a", Folder: "/keelstead/php"},
		"a text alone":    {Text: []byte("x")},
		"one in another":  {Name: "a", Folder: "/keelstead/php", Temporary: "/keelstead/php/tmp"},
		"the visitors":    {Values: []string{site.VisitorVariable + "=/x"}},
		"the root folder": {Values: []string{"SERVER_ROOT=/app"}},
		"no value":        {Values: []string{"X"}},
		"system":          {Temporary: "/etc"},
	} {
		if bad.Validate() == nil {
			t.Error("accepted", name)
		}
	}
}

// madeFromFiles makes the online site of a lab one from files. The labs set up
// sites from images.
func (h *setupHost) madeFromFiles(t *testing.T, s site.Site, r site.Release) {
	t.Helper()
	app, err := tree.Dir(h.host.treeRoot(), r.Tree.Files)
	must(t, err)
	labSQL(t, h.SiteManager, "INSERT INTO release_files(job_id,files,folders,commands,origin,revision,key,contents) VALUES('"+s.Active.ID+"','"+r.Tree.Files+"','"+r.Tree.Folders+"','','zip','','"+strings.Repeat("a", 64)+"','"+
		site.Contents{Mounts: []site.Mount{{Source: app, Target: "/app"}}}.Encode()+"')")
}

// A site that serves files goes to staging and back. The staging copy and
// production have the same image all the time.
func TestStagingAndPromotionFromFiles(t *testing.T) {
	ownFolders(t)
	h, prod := commandsLabAt(t, 33)
	h.tools.partial = true
	lab := &filesLab{h, t, prod.Domain}
	made := 0
	h.makingFiles(t, func(_ fileRun, until time.Time) error {
		made++
		if time.Until(until) < 59*time.Minute {
			t.Error("a promotion does not wait for the commands", time.Until(until))
		}
		return nil
	})
	one, two := commitOf(t, h.SiteManager, "one"), commitOf(t, h.SiteManager, "two")
	one.Image, two.Image = prod.Active.Image, prod.Active.Image
	h.madeFromFiles(t, prod, one)
	prod = lab.now()

	in := management.Selection{StageDomain: stageTarget}
	prod = applyDeployment(t, h.SiteManager, prod, "stage-prepare", in)
	facts, err := h.ManagementStaging(t.Context(), prod.ID)
	must(t, err)
	in.Baseline = facts.BaselineID
	prod = applyDeployment(t, h.SiteManager, prod, "stage-create", in)
	st, err := h.recorded(stageTarget)
	must(t, err)
	st = applyDeployment(t, h.SiteManager, st, "stage-approve-repository", management.Selection{Repository: prod.Repository})
	st = h.stageLaunch(t, st, updateDigest)
	st = applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	if !st.Active.SameRelease(prod.Active) || !strings.Contains(lab.mount(st.Active, "/app/storage"), st.ID) {
		t.Fatal(st.Active.Tree)
	}
	started := func() []string {
		out := h.docker.deploy.started
		h.docker.deploy.started = nil
		return out
	}
	started()

	// Only the port moves. That runs no commands, but another commit does.
	stage := &filesLab{h, t, stageTarget}
	moved := st.Active.Release()
	moved.Serving = site.Serving{Port: 9090}
	_, err = stage.launch(moved)
	must(t, err)
	runs := func() (yes bool) {
		must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) (e error) {
			yes, e = newVersion(db, stage.now())
			return
		}))
		return
	}
	if runs() {
		t.Fatal("commands for another port")
	}
	must(t, h.Discard(stageTarget, stage.now().Candidate.ID))
	changed := two
	changed.Serving = site.Serving{Port: 9090}
	_, err = stage.launch(changed)
	must(t, err)
	if !runs() {
		t.Fatal("another commit on another port skipped its commands")
	}
	must(t, h.Discard(stageTarget, stage.now().Candidate.ID))

	// Without a test in staging the migration of this commit is refused.
	_, err = stage.launch(two)
	must(t, err)
	st = applyDeployment(t, h.SiteManager, stage.now(), "stage-activate", onStage(stage.now(), 0))
	started()
	if _, _, err = h.ManagementDeployment(t.Context(), prod.ID, "stage-promote", management.Selection{}); !errors.Is(err, agent.Refusal("migration_untested")) {
		t.Fatal(err)
	}
	three := commitOf(t, h.SiteManager, "three")
	three.Image, three.Tree.Commands = prod.Active.Image, cacheCommands
	_, err = stage.launch(three)
	must(t, err)
	applyDeployment(t, h.SiteManager, stage.now(), "stage-activate", onStage(stage.now()))
	started()
	h.docker.deploy.versions = nil
	made = 0

	h.tools.partial = false
	if _, _, err = h.ManagementDeployment(t.Context(), prod.ID, "stage-promote", management.Selection{}); !errors.Is(err, agent.Refusal(site.FilesUnsaved)) {
		t.Fatal(err)
	}
	h.tools.partial = true
	p, _, err := h.ManagementDeployment(t.Context(), prod.ID, "stage-promote", management.Selection{})
	must(t, err)
	if len(p.Commands) != 3 {
		t.Fatalf("the promotion leaves out its commands: %+v", p.CommandReview)
	}
	if !reflect.DeepEqual(p.TargetCode, &management.Code{Files: three.Tree.Files, Origin: "zip"}) || p.CurrentCode == nil || p.CurrentCode.Files != one.Tree.Files {
		t.Fatalf("%+v %+v", p.CurrentCode, p.TargetCode)
	}
	j, r := reviewDeployment(t, h.SiteManager, prod, "stage-promote", management.Selection{})
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	if got := started(); !slices.Equal(got, []string{configLine, viewLine, migrateLine, clearLine, syncLine}) {
		t.Fatal(got)
	}
	if made != 1 {
		t.Fatal("commands that create files ran", made)
	}
	now := lab.now()
	if now.Active.Tree.Files != three.Tree.Files || !strings.Contains(lab.mount(now.Active, "/app/storage"), prod.ID) {
		t.Fatal(now.Active.Tree)
	}
	// The migration ran before the version existed, with the same folders.
	for i, v := range h.docker.deploy.versions {
		if v.Tree.Files != three.Tree.Files || v.Tree.Contents != now.Active.Tree.Contents {
			t.Fatal(i, v.Tree)
		}
	}

	// Without saved commands the new version itself makes its folders.
	// Another promotion needs a new copy. The lab only says that there is one.
	labSQL(t, h.SiteManager, "DELETE FROM command_sets WHERE site_id='"+prod.ID+"'; UPDATE clone_baselines SET revision="+fmt.Sprint(now.Revision)+",deployment_id='"+now.Active.ID+"',release_id='"+now.Active.ReleaseID+"' WHERE job_id='"+stage.now().BaselineID+"'")
	four := commitOf(t, h.SiteManager, "four")
	four.Image, four.Tree.Commands = prod.Active.Image, cacheCommands
	_, err = stage.launch(four)
	must(t, err)
	applyDeployment(t, h.SiteManager, stage.now(), "stage-activate", onStage(stage.now()))
	made = 0
	j, r = reviewDeployment(t, h.SiteManager, now, "stage-promote", management.Selection{})
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success || made != 1 || lab.now().Active.Tree.Files != four.Tree.Files {
		t.Fatal(out, made)
	}
}

func TestPrepareFilesEntry(t *testing.T) {
	h := newFilesLab(t)
	good := FileSource{Origin: "ci", Revision: strings.Repeat("a", 40), Size: 3, SHA256: strings.Repeat("b", 64)}
	body := strings.NewReader("abc")
	for name, change := range map[string]func(*FileSource){
		"origin": func(f *FileSource) { f.Origin = "ftp" }, "commit": func(f *FileSource) { f.Revision = "main" },
		"no commit": func(f *FileSource) { f.Revision = "" }, "size": func(f *FileSource) { f.Size = 0 },
		"too large": func(f *FileSource) { f.Size = maxArchive + 1 }, "digest": func(f *FileSource) { f.SHA256 = strings.Repeat("B", 64) },
	} {
		f := good
		change(&f)
		if _, err := h.PrepareFiles(t.Context(), h.domain, f, body); !errors.Is(err, agent.Refusal("invalid")) {
			t.Error(name, err)
		}
	}
}

// Until backups hold files, nothing saves such a site alone and nothing deletes
// it. A full backup works, and says by name what is not in it.
// Its files are in the backup, its kept folders are not.
func TestBackupWithoutFiles(t *testing.T) {
	h := newFilesLab(t)
	other := h.with(t, "plain.test")
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	before := read(t, h.host.database())
	old, err := h.ManagementServerBackups(t.Context())
	must(t, err)
	refused := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, site.FilesUnsaved) && !errors.Is(err, agent.Refusal(site.FilesUnsaved)) {
			t.Error(name, err)
		}
		if !bytes.Equal(before, read(t, h.host.database())) {
			t.Error("changed the inventory", name)
		}
	}
	_, err = h.Backup(t.Context(), h.domain, "test")
	refused("backup", err)
	_, err = h.schedule(h.domain, "03:00", scheduler{ctl: func(...string) error { t.Error("wrote a timer"); return nil }})
	refused("schedule", err)
	refused("retire", h.Delete(t.Context(), h.domain, Confirmation(s)))
	for _, op := range []string{"site-backup-offsite", "site-schedule", "retire"} {
		_, _, err = h.ManagementDeployment(t.Context(), s.ID, op, management.Selection{Daily: "03:00", Mode: "local"})
		refused(op, err)
	}
	must(t, h.withInventory(true, func(db *inventory.Store, server inventory.Server) error {
		for name, run := range map[string]func() error{
			"safety": func() error { _, e := h.backupLocked(t.Context(), db, server, h.domain, "test"); return e },
			"promotion": func() error {
				return h.preparePromotion(t.Context(), db, s, PromotionRequest{Stage: h.domain}, new(PromotionPlan))
			},
			"database": func() error { _, e := h.removalPlan(t.Context(), db, s, "second"); return e },
		} {
			refused(name, run())
		}
		return nil
	}))
	if h.now().Stopped || h.docker.removes != 0 {
		t.Fatal("the site is not as it was")
	}
	// A site from an image, on the same server, has all of it.
	r, _, _ := openBackup(t, h.SiteManager, h.key, "plain.test")
	if len(r.WithoutFiles) != 0 {
		t.Fatal(r)
	}
	r, m, data := openBackup(t, h.SiteManager, h.key, "")
	if !slices.Equal(r.WithoutFiles, []string{h.domain}) || len(m.Environments) != 2 || !slices.Equal(savedFiles(m), []string{s.Active.Tree.Files}) {
		t.Fatal(r, len(m.Environments))
	}
	for _, env := range m.Environments {
		if env.WithoutFiles != (env.Site.ID == s.ID) {
			t.Error(env.Site.Domain, env.WithoutFiles)
		}
	}
	points, err := h.ManagementServerBackups(t.Context())
	must(t, err)
	if len(points.Items) != len(old.Items)+1 || points.Items[0].ID != r.ID || !slices.Equal(points.Items[0].WithoutFiles, []string{h.domain}) {
		t.Fatalf("%+v", points.Items)
	}

	// The restore brings back the others. This one stays stopped, keeps its
	// record of data, and never starts with empty folders.
	target, run := restoreFixture(t, h.SiteManager, r.ID, data)
	plan, err := run("")
	must(t, err)
	if !slices.Equal(plan.WithoutFiles, []string{h.domain}) {
		t.Fatal(plan.WithoutFiles)
	}
	h.docker.creates, h.docker.pulls = 0, 0
	plan, err = run(plan.Confirmation)
	must(t, err)
	if len(plan.NotStarted) != 0 {
		t.Fatal("tried to start it", plan.NotStarted)
	}
	// It needs no image either, so a missing one does not stop the others.
	if h.docker.creates != 1 || h.docker.pulls != 1 {
		t.Fatal("containers", h.docker.creates, "images", h.docker.pulls)
	}
	back, err := target.recorded(h.domain)
	must(t, err)
	if !back.Stopped || back.Active.Tree.Files != s.Active.Tree.Files {
		t.Fatal(back)
	}
	if _, err = tree.Verify(t.Context(), target.host.treeRoot(), s.Active.Tree.Files); err != nil {
		t.Fatal("its code is not there", err)
	}
	if up, err := target.recorded(other); err != nil || up.Stopped || up.Active.ContainerID == "" {
		t.Fatal(up, err)
	}
	if err = target.Lifecycle(t.Context(), h.domain, "start", 0); !errors.Is(err, site.FilesMissing) {
		t.Fatal("started without files", err)
	}
	must(t, target.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		if made, err := db.KeptFolder(s.ID, "storage"); err != nil || !made {
			t.Fatal("forgot that the site had data", err)
		}
		return nil
	}))
}

// Files that were only tried do not make a site one from files. One that is
// refused, or has old data in a kept folder, never stops the restore of others.
func TestMixedSitesInBackups(t *testing.T) {
	h := newFilesLab(t)
	image := stageRepo + "@sha256:" + strings.Repeat("e", 64)
	try := func(domain string, r site.Release) (c site.Candidate, err error) {
		err = h.updateSite(t.Context(), domain, false, func(db *inventory.Store, s site.Site) (e error) {
			c, e = h.launchPrivate(t.Context(), db, s, r, s.Revision, "")
			return
		})
		return
	}
	online := func(domain string) site.Site {
		t.Helper()
		c, err := h.Launch(t.Context(), domain, image, 0)
		must(t, err)
		must(t, h.Activate(t.Context(), domain, c.ID, "local", 0))
		s, err := h.recorded(domain)
		must(t, err)
		return s
	}
	// Files first, then an image: tried.test never served its files, and
	// left.test may have, for a moment.
	for _, domain := range []string{"tried.test", "left.test"} {
		_, err := h.Create(site.Spec{Domain: domain, Type: "php", Health: "/", Port: 8080})
		must(t, err)
		must(t, h.Authorize(domain, stageRepo))
		c, err := try(domain, commitOf(t, h.SiteManager, "one"))
		must(t, err)
		must(t, h.Discard(domain, c.ID))
	}
	tried, left := online("tried.test"), online("left.test")
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		return db.RecordKeptFolder(left.ID, "storage")
	}))
	// An image first, then files.
	image2 := h.with(t, "plain.test")
	if _, err := try(image2, commitOf(t, h.SiteManager, "one")); !errors.Is(err, site.FilesImage) {
		t.Fatal(err)
	}
	h.deploy(commitOf(t, h.SiteManager, "one"))

	for domain, free := range map[string]bool{"tried.test": true, "plain.test": true, "left.test": false, h.domain: false} {
		s, err := h.recorded(domain)
		must(t, err)
		_, err = h.Backup(t.Context(), domain, "test")
		if free != (err == nil) || !free && !errors.Is(err, site.FilesUnsaved) {
			t.Error("backup", domain, err)
		}
		must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
			err := h.preparePromotion(t.Context(), db, s, PromotionRequest{Stage: h.domain}, new(PromotionPlan))
			if err == nil || free == errors.Is(err, site.FilesUnsaved) {
				t.Error("promotion", domain, err)
			}
			return nil
		}))
	}
	r, m, data := openBackup(t, h.SiteManager, h.key, "")
	slices.Sort(r.WithoutFiles)
	if !slices.Equal(r.WithoutFiles, []string{"left.test", h.domain}) {
		t.Fatal(r.WithoutFiles)
	}
	// Even a flag that says too much stops nobody.
	if len(m.Environments) != 4 {
		t.Fatal(len(m.Environments))
	}
	target, run := restoreFixture(t, h.SiteManager, r.ID, data)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	for domain, stopped := range map[string]bool{"tried.test": false, "plain.test": false, "left.test": false, h.domain: true} {
		s, err := target.recorded(domain)
		if err != nil || s.Stopped != stopped || !stopped && s.Active.ContainerID == "" {
			t.Error(domain, s.Stopped, err)
		}
	}
	must(t, h.Delete(t.Context(), tried.Domain, Confirmation(tried)))
	if err := h.Delete(t.Context(), left.Domain, Confirmation(left)); !errors.Is(err, site.FilesUnsaved) {
		t.Error("retired", err)
	}
}

// A site that is retired in spite of that is not deleted for good.
func TestPurgeKeepsFiles(t *testing.T) {
	h := newFilesLab(t)
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	h.tools.partial = true
	must(t, h.Delete(t.Context(), h.domain, Confirmation(s)))
	p, err := inventory.PreviewRetired(t.Context(), h.host.database(), s.ID)
	must(t, err)
	if !slices.ContainsFunc(p.Blockers, func(b string) bool { return strings.Contains(b, "files that no backup has") }) {
		t.Fatal(p.Blockers)
	}
}

// with adds a site from an image that is online.
func (h *filesLab) with(t *testing.T, domain string) string {
	t.Helper()
	_, err := h.Create(site.Spec{Domain: domain, Type: "php", Health: "/", Port: 8080})
	must(t, err)
	must(t, h.Authorize(domain, stageRepo))
	c, err := h.Launch(t.Context(), domain, stageRepo+"@sha256:"+strings.Repeat("e", 64), 0)
	must(t, err)
	must(t, h.Activate(t.Context(), domain, c.ID, "local", 0))
	return domain
}
