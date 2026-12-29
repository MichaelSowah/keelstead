// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// composes stands in for Composer. The packages differ for each PHP version.
func (x *sourceLab) composes(t *testing.T) *[]string {
	t.Helper()
	var runs []string
	x.tools.packages.install = func(_ context.Context, d *tree.Draft, in packageRequest, _ func(string)) (packageReport, error) {
		text := in.Image.PHP + " " + string(read(t, in.Project+"/composer.lock"))
		runs = append(runs, text)
		return packageReport{Count: 1}, d.File("vendor/autoload.php", false, int64(len(text)), strings.NewReader(text))
	}
	return &runs
}

func (x *deployLab) sameFiles(t *testing.T, version string) management.FileCheck {
	t.Helper()
	c := x.checked(t, x.now().ID, management.CheckInput{Source: "online", PHP: version})
	if c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	return c
}

func (x *deployLab) paths(t *testing.T, files string) (names []string) {
	t.Helper()
	list, err := tree.Read(x.host.treeRoot(), files)
	must(t, err)
	for _, e := range list.Entries {
		names = append(names, e.Path)
	}
	return
}

// Another PHP version is a new version of the files that are online. Nobody
// sends them again and nothing asks GitHub. Composer runs again, because it made
// vendor.
func TestAnotherPHPVersion(t *testing.T) {
	x := newDeployLab(t)
	runs := x.composes(t)
	x.hub.Repo("acme/shop", false)
	id := x.now().ID
	commit := x.hub.Push("acme/shop", "one", page("one", map[string]string{"composer.json": "{}", "composer.lock": "lock", "database/migrations/1.php": "x"}))
	x.sql(t, "INSERT INTO file_sources(site_id,repository,branch,folder) VALUES(?,'acme/shop','main','')", id)
	c := x.checked(t, id, management.CheckInput{Source: "git"})
	first := applyDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: c.ID})
	asked := len(x.hub.Asked())
	install := x.tools.packages.install
	x.tools.packages.install = func(ctx context.Context, d *tree.Draft, in packageRequest, say func(string)) (packageReport, error) {
		if gone, err := tree.TakeAway(x.host.treeRoot(), first.Active.Tree.Files); gone || err != nil {
			t.Error("the files went away while a check copies them", err)
		}
		return install(ctx, d, in, say)
	}
	c = x.sameFiles(t, "8.4")
	if c.PHP != "8.4" || c.Source != "online" || c.Commit == nil || c.Commit.ID != commit || !c.Commit.Online || len(c.Migrations) != 0 || c.Packages == nil || c.Packages.State != "installed" ||
		!slices.Equal(*runs, []string{"8.5 lock", "8.4 lock"}) || c.Steps[0].State != "skipped" || len(x.hub.Asked()) != asked {
		t.Fatalf("%+v %q", c, *runs)
	}
	// Another source for the next deployment does not matter for this one.
	x.sql(t, "UPDATE file_sources SET repository='acme/other'")
	next := applyDeployment(t, x.SiteManager, first, "update", management.Selection{Prepared: c.ID})
	image, err := x.phpImage("8.4")
	must(t, err)
	v := next.Active.Tree
	if next.Active.Image != image.Image || v.Files == first.Active.Tree.Files || v.Name != "acme/shop" || v.Revision != commit || v.Origin != "github" || v.Folders != first.Active.Tree.Folders {
		t.Fatalf("%+v", next.Active)
	}
	if a, b := x.paths(t, first.Active.Tree.Files), x.paths(t, v.Files); !slices.Equal(a, b) || !slices.Contains(b, "vendor/autoload.php") {
		t.Fatal(a, b)
	}
	if list, err := x.ManagementReleases(t.Context(), id, 5); err != nil || list[0].Code.PHP != "8.4" || list[1].Code.PHP != "8.5" {
		t.Fatalf("%+v %v", list, err)
	}
	if p, _, err := x.ManagementRollback(t.Context(), id); err != nil || !p.Eligible || p.TargetCode.PHP != "8.5" {
		t.Fatalf("%+v %v", p, err)
	}
}

// Files that came with vendor, or need none, stay as they are.
func TestSameFilesForAnotherImage(t *testing.T) {
	x := newDeployLab(t)
	x.tools.packages.install = func(context.Context, *tree.Draft, packageRequest, func(string)) (packageReport, error) {
		t.Error("ran Composer")
		return packageReport{}, nil
	}
	one := applyDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: x.zipped(t, page("two", map[string]string{"composer.json": "{}", "vendor/acme/lib/a.php": "x"})).ID})
	trees := x.trees(t)
	c := x.sameFiles(t, "8.4")
	if c.File != "shop.zip" || c.Packages == nil || c.Packages.State != "sent" || c.Packages.Count != 1 || c.Files != 5 {
		t.Fatalf("%+v %+v", c, c.Packages)
	}
	next := applyDeployment(t, x.SiteManager, one, "update", management.Selection{Prepared: c.ID})
	if next.Active.Tree.Choice() != one.Active.Tree.Choice() || next.Active.Image == one.Active.Image || !slices.Equal(x.trees(t), trees) {
		t.Fatalf("%+v", next.Active)
	}
	// Those of the version that is online are meant, whichever that is.
	c = x.sameFiles(t, "8.5")
	applyDeployment(t, x.SiteManager, next, "update", management.Selection{Prepared: x.zipped(t, page("three", nil)).ID})
	x.refused(t, management.Selection{Prepared: c.ID}, "prepared_changed")
	if got, err := x.ManagementCheck(t.Context(), c.ID); err != nil || got.Changed != "prepared_changed" {
		t.Fatalf("%+v %v", got, err)
	}
	// Without a version there is nothing to use again.
	other, err := x.Create(site.Spec{Domain: "other.test", Type: "php", Health: "/", Port: 8080})
	must(t, err)
	if _, err = x.ManagementCheckBegin(t.Context(), other.ID, management.CheckInput{Source: "online"}, true); planCode(err) != string(site.FilesMissing) {
		t.Fatal(err)
	}
}

// Files that somebody changed on the server are no version for another image.
func TestDamagedFilesForAnotherImage(t *testing.T) {
	x := newDeployLab(t)
	app, err := tree.Dir(x.host.treeRoot(), x.first.Active.Tree.Files)
	must(t, err)
	must(t, os.Chmod(app+"/public/index.php", 0644))
	must(t, os.WriteFile(app+"/public/index.php", []byte("evil"), 0644))
	c := x.checked(t, x.now().ID, management.CheckInput{Source: "online", PHP: "8.4"})
	if c.State == "ready" || c.Refusal == nil || c.Refusal.Code != string(site.FilesMissing) {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
}

// After an update of Keelstead there can be a newer image of the same version.
// The older one stays in the list, because versions and backups need it.
func TestNewerPHPImage(t *testing.T) {
	x := newDeployLab(t)
	id := x.now().ID
	page, err := x.ManagementFiles(t.Context(), id)
	if err != nil || page.Newer != nil || !slices.Equal(page.PHP, []string{"8.4", "8.5"}) {
		t.Fatalf("%+v %v", page, err)
	}
	old := labImages()
	old[1].Version = "8.5.9"
	newer := engine.PHPImage{PHP: "8.5", Version: "8.5.10", Image: "ghcr.io/keelstead/php@sha256:" + strings.Repeat("6", 64)}
	x.tools.images = func() []engine.PHPImage { return []engine.PHPImage{old[0], newer, old[1]} }
	page, err = x.ManagementFiles(t.Context(), id)
	if err != nil || page.Newer == nil || *page.Newer != (management.NewerImage{From: "8.5.9", To: "8.5.10"}) || !slices.Equal(page.PHP, []string{"8.4", "8.5"}) || page.Version != "8.5" {
		t.Fatalf("%+v %v", page, err)
	}
	c := x.sameFiles(t, "")
	images := x.tools.images
	x.tools.images = func() []engine.PHPImage { return old } // An older Keelstead came back.
	if got, err := x.ManagementCheck(t.Context(), c.ID); err != nil || got.Changed != "prepared_changed" {
		t.Fatalf("%+v %v", got, err)
	}
	x.refused(t, management.Selection{Prepared: c.ID}, "prepared_changed")
	x.tools.images = images
	next := applyDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: c.ID})
	if next.Active.Image != newer.Image || next.Active.Tree.Choice() != x.first.Active.Tree.Choice() {
		t.Fatalf("%+v", next.Active)
	}
	if page, err = x.ManagementFiles(t.Context(), id); err != nil || page.Newer != nil {
		t.Fatalf("%+v %v", page, err)
	}
	if p, _, err := x.ManagementRollback(t.Context(), id); err != nil || !p.Eligible {
		t.Fatalf("%+v %v", p, err)
	}
}
