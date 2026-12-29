// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/composer"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/tree"
)

// composerLab checks files with everything that runs Composer on a server. Only
// the container, the names and the rules of the network are not real.
func composerLab(t *testing.T) (*sourceLab, *composerTest) {
	t.Helper()
	c := newComposerTest(t)
	x := newSourceLab(t)
	x.tools.packages = c.m.tools.packages
	x.connect = c.m.connect
	c.names["files.example.com"] = "93.184.215.10"
	return x, c
}

// download puts the package into vendor, and says what was kept of the last run.
func (c *composerTest) download(found *string) {
	c.fake.run = func(run engine.PackageRun, app string) engine.PackageResult {
		if cache := folderOf(run, inCache); cache != "" {
			// What the package host would answer.
			if !strings.Contains(string(read(c.T, folderOf(run, inSecrets)+"/auth.json")), `"password":"`+registryToken+`"`) {
				return engine.PackageResult{Code: 1, Raw: "The 'https://files.example.com/x.zip' URL required authentication (HTTP 401).", Output: "HTTP 401"}
			}
			file := filepath.Join(cache, "files/acme/x/da39a3ee5e6b4b0d3255bfef95601890afd80709.zip")
			data, _ := os.ReadFile(file)
			*found = string(data)
			must(c.T, os.MkdirAll(filepath.Dir(file), 0755))
			must(c.T, os.WriteFile(file, []byte("kept"), 0644))
		}
		must(c.T, os.MkdirAll(app+"/vendor/acme/x", 0755))
		must(c.T, os.WriteFile(app+"/vendor/acme/x/a.php", []byte("a"), 0644))
		return engine.PackageResult{}
	}
}

func TestCheckWithComposer(t *testing.T) {
	x, c := composerLab(t)
	var kept string
	c.download(&kept)
	env := x.now().ID
	files := func(page string) management.CheckInput {
		return management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{
			"index.php": page, "composer.json": `{"scripts":{"post-install-cmd":"x"}}`, "composer.lock": lockOf("https://files.example.com/x.zip", "")}))}
	}
	check := func(id string, in management.CheckInput, secrets bool) management.FileCheck {
		t.Helper()
		got, err := x.ManagementCheckBegin(t.Context(), id, in, secrets)
		must(t, err)
		return x.wait(t, got.ID)
	}
	// The package host refuses whoever has no secret.
	in := files("first")
	if got := check(env, in, true); got.Refusal == nil || got.Refusal.Code != composer.PackageAccess || got.Refusal.Output != "HTTP 401" || got.Refusal.Host != "files.example.com" || got.Files != 3 || got.State != "failed" {
		t.Fatalf("%+v %+v", got, got.Refusal)
	}
	x.change(t, "access-add", composerSecret("files.example.com", "ada", registryToken))
	if got := check(env, in, false); got.Refusal == nil || got.Refusal.Code != "two_factor_required" {
		t.Fatalf("%+v", got.Refusal)
	}
	if left := x.trees(t); len(left) != 0 {
		t.Fatal(left)
	}
	sites := func() (names []string) {
		folders, err := filepath.Glob(x.host.sites + "/*/*")
		must(t, err)
		for _, f := range folders {
			if strings.HasSuffix(f, keptDownloads) || uuid.Validate(filepath.Base(f)) == nil {
				names = append(names, f)
			}
		}
		return
	}
	count := 0
	ready := func(id string, in management.CheckInput) {
		t.Helper()
		got := check(id, in, true)
		if got.State != "ready" || *got.Packages != (management.Packages{State: "installed", Count: 1}) || states(got) != "get:done unpack:done packages:done" || !slices.Equal(noticeOf(got, "plugins_skipped"), []string{"post-install-cmd"}) {
			t.Fatalf("%+v %+v", got, got.Refusal)
		}
		if !slices.ContainsFunc(got.Notices, func(n management.CheckNotice) bool { return n.Code == composer.MalwareUnchecked }) {
			t.Fatal("nobody says that the list was not read", got.Notices)
		}
		noToken(t, labRoot(x.SiteManager), got)
		count++
		names := x.trees(t)
		if len(names) != count {
			t.Fatal(names)
		}
		for _, name := range names {
			if l, err := tree.Read(x.host.treeRoot(), name); err != nil || !l.HasFolder("vendor/acme/x") || l.HasFolder("vendor/"+vendorKeeper) {
				t.Fatal(l.Entries, err)
			}
		}
	}
	ready(env, in)
	if kept != "" {
		t.Fatal("kept from nowhere:", kept)
	}
	ready(env, files("second"))
	if kept != "kept" {
		t.Fatal("the site does not use its downloads again")
	}
	// A new site has no place for them, and gets none from another one.
	before := sites()
	for _, page := range []string{"third", "fourth"} {
		ready("", files(page))
		if kept != "" {
			t.Fatal("a new site uses the downloads of another one:", kept)
		}
	}
	if after := sites(); len(before) == 0 || !slices.Equal(after, before) {
		t.Fatal("folders of nobody:", after)
	}
	if _, err := os.Lstat(filepath.Join(x.host.sites, keptDownloads)); err == nil {
		t.Fatal("downloads that belong to no site")
	}
}

func TestCheckOfAHarmfulPackage(t *testing.T) {
	x, c := composerLab(t)
	c.names[composer.ListHost] = "93.184.215.17"
	c.fake.list = func(engine.PackageRun, string) engine.PackageResult {
		return engine.PackageResult{Code: 1, Answer: []byte(`{"filter":{"acme/x":[{"listName":"malware","reason":"it steals"}]}}`)}
	}
	x.change(t, "access-add", composerSecret("files.example.com", "", ""))
	project := zipFiles(t, map[string]string{"index.php": "x", "composer.json": `{}`, "composer.lock": `{"packages":[{"name":"acme/x","version":"1.0.0","dist":{"type":"zip","url":"https://files.example.com/x.zip"},"notification-url":"https://packagist.org/downloads/"}]}`})
	for _, id := range []string{x.now().ID, ""} {
		got := x.checked(t, id, management.CheckInput{Source: "files", Upload: x.upload(t, project)})
		r := got.Refusal
		if got.State != "failed" || r == nil || r.Code != composer.PackageHarmful || r.Package != "acme/x" || r.Version != "1.0.0" || r.Reason != "it steals" {
			t.Fatalf("%+v %+v", got, r)
		}
		if len(c.fake.runs) != 2 || len(x.trees(t)) != 0 || len(x.prepared(t)) != 0 {
			t.Fatal("it was downloaded, or files stay")
		}
		c.fake.runs = nil
	}
}

// Everything that Composer measures or names has its place in the refusal.
func TestPackagesRefusal(t *testing.T) {
	got := packagesRefusal(&composer.Refusal{Code: composer.TooLarge, What: "bytes", Limit: 5, Measured: 6, Reason: "x"})
	if got.Reason != "unpacked" || got.Limit != 5 || got.Found != 6 {
		t.Errorf("%+v", got)
	}
	got = packagesRefusal(&composer.Refusal{Code: composer.NetworkPolicy, Command: "do it", Output: strings.Repeat("ä", shownOutput)})
	if got.Command != "do it" || !got.OutputCut || len(got.Output) > shownOutput || strings.Trim(got.Output, "ä") != "" {
		t.Error(got.Command, got.OutputCut, len(got.Output))
	}
	got = packagesRefusal(&composer.Refusal{Code: composer.PHPUnsupported, Package: "a/b", Needs: ">=8.6", PHP: "8.5", Available: []string{"8.4"}, Extension: "gd"})
	if got.Package != "a/b" || got.Needs != ">=8.6" || got.PHP != "8.5" || !slices.Equal(got.Available, []string{"8.4"}) || got.Extension != "gd" || strings.Contains(got.Text, got.Code) {
		t.Errorf("%+v", got)
	}
}

// The review shows what Composer did, and exactly that goes online. Another PHP
// version installs again. The kept downloads go when nothing needs them.
func TestDeployWithComposer(t *testing.T) {
	c := newComposerTest(t) // First, as in composerLab: it says who owns the folders of a site.
	x := newDeployLab(t)
	x.tools.packages = c.m.tools.packages
	c.names["files.example.com"] = "93.184.215.10"
	x.change(t, "access-add", composerSecret("files.example.com", "ada", registryToken))
	var kept string
	c.download(&kept)
	docker := x.connect
	installed := func(in management.CheckInput) management.FileCheck {
		t.Helper()
		x.connect = c.m.connect
		defer func() { x.connect = docker }()
		got := x.checked(t, x.now().ID, in)
		if got.State != "ready" || got.Packages.State != "installed" {
			t.Fatalf("%+v %+v", got, got.Refusal)
		}
		return got
	}
	files := page("packages", map[string]string{"composer.json": `{"scripts":{"post-install-cmd":"x"}}`, "composer.lock": lockOf("https://files.example.com/x.zip", "1e61fe1e47593d783345ac78ef213cc0446fd78c")})
	check := installed(management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, files))})
	p := x.review(t, management.Selection{Prepared: check.ID})
	if *p.Project.Packages != (management.Packages{State: "installed", Count: 1}) || !slices.Equal(noticeOf(*p.Project, "plugins_skipped"), []string{"post-install-cmd"}) ||
		!slices.ContainsFunc(p.Project.Notices, func(n management.CheckNotice) bool { return n.Code == composer.MalwareUnchecked }) {
		t.Fatalf("%+v", p.Project)
	}
	one := applyDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: check.ID})
	if list, err := tree.Read(x.host.treeRoot(), one.Active.Tree.Files); err != nil || !list.Installed || !list.HasFolder("vendor/acme/x") {
		t.Fatal(list.Entries, err)
	}
	runs := len(c.fake.runs)
	check = installed(management.CheckInput{Source: "online", PHP: "8.4"})
	if kept != "kept" || len(c.fake.runs) == runs {
		t.Fatal("did not install again with the kept downloads", kept)
	}
	two := applyDeployment(t, x.SiteManager, one, "update", management.Selection{Prepared: check.ID})
	if two.Active.Tree.Name != one.Active.Tree.Name || two.Active.Image == one.Active.Image {
		t.Fatalf("%+v", two.Active)
	}
	if list, err := tree.Read(x.host.treeRoot(), two.Active.Tree.Files); err != nil || !list.Installed {
		t.Fatal("forgot who made vendor", err)
	}
	// Staging and a promotion have the same files, and make none of their own.
	x.staged(t)
	if stage := x.stageOnline(t, management.Selection{Digest: releaseDigest(two.Active)}); stage.Active.Tree.Files != two.Active.Tree.Files {
		t.Fatalf("%+v", stage.Active)
	}

	downloads := func() bool { return len(x.store(t, two, keptDownloads)) > 0 }
	clean := func() { t.Helper(); must(t, x.cleanVersions(t.Context())) }
	x.forget(t)
	x.next(t, "three")
	if clean(); !downloads() {
		t.Fatal("a rollback can still need them")
	}
	x.next(t, "four")
	busy, err := lockFile(t.Context(), x.host.packageLock(), true)
	must(t, err)
	if clean(); !downloads() {
		t.Fatal("took them from a run of Composer")
	}
	busy.Close()
	aside := func() bool {
		return slices.ContainsFunc(x.store(t, two, madeFolders), func(name string) bool { return strings.HasPrefix(name, away) })
	}
	// Under the locks they only get another name.
	must(t, x.inventoryContext(t.Context(), true, func(db *inventory.Store, _ inventory.Server) error {
		_, err := x.takeAway(t.Context(), db)
		if downloads() || !aside() {
			t.Fatal("nothing needs them", x.store(t, two, madeFolders))
		}
		return err
	}))
	if clean(); aside() {
		t.Fatal(x.store(t, two, madeFolders))
	}
	installed(management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, files))})
	if clean(); !downloads() {
		t.Fatal("a checked version still needs them")
	}
}
