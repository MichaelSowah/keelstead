// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// newCleanLab has one version, and nothing else in the store of files.
func newCleanLab(t *testing.T) *deployLab {
	t.Helper()
	x := newDeployLab(t)
	x.forget(t)
	for _, name := range x.trees(t) {
		if name != x.first.Active.Tree.Files {
			must(t, os.RemoveAll(filepath.Join(x.host.treeRoot(), name)))
		}
	}
	return x
}

// next deploys a ZIP whose files nobody had, and forgets its checks, as a day
// later.
func (x *deployLab) next(t *testing.T, text string) site.Site {
	t.Helper()
	s := applyDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: x.zipped(t, page(text, nil)).ID})
	x.forget(t)
	return s
}

func (x *deployLab) forget(t *testing.T) {
	t.Helper()
	x.sql(t, "DELETE FROM prepared_files")
	entries, err := os.ReadDir(x.host.incoming())
	must(t, err)
	for _, e := range entries {
		if e.IsDir() {
			must(t, os.RemoveAll(filepath.Join(x.host.incoming(), e.Name())))
		}
	}
}

func (x *deployLab) store(t *testing.T, s site.Site, name string) (left []string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(x.host.sites, s.ApplicationID, s.ID, name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, e := range entries {
		left = append(left, e.Name())
	}
	return
}

func (x *deployLab) kept(t *testing.T, want ...site.Site) {
	t.Helper()
	var files []string
	for _, s := range want {
		files = append(files, s.Active.Tree.Files)
	}
	slices.Sort(files)
	if got := x.trees(t); !slices.Equal(got, slices.Compact(files)) {
		t.Fatalf("%q instead of %q", got, files)
	}
	if old, err := tree.Replaced(x.host.treeRoot()); err != nil || len(old) != 0 {
		t.Fatal(old, err)
	}
}

// The two newest different sets of files stay, and only the folders of versions
// that can start with them. Everything else goes, so the disk does not fill up.
func TestCleanUpKeepsTwoSets(t *testing.T) {
	x := newCleanLab(t)
	x.tools.additions = func(_ site.Site, c site.Candidate) (site.Addition, error) {
		return site.Addition{Name: "limits.ini", Folder: "/keelstead/limits", Text: []byte(c.Tree.Files)}, nil
	}
	clean := func() { t.Helper(); must(t, x.cleanVersions(t.Context())) }
	last, now := x.now(), x.now()
	for i := range 6 {
		last, now = now, x.next(t, fmt.Sprint("page ", i))
		clean()
		x.kept(t, last, now)
		if made, added := x.store(t, now, madeFolders), x.store(t, now, addedFiles); len(made) > 2 || !slices.Contains(made, now.Active.Tree.Key) || !slices.Contains(made, last.Active.Tree.Key) || len(added) > 2 || i > 0 && len(added) != 2 {
			t.Fatal(made, added)
		}
	}
	// Another image and other settings are no other files.
	for i := range 3 {
		must(t, x.set(fmt.Sprint("NAME", i)))
		now = applyDeployment(t, x.SiteManager, now, "update", management.Selection{Prepared: x.sameFiles(t, []string{"8.4", "8.5"}[i%2]).ID})
		x.forget(t)
		clean()
		x.kept(t, last, now)
		if made := x.store(t, now, madeFolders); len(made) > 2 {
			t.Fatal(made)
		}
	}
	list, err := x.ManagementReleases(t.Context(), now.ID, 50)
	must(t, err)
	for i, r := range list {
		want := i < 5 // Four with the newest files, one with those before.
		if r.Kept == nil || *r.Kept != want {
			t.Fatal(i, r.Kept)
		}
	}
	// What is kept is enough for the way back.
	p, _, err := x.ManagementRollback(t.Context(), now.ID)
	if err != nil || !p.Eligible {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err = tree.Verify(t.Context(), x.host.treeRoot(), last.Active.Tree.Files); err != nil {
		t.Fatal(err)
	}
	// The kept folder has data.
	if got := x.store(t, now, keptFolders); !slices.Equal(got, []string{"storage"}) {
		t.Fatal(got)
	}
}

// A cron job of an old version can run for hours, and a check, a backup, a
// staging copy or a version that waits needs its files too.
func TestCleanUpLeavesWhatIsUsed(t *testing.T) {
	x := newCleanLab(t)
	first := x.now()
	clean := func() { t.Helper(); must(t, x.cleanVersions(t.Context())) }
	list, err := first.Active.SavedContents()
	must(t, err)
	var used []engine.UsedFolder
	for _, m := range list.Mounts {
		used = append(used, engine.UsedFolder{Path: m.Source, Created: time.Now()})
	}
	x.docker.used = used
	two, three := x.next(t, "two"), x.next(t, "three")
	clean()
	x.kept(t, first, two, three)
	if !slices.Contains(x.store(t, first, madeFolders), first.Active.Tree.Key) {
		t.Fatal("took a folder that a container has")
	}
	// Without an answer from Docker nothing goes.
	x.docker.used, x.docker.usedErr = nil, errors.New("Docker is not running")
	if err = x.cleanVersions(t.Context()); err == nil {
		t.Fatal("does not say why")
	}
	x.kept(t, first, two, three)
	x.docker.usedErr = nil
	// Somebody reads it, such as a backup.
	done, err := tree.Hold(t.Context(), x.host.treeRoot(), first.Active.Tree.Files)
	must(t, err)
	clean()
	x.kept(t, first, two, three)
	done()
	// A start of a cron job has read which version is online, but has no
	// container yet.
	starts, err := x.host.lockRuns(t.Context(), true)
	must(t, err)
	old := cleanWait
	cleanWait = 200 * time.Millisecond
	t.Cleanup(func() { cleanWait = old })
	clean()
	x.kept(t, first, two, three)
	must(t, starts.Close())
	// A check that publishes its files has the lock of the store.
	done, err = x.host.lockTrees(t.Context())
	must(t, err)
	clean()
	x.kept(t, first, two, three)
	done()
	// Nor does it wait for a long change of another site.
	must(t, x.inventoryContext(t.Context(), true, func(*inventory.Store, inventory.Server) error { return x.cleanVersions(t.Context()) }))
	x.kept(t, first, two, three)
	cleanWait = old
	clean()
	x.kept(t, two, three)

	// A staging copy has the oldest, a waiting version an open one, and a
	// finished check its own.
	x.staged(t)
	stage := x.stageOnline(t, management.Selection{Digest: releaseDigest(three.Active)})
	four, five := x.next(t, "four"), x.next(t, "five")
	clean()
	x.kept(t, stage, four, five)
	r := commitOf(t, x.SiteManager, "waits")
	r.Image = five.Active.Image
	_, err = x.launch(r)
	must(t, err)
	c := x.zipped(t, page("checked", nil))
	clean()
	if got := x.trees(t); len(got) != 5 || !slices.Contains(got, r.Tree.Files) {
		t.Fatal(got)
	}
	if c = x.wait(t, c.ID); c.Changed != "" {
		t.Fatalf("%+v", c)
	}
}

// takeAway asks no site for its server: there is one, and a site of another one
// cannot be saved. Otherwise its files would belong to nobody.
func TestEverySiteIsOfThisServer(t *testing.T) {
	x := newCleanLab(t)
	must(t, x.inventoryContext(t.Context(), true, func(db *inventory.Store, h inventory.Server) error {
		if _, err := db.Register(uuid.NewString(), site.Spec{Type: "php", Domain: "other.test", Port: 8080, Health: "/"}); err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
			t.Fatal(err)
		}
		_, err := db.Register(h.ID, site.Spec{Type: "php", Domain: "other.test", Port: 8080, Health: "/"})
		return err
	}))
}

// A new site can have the files of an old version here. Only its check says so.
func TestCleanUpLeavesTheCheckOfANewSite(t *testing.T) {
	x := newCleanLab(t)
	first := x.now()
	two, three := x.next(t, "two"), x.next(t, "three")
	if c := x.checked(t, "", management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, page("one", nil)))}); c.State != "ready" {
		t.Fatalf("%+v", c)
	}
	must(t, x.cleanVersions(t.Context()))
	x.kept(t, first, two, three)
	x.forget(t)
	must(t, x.cleanVersions(t.Context()))
	x.kept(t, two, three)
}

// Damaged files got another name when the same ones came again. A container that
// started before that runs with them.
func TestCleanUpOfReplacedFiles(t *testing.T) {
	x := newCleanLab(t)
	s := x.now()
	root, name := x.host.treeRoot(), s.Active.Tree.Files
	app, err := tree.Dir(root, name)
	must(t, err)
	must(t, os.Chmod(app+"/public/index.php", 0600))
	must(t, os.WriteFile(app+"/public/index.php", []byte("damaged"), 0600))
	x.zipped(t, page("one", nil))
	x.forget(t)
	old, err := tree.Replaced(root)
	if err != nil || len(old) != 1 {
		t.Fatal(old, err)
	}
	x.docker.used = []engine.UsedFolder{{Path: app, Created: time.Now().Add(-time.Hour)}}
	must(t, x.cleanVersions(t.Context()))
	if again, err := tree.Replaced(root); err != nil || !slices.Equal(again, old) {
		t.Fatal(again, err)
	}
	x.docker.used[0].Created = time.Now().Add(time.Minute) // It started anew.
	must(t, x.cleanVersions(t.Context()))
	x.kept(t, s)
	// So does what a stopped clean-up left.
	left := filepath.Join(x.host.sites, s.ApplicationID, s.ID, madeFolders, unmade+"left")
	must(t, os.MkdirAll(left+"/cache", 0700))
	must(t, os.Mkdir(filepath.Join(root, ".old-"+strings.Repeat("a", 64)+"-x"), 0700))
	must(t, x.cleanVersions(t.Context()))
	x.kept(t, s)
	if _, err = os.Lstat(left); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// The agent cleans up after each deployment, not only every hour.
func TestCleanUpAfterADeployment(t *testing.T) {
	x := newCleanLab(t)
	x.next(t, "two")
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { defer close(ended); x.serveFiles(ctx, nil) }()
	defer func() { stop(); <-ended }()
	first := x.first.Active.Tree.Files
	applyDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: x.zipped(t, page("three", nil)).ID})
	for range 500 {
		if !slices.Contains(x.trees(t), first) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal(x.trees(t))
}
