// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/github"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
	"github.com/keelstead/keelstead/internal/tree"
)

func zipFiles(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, text := range files {
		f, err := w.Create(name)
		must(t, err)
		_, err = io.WriteString(f, text)
		must(t, err)
	}
	must(t, w.Close())
	return b.Bytes()
}

func (x *sourceLab) sql(t *testing.T, query string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", x.host.database())
	must(t, err)
	defer db.Close()
	_, err = db.Exec(query, args...)
	must(t, err)
}

// age makes a waiting folder older than a day.
func (x *sourceLab) age(t *testing.T, name string) {
	t.Helper()
	file := filepath.Join(x.host.incoming(), name, recordFile)
	past := time.Now().Add(-waitingTime - time.Minute).UTC()
	data := read(t, file)
	for _, field := range []string{"Begun", "startedAt"} {
		var all map[string]any
		must(t, json.Unmarshal(data, &all))
		if view, ok := all["View"].(map[string]any); ok {
			all = view
		}
		if old, ok := all[field].(string); ok {
			data = bytes.Replace(data, []byte(old), []byte(past.Format(time.RFC3339Nano)), 1)
		}
	}
	must(t, os.WriteFile(file, data, 0600))
}

func (x *sourceLab) upload(t *testing.T, data []byte) string {
	t.Helper()
	u := begin(t, x.SiteManager, data)
	send(t, x.SiteManager, u, data)
	finish(t, x.SiteManager, u.ID, data)
	return u.ID
}

// checked starts a check and waits for it as the page does.
func (x *sourceLab) checked(t *testing.T, id string, in management.CheckInput) management.FileCheck {
	t.Helper()
	c, err := x.ManagementCheckBegin(t.Context(), id, in, true)
	must(t, err)
	return x.wait(t, c.ID)
}

func (x *sourceLab) wait(t *testing.T, id string) management.FileCheck {
	t.Helper()
	x.work().pending.Wait()
	c, err := x.ManagementCheck(t.Context(), id)
	must(t, err)
	return c
}

func (x *sourceLab) trees(t *testing.T) []string {
	t.Helper()
	trees, drafts, err := tree.Trees(x.host.treeRoot())
	if err != nil || len(drafts) != 0 {
		t.Fatal(drafts, err)
	}
	return trees
}

func (x *sourceLab) prepared(t *testing.T) (list []inventory.Prepared) {
	t.Helper()
	list, _, err := x.preparedRows(t.Context())
	must(t, err)
	return list
}

func noticeOf(c management.FileCheck, code string) []string {
	for _, n := range c.Notices {
		if n.Code == code {
			return n.Items
		}
	}
	return nil
}

func states(c management.FileCheck) (out string) {
	for _, s := range c.Steps {
		out += s.ID + ":" + s.State + " "
	}
	return strings.TrimSpace(out)
}

var project = map[string]string{
	"public/index.php": "<?php", "composer.json": `{"require":{"laravel/framework":"^12"}}`, "artisan": "<?php", "vendor/acme/tool/a.php": "x", "vendor/acme/other/b.php": "x", "vendor/autoload.php": "x",
	"database/migrations/2026_create.php": "x", "vendor/acme/tool/migrations/1.php": "x", ".env": "SECRET=1", ".env.example": "APP_NAME=x\n#OFF=1\nexport MAIL_HOST=\n",
	"package.json": `{"scripts":{"build":"vite build"}}`, ".gitmodules": "x", "big.bin": "version https://git-lfs.github.com/spec/v1\n",
}

// The form can still name every folder after the check, so the answer has all
// that the image could start from.
func TestCheckNamesStartFolders(t *testing.T) {
	x := newSourceLab(t)
	starts := func(c management.FileCheck) string {
		t.Helper()
		if c.State != "ready" || c.Start == nil {
			t.Fatalf("%+v %+v", c, c.Refusal)
		}
		return strings.Join(c.Start.Folders, " ") + fmt.Sprint(" to ", c.Start.Levels)
	}
	zipped := func(files map[string]string) string {
		t.Helper()
		return starts(x.checked(t, "", management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, files))}))
	}
	many := map[string]string{"index.php": "x", "web/index.php": "x"}
	for i := range maxStarts {
		many[fmt.Sprintf("plugins/p%d/index.php", i)] = "x"
	}
	for _, c := range []struct {
		name, want string
		files      map[string]string
	}{
		{"there", "public to 8", map[string]string{"public/index.php": "x", "readme.md": "x"}},
		{"nowhere", " to 8", map[string]string{"public/start.php": "x", "readme.md": "x"}},
		{"another spelling", " to 8", map[string]string{"public/Index.php": "x", "readme.md": "x"}},
		{"one folder around the project", ". public to 8", map[string]string{"shop/index.php": "x", "shop/public/index.php": "x"}},
		{"two folders", "shop/public to 8", map[string]string{"shop/public/index.php": "x", "notes/readme.md": "x"}},
		// Nobody can enter these.
		{"names that a site cannot serve", " to 8", map[string]string{"my shop/index.php": "x", ".hidden/index.php": "x", "a/b/c/d/e/f/g/h/i/index.php": "x"}},
		{"too many", ". web to 1", many},
	} {
		if got := zipped(c.files); got != c.want {
			t.Error(c.name, got)
		}
	}

	x.hub.Repo("acme/shop", false)
	x.hub.Push("acme/shop", "one", map[string]string{"api/public/index.php": "x", "readme.md": "x"})
	for folder, want := range map[string]string{"": "api/public to 8", "api": "public to 8"} {
		if got := starts(x.checked(t, "", management.CheckInput{Source: "git", Repository: "acme/shop", Folder: folder})); got != want {
			t.Error(folder, got)
		}
	}
	// Composer is done by then. Nothing else adds a program before the start.
	x.tools.packages.install = func(_ context.Context, d *tree.Draft, _ packageRequest, _ func(string)) (packageReport, error) {
		return packageReport{Count: 1}, d.File("vendor/acme/app/web/index.php", false, 1, strings.NewReader("x"))
	}
	if got := zipped(map[string]string{"composer.json": "{}", "composer.lock": "{}"}); got != "vendor/acme/app/web to 8" {
		t.Error("with packages", got)
	}
	// The page of a site that exists has no field for its folders.
	if c := x.checked(t, x.now().ID, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, project))}); c.State != "ready" || c.Start != nil {
		t.Fatalf("%+v", c)
	}
	raw, err := json.Marshal(management.FileCheck{Start: &management.StartFolders{Folders: []string{}, Levels: 8}})
	if err != nil || !bytes.Contains(raw, []byte(`"startFolders":{"folders":[],"levels":8}`)) {
		t.Fatal(string(raw), err)
	}
	if raw, _ = json.Marshal(management.FileCheck{}); bytes.Contains(raw, []byte("startFolders")) {
		t.Fatal(string(raw))
	}
}

func TestCheckOfACommit(t *testing.T) {
	x := newSourceLab(t)
	x.hub.Repo("acme/shop", true)
	id := x.hub.Push("acme/shop", "First\n\nLonger text", project)
	x.change(t, "access-add", gitHubSecret("acme", registryToken))
	x.source(t, site.Source{Repository: "acme/shop", Branch: "main"})
	env := x.now().ID
	c := x.checked(t, env, management.CheckInput{Source: "git"})
	if c.State != "ready" || c.Refusal != nil || states(c) != "get:done unpack:done packages:skipped" || c.PHP != "8.5" || c.Changed != "" || c.Site != env {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	if k := c.Commit; k == nil || k.ID != id || k.ShortID != id[:7] || k.Message != "First" || k.Author != "Ada Example" || k.URL != "https://github.com/acme/shop/commit/"+id || k.Online {
		t.Fatalf("%+v", k)
	}
	if c.Files != len(project)-1 || *c.Packages != (management.Packages{State: "sent", Count: 2}) || !slices.Equal(c.Migrations, []string{"database/migrations/2026_create.php"}) {
		t.Fatalf("%+v %+v", c, c.Packages)
	}
	for code, want := range map[string][]string{"left_out": {".env"}, "assets_missing": {"package.json"}, "submodules": {".gitmodules"}, "lfs": {".gitattributes"}, "variables_missing": {"APP_NAME", "MAIL_HOST"}} {
		if got := noticeOf(c, code); !slices.Equal(got, want) {
			t.Error(code, got)
		}
	}
	if d := c.Detected; d == nil || d.Preset != "laravel" || d.Root != "public" || d.Health != "/up" || len(d.Writable) != 2 ||
		!reflect.DeepEqual(d.Writable[0], management.WritableFolder{Path: "storage", Kind: "kept", LeaveOut: site.LaravelPreset().Folders[0].LeaveOut}) ||
		len(d.Commands) != 1 || d.Commands[0].Text != "php artisan package:discover" || d.Commands[0].Limit != 5 || len(d.Commands[0].Words) != 3 || d.Migration == nil || d.Migration.Text != "php artisan migrate --force" {
		t.Fatalf("%+v", d)
	}
	rows := x.prepared(t)
	if len(rows) != 1 || rows[0].ID != c.ID || rows[0].Revision != id || rows[0].Origin != "github" || rows[0].Name != "acme/shop" || rows[0].SHA256 == "" || rows[0].Size == 0 {
		t.Fatalf("%+v", rows)
	}
	list, err := tree.Verify(t.Context(), x.host.treeRoot(), rows[0].Files)
	must(t, err)
	if !list.HasFolder("storage") || !list.HasFolder("bootstrap/cache") {
		t.Fatal("the folders of the preset are missing")
	}
	// Nothing else stays, and nothing that is online changed.
	left, err := os.ReadDir(filepath.Join(x.host.incoming(), checkPrefix+c.ID))
	if err != nil || len(left) != 1 || left[0].Name() != recordFile || x.now().Active.ID != "" {
		t.Fatal(left, err)
	}
	page, err := x.ManagementFiles(t.Context(), env)
	if err != nil || page.Reason != "" || page.Source != (site.Source{Repository: "acme/shop", Branch: "main"}) || page.Version != "8.5" || !slices.Equal(page.PHP, []string{"8.4", "8.5"}) || len(page.Checks) != 1 {
		t.Fatalf("%+v %v", page, err)
	}

	// The same commit again needs no download.
	asked := len(x.hub.Asked())
	again := x.checked(t, env, management.CheckInput{Source: "git", Commit: id})
	if again.State != "ready" || again.ID == c.ID || again.Files != c.Files || states(again) != states(c) || len(again.Notices) != len(c.Notices) || !slices.Equal(again.Migrations, c.Migrations) {
		t.Fatalf("%+v", again)
	}
	for _, line := range x.hub.Asked()[asked:] {
		if strings.Contains(line, "tarball") || strings.Contains(line, "codeload") {
			t.Fatal("downloaded again")
		}
	}
	// Another PHP image is another preparation of the same tree.
	other := x.checked(t, env, management.CheckInput{Source: "git", Commit: id, PHP: "8.4"})
	if last := x.hub.Asked(); other.State != "ready" || !strings.Contains(last[len(last)-1], "codeload") {
		t.Fatal(other.State, last)
	}
	if rows = x.prepared(t); len(rows) != 2 || len(x.trees(t)) != 1 {
		t.Fatal("more than two finished checks", rows)
	}
	if _, err = x.ManagementCheck(t.Context(), c.ID); err == nil {
		must(t, x.cleanFiles(t.Context()))
		if _, err = x.ManagementCheck(t.Context(), c.ID); !errors.Is(err, site.ErrMissing) {
			t.Fatal("the oldest check stays", err)
		}
	}
	noToken(t, labRoot(x.SiteManager), c, again, page)
	if leaks := x.hub.Leaks(); len(leaks) != 0 {
		t.Fatal(leaks)
	}
}

// GitHub serves the commits of every fork through the repository. Whoever is
// signed in can check files without the password, so nothing of a fork may come
// in that way.
func TestCommitOfAFork(t *testing.T) {
	x := newSourceLab(t)
	r := x.hub.Repo("acme/shop", true)
	first := x.hub.Push("acme/shop", "one", map[string]string{"index.php": "one"})
	second := x.hub.Push("acme/shop", "two", map[string]string{"index.php": "two"})
	fork := testutil.RepoCommit{ID: strings.Repeat("f", 40), Message: "from a fork", Files: map[string]string{"index.php": "fork"}}
	r.Forks = []testutil.RepoCommit{fork}
	x.change(t, "access-add", gitHubSecret("acme", registryToken))
	source := site.Source{Repository: "acme/shop", Branch: "main"}
	x.source(t, source)
	env := x.now().ID
	asked := func(what string) (n int) {
		for _, line := range x.hub.Asked() {
			if strings.Contains(line, what) {
				n++
			}
		}
		return n
	}
	check := func(site, id string, compares int, refusal string) {
		t.Helper()
		compared, loaded := asked("/compare/"), asked("tarball")
		in := management.CheckInput{Source: "git", Commit: id}
		if site == "" {
			in.Repository, in.Branch = "acme/shop", "main"
		}
		c := x.checked(t, site, in)
		if n := asked("/compare/") - compared; n != compares {
			t.Fatalf("compared %d times", n)
		}
		if refusal == "" && c.State != "ready" || refusal != "" && (c.State != "failed" || c.Refusal.Code != refusal || c.Commit != nil || asked("tarball") != loaded) {
			t.Fatalf("%+v %+v", c, c.Refusal)
		}
	}
	for _, where := range []string{env, ""} {
		check(where, first, 1, "")
		check(where, second, 0, "") // The newest of the branch.
		check(where, "", 0, "")
		check(where, fork.ID, 1, "commit_not_on_branch")
	}
	// In the terminal the same rule holds.
	_, err := x.CheckFiles(t.Context(), x.domain, management.CheckInput{Source: "git", Commit: fork.ID}, nil)
	if planCode(err) != "commit_not_on_branch" {
		t.Fatal(err)
	}
	// If GitHub cannot say, its reason is the answer.
	x.hub.Answer = func(q *http.Request) *http.Response {
		if strings.Contains(q.URL.Path, "/compare/") {
			return testutil.Reply(q, 502, nil)
		}
		return nil
	}
	check(env, first, 1, "github_unreachable")
	check(env, fork.ID, 1, "github_unreachable")
	x.hub.Answer = nil
	// The page has just listed these commits.
	if _, err := x.ManagementCommits(t.Context(), env, true, true); err != nil {
		t.Fatal(err)
	}
	check(env, first, 0, "")
	check("", first, 1, "")
	check(env, fork.ID, 1, "commit_not_on_branch")
	// A list is good for a few minutes and for its own source.
	cache := &x.work().commits
	later := func(change func(*commitAnswer)) {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		old := cache.lists[env]
		change(&old)
		cache.lists[env] = old
	}
	later(func(a *commitAnswer) { a.source.Branch = "other" })
	check(env, first, 1, "")
	later(func(a *commitAnswer) { a.source.Branch, a.at = "main", a.at.Add(-commitsAge) })
	check(env, first, 1, "")

	// After a rewritten branch only what was online here is still good.
	r.Forks, r.Commits = append(r.Forks, r.Commits[1]), r.Commits[:1]
	check(env, first, 1, "commit_not_on_branch")
	version := func(origin, name, commit string) site.Release {
		t.Helper()
		release := commitOf(t, x.SiteManager, origin+name+commit)
		release.Tree.Origin, release.Tree.Revision, release.Tree.Name = origin, commit, name
		return release
	}
	online := func(name, commit string) { t.Helper(); x.deploy(version("github", name, commit)) }
	online("acme/other", first)
	check(env, first, 1, "commit_not_on_branch")
	x.deploy(version("ci", "acme/shop", first)) // Only what the sender said.
	check(env, first, 1, "commit_not_on_branch")
	// This one was never online.
	c, err := x.launch(version("github", "acme/shop", first))
	must(t, err)
	check(env, first, 1, "commit_not_on_branch")
	must(t, x.Discard(x.domain, c.ID))
	online("Acme/Shop", first)
	check(env, first, 0, "")
	online("acme/shop", second)
	check(env, first, 0, "") // It is an earlier version now.
	check(env, fork.ID, 1, "commit_not_on_branch")
	check("", first, 1, "commit_not_on_branch") // Not of this site.
	if leaks := x.hub.Leaks(); len(leaks) != 0 {
		t.Fatal(leaks)
	}
}

func TestCheckOfAZip(t *testing.T) {
	x := newSourceLab(t)
	env := x.now().ID
	data := zipFiles(t, map[string]string{"shop/index.php": "<?php", "shop/site/app.php": "x", "__MACOSX/._a": "x"})
	upload := x.upload(t, data)
	in := management.CheckInput{Source: "files", Upload: upload, Writable: []management.WritableFolder{{Path: "var/cache", Kind: "version"}}}
	c := x.checked(t, env, in)
	if c.State != "ready" || c.File != "shop.zip" || c.Commit != nil || c.Files != 2 || c.Packages.State != "none" || c.Detected.Preset != "other" || c.Detected.Root != "." || len(c.Writable) != 1 || x.prepared(t)[0].Name != "shop.zip" {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	list, err := tree.Read(x.host.treeRoot(), x.prepared(t)[0].Files)
	if err != nil || !list.HasFolder("var/cache") {
		t.Fatal(err)
	}
	// The form of a new site has no site yet. The ZIP stays there for it.
	upload = x.upload(t, data)
	in.Upload = upload
	c = x.checked(t, "", in)
	if c.State != "ready" || c.Site != "" || len(x.prepared(t)) != 1 || len(x.trees(t)) != 1 {
		t.Fatalf("%+v", c)
	}
	x.clear(t)
	if _, err = x.ManagementCheckBegin(t.Context(), env, in, true); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	// After a day nothing of them is left.
	checks, err := x.host.checks()
	must(t, err)
	for _, c := range checks {
		x.age(t, filepath.Base(c.dir))
	}
	if _, err = x.ManagementCheck(t.Context(), c.ID); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	must(t, x.cleanFiles(t.Context()))
	if entries, _ := os.ReadDir(x.host.incoming()); len(entries) != 0 || len(x.trees(t)) != 0 || len(x.prepared(t)) != 0 {
		t.Fatal("something stays", entries)
	}
}

// What a version needs stays, even if the check that made it goes.
func TestCleanKeepsFilesOfVersions(t *testing.T) {
	x := newSourceLab(t)
	x.checked(t, x.now().ID, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"index.php": "one"}))})
	files := x.prepared(t)[0].Files
	x.deploy(site.Release{Image: sourceImage, Folder: ".", Names: true, Tree: site.Tree{Files: files, Folders: "[]", Origin: "zip"}})
	checks, err := x.host.checks()
	must(t, err)
	x.age(t, filepath.Base(checks[0].dir))
	past := time.Now().Add(-2 * waitingTime)
	must(t, os.Chtimes(filepath.Join(x.host.treeRoot(), files), past, past))
	must(t, x.cleanFiles(t.Context()))
	if len(x.prepared(t)) != 0 || !slices.Equal(x.trees(t), []string{files}) {
		t.Fatal("the files of the version are gone")
	}
}

// The form of a new site has no row in the inventory. Its record names the files.
func TestCleanKeepsFilesOfNewSites(t *testing.T) {
	x := newSourceLab(t)
	in := management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"index.php": "one"}))}
	old := x.checked(t, x.now().ID, in)
	in.Upload = x.upload(t, zipFiles(t, map[string]string{"index.php": "one"}))
	form := x.checked(t, "", in)
	x.age(t, checkPrefix+old.ID)
	must(t, x.cleanFiles(t.Context()))
	if len(x.prepared(t)) != 0 || len(x.trees(t)) != 1 {
		t.Fatal("the files of the form are gone")
	}
	if form = x.wait(t, form.ID); form.State != "ready" {
		t.Fatalf("%+v", form)
	}
}

func TestCleanKeepsTwoFailedChecks(t *testing.T) {
	x := newSourceLab(t)
	in := management.CheckInput{Source: "files", Upload: x.upload(t, []byte("no archive"))}
	var last management.FileCheck
	for range 3 {
		if last = x.checked(t, x.now().ID, in); last.State != "failed" {
			t.Fatalf("%+v", last)
		}
	}
	must(t, x.cleanFiles(t.Context()))
	checks, err := x.host.checks()
	if err != nil || len(checks) != 2 || checks[0].rec.View.ID != last.ID {
		t.Fatal(checks, err)
	}
}

// Files that somebody changed on the server are not used again. The same commit
// is downloaded once more and replaces them.
func TestDamagedFilesAreMadeAgain(t *testing.T) {
	x := newSourceLab(t)
	x.hub.Repo("acme/shop", false)
	x.hub.Push("acme/shop", "one", map[string]string{"index.php": "one"})
	x.source(t, site.Source{Repository: "acme/shop", Branch: "main"})
	for _, source := range []string{"git", "files"} {
		input := func() management.CheckInput {
			if source == "git" {
				return management.CheckInput{Source: source}
			}
			return management.CheckInput{Source: source, Upload: x.upload(t, zipFiles(t, map[string]string{"index.php": "one"}))}
		}
		x.checked(t, x.now().ID, input())
		name := x.oneTree(t)
		file := filepath.Join(x.host.treeRoot(), name, "app", "index.php")
		must(t, os.Chmod(file, 0644))
		must(t, os.WriteFile(file, []byte("two"), 0644))
		if c := x.checked(t, x.now().ID, input()); c.State != "ready" || string(read(t, file)) != "one" || x.oneTree(t) != name {
			t.Fatalf("%+v %+v", c, c.Refusal)
		}
	}
}

// Another check can take over the files of an old one while a clean-up runs.
func TestCleanWhileFilesAreUsedAgain(t *testing.T) {
	x := newSourceLab(t)
	env := x.now().ID
	c := x.checked(t, env, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"index.php": "one"}))})
	row := x.prepared(t)[0]
	x.age(t, checkPrefix+c.ID)
	done, err := x.host.lockTrees(t.Context())
	must(t, err)
	cleaned := make(chan error, 1)
	go func() { cleaned <- x.cleanFiles(t.Context()) }()
	// The clean-up removes the old row first and then waits for the files.
	for deadline := time.Now().Add(5 * time.Second); len(x.prepared(t)) != 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the old row stays")
		}
	}
	time.Sleep(200 * time.Millisecond)
	row.ID = uuid.NewString()
	must(t, x.inventoryContext(t.Context(), true, func(db *inventory.Store, _ inventory.Server) error { return db.SavePrepared(x.now(), row) }))
	done()
	must(t, <-cleaned)
	if !slices.Equal(x.trees(t), []string{row.Files}) {
		t.Fatal("files that are used again are gone")
	}
}

func TestCheckRefusals(t *testing.T) {
	x := newSourceLab(t)
	x.hub.Repo("acme/shop", true)
	x.hub.Push("acme/shop", "one", map[string]string{"index.php": "x"})
	env := x.now().ID
	if _, err := x.ManagementCheckBegin(t.Context(), env, management.CheckInput{Source: "git"}, true); err != agent.Refusal("no_repository") {
		t.Fatal(err)
	}
	x.source(t, site.Source{Repository: "acme/shop", Branch: "main"})
	git := management.CheckInput{Source: "git"}
	refused := func(name, want string, in management.CheckInput) *management.CheckRefusal {
		t.Helper()
		c := x.checked(t, env, in)
		if c.State != "failed" || c.Refusal == nil || c.Refusal.Code != want || c.FinishedAt == "" || !strings.Contains(states(c), ":failed") {
			t.Fatalf("%s: %+v %+v", name, c, c.Refusal)
		}
		if len(x.trees(t)) != 0 || len(x.prepared(t)) != 0 {
			t.Fatal(name, "something stays")
		}
		return c.Refusal
	}
	refused("no token", "not_found", git)
	x.change(t, "access-add", gitHubSecret("acme", registryToken))
	c, err := x.ManagementCheckBegin(t.Context(), env, git, false)
	must(t, err)
	if c = x.wait(t, c.ID); c.Refusal == nil || c.Refusal.Code != "two_factor_required" {
		t.Fatalf("%+v", c)
	}
	refused("no such commit", "not_found", management.CheckInput{Source: "git", Commit: strings.Repeat("a", 40)})
	x.hub.Revoke(registryToken)
	refused("revoked token", "token_refused", git)
	if list := x.saved(t); list[0].LastCheck != "token_refused" {
		t.Fatalf("%+v", list)
	}
	until := time.Now().Add(30 * time.Minute).Truncate(time.Second)
	x.hub.Answer = func(q *http.Request) *http.Response {
		return testutil.Reply(q, 403, []byte(`{"message":"API rate limit exceeded"}`), "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", strconv.FormatInt(until.Unix(), 10))
	}
	if r := refused("limit", "rate_limited", git); r.Until != until.UTC().Format(time.RFC3339) {
		t.Fatal(r)
	}
	asked := len(x.hub.Asked())
	refused("limit again", "rate_limited", git)
	if len(x.hub.Asked()) != asked {
		t.Fatal("asked GitHub although it refuses")
	}
	x.hub.Answer = nil

	zipped := func(files map[string]string) management.CheckInput {
		return management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, files))}
	}
	if r := refused("bad name", "archive_refused", zipped(map[string]string{"../a.php": "x"})); r.Reason != "unsafe_name" || r.Entry != "../a.php" {
		t.Fatal(r)
	}
	x.clear(t)
	refused("lock", "lock_missing", zipped(map[string]string{"composer.json": "{}"}))
	x.clear(t)
	refused("no archive", "archive_refused", management.CheckInput{Source: "files", Upload: x.upload(t, []byte("no archive"))})
	x.clear(t)
	in := zipped(map[string]string{"storage": "x"})
	in.Writable = []management.WritableFolder{{Path: "storage", Kind: "kept"}}
	if r := refused("a file in the way", "writable_file", in); r.Reason != "" || r.Entry != "storage" {
		t.Fatal(r)
	}
	in.Upload, in.PHP = x.upload(t, zipFiles(t, map[string]string{"a.php": "x"})), "8.6"
	if _, err = x.ManagementCheckBegin(t.Context(), env, in, true); planCode(err) != "no_php_image" {
		t.Fatal(err)
	}
	// The helper is not there.
	in.PHP, x.tools.archives = "", func(context.Context) (io.ReadWriteCloser, error) { return nil, archive.ErrHelper }
	in.Writable = nil
	if r := refused("helper", "helper_missing", in); r.Command != "systemctl enable --now keelstead-archive.socket" {
		t.Fatalf("%+v", r)
	}
	x.tools.archives = func(context.Context) (io.ReadWriteCloser, error) { return nil, errors.New("something else") }
	refused("another error", "unavailable", in)
	noToken(t, labRoot(x.SiteManager))
}

// clear cancels all uploads.
func (x *sourceLab) clear(t *testing.T) {
	t.Helper()
	list, err := x.host.uploads()
	must(t, err)
	for _, u := range list {
		must(t, x.UploadCancel(t.Context(), u.ID))
	}
}

func TestCheckNeedsRoom(t *testing.T) {
	x := newSourceLab(t)
	free := uint64(300 << 20)
	ctx := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
		return backup.Capacity{Available: free}, nil
	})
	reserve := (backup.Capacity{Available: free}).Reserve()
	data := zipFiles(t, map[string]string{"a.php": strings.Repeat("x", 100000)})
	source := FileSource{Origin: "zip", Size: int64(len(data)), SHA256: sumOf(data)}
	free = reserve + 50000 // Enough for the ZIP, not for what is in it.
	_, err := x.PrepareFiles(ctx, x.domain, source, bytes.NewReader(data))
	if r := resultOf(err); r.Code != "disk_full" || r.Found < 100000 || r.Limit != 50000 {
		t.Fatal(err)
	}
	free = reserve + 10
	body := bytes.NewReader(data)
	if _, err = x.PrepareFiles(ctx, x.domain, source, body); planCode(err) != "disk_full" || body.Len() != len(data) {
		t.Fatal(err)
	}
	if len(x.trees(t)) != 0 {
		t.Fatal("files stay")
	}
	// GitHub does not say the size before, so every allowed archive has to fit.
	x.source(t, site.Source{Repository: "acme/shop", Branch: "main"})
	free = reserve + maxArchive - 1
	x.hub.Answer = func(q *http.Request) *http.Response {
		t.Error("asked GitHub before the disk")
		return testutil.Reply(q, 503, nil)
	}
	if _, err = x.CheckFiles(ctx, x.domain, management.CheckInput{Source: "git"}, nil); resultOf(err).Code != "disk_full" {
		t.Fatal(err)
	}
}

// slowArchives holds a check while it unpacks.
func (x *sourceLab) slowArchives() (entered chan struct{}, release func()) {
	entered, held := make(chan struct{}, 8), make(chan struct{})
	open := x.tools.archives
	x.tools.archives = func(ctx context.Context) (io.ReadWriteCloser, error) {
		entered <- struct{}{}
		select {
		case <-held:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return open(ctx)
	}
	return entered, func() { close(held) }
}

// Another terminal can turn the site into one that runs an image meanwhile.
func TestCheckOfAChangedSite(t *testing.T) {
	x := newSourceLab(t)
	in := management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"a.php": "x"}))}
	entered, release := x.slowArchives()
	c, err := x.ManagementCheckBegin(t.Context(), x.now().ID, in, true)
	must(t, err)
	<-entered
	x.deploy(site.Release{Image: sourceImage})
	release()
	if c = x.wait(t, c.ID); c.State != "failed" || c.Refusal.Code != string(site.FilesImage) || len(x.prepared(t)) != 0 {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
}

// A check does not hold the lock of the server, and Stop leaves nothing.
func TestCheckStops(t *testing.T) {
	x := newSourceLab(t)
	entered, release := x.slowArchives()
	env := x.now().ID
	in := management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"a.php": "x"}))}
	c, err := x.ManagementCheckBegin(t.Context(), env, in, true)
	must(t, err)
	<-entered
	if now, err := x.ManagementCheck(t.Context(), c.ID); err != nil || now.State != "running" || states(now) != "get:done unpack:running packages:waiting" {
		t.Fatalf("%+v %v", now, err)
	}
	if _, err = x.ManagementCheckBegin(t.Context(), env, in, true); err != agent.Refusal("check_running") {
		t.Fatal(err)
	}
	// Meanwhile the server can be changed.
	_, err = x.Create(site.Spec{Domain: "other.test", Type: "php", Health: "/", Port: 8080})
	must(t, err)
	second, err := x.ManagementCheckBegin(t.Context(), "", in, true)
	must(t, err)
	<-entered
	if _, err = x.ManagementCheckBegin(t.Context(), "", in, true); err != agent.Refusal("check_limit") {
		t.Fatal(err)
	}
	must(t, x.cleanFiles(t.Context())) // It leaves work in progress alone.
	stopped, err := x.ManagementCheckStop(t.Context(), c.ID)
	if err != nil || stopped.State != "stopped" || stopped.Refusal != nil {
		t.Fatalf("%+v %v", stopped, err)
	}
	if again, err := x.ManagementCheckStop(t.Context(), c.ID); err != nil || again.State != "stopped" {
		t.Fatal(again, err)
	}
	release()
	if second = x.wait(t, second.ID); second.State != "ready" || len(x.trees(t)) != 1 || len(x.prepared(t)) != 0 {
		t.Fatalf("%+v", second)
	}
	if left, _ := os.ReadDir(filepath.Join(x.host.incoming(), checkPrefix+c.ID)); len(left) != 1 {
		t.Fatal(left)
	}
}

// The agent ends while a check goes on.
func TestCheckEndsWithTheAgent(t *testing.T) {
	x := newSourceLab(t)
	entered, _ := x.slowArchives()
	ctx, stop := context.WithCancel(t.Context())
	served := make(chan struct{})
	go func() { defer close(served); x.serveFiles(ctx, nil) }()
	for {
		w := x.work()
		w.mu.Lock()
		ready := w.base != nil
		w.mu.Unlock()
		if ready {
			break
		}
		time.Sleep(time.Millisecond)
	}
	c, err := x.ManagementCheckBegin(t.Context(), "", management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"a.php": "x"}))}, true)
	must(t, err)
	<-entered
	stop()
	<-served
	if c, err = x.ManagementCheck(t.Context(), c.ID); err != nil || c.State != "failed" || c.Refusal.Code != "interrupted" {
		t.Fatalf("%+v %v", c, err)
	}
}

// A power cut can come at every moment. The record then still says "running",
// but no process holds it.
func TestCheckAfterAPowerCut(t *testing.T) {
	x := newSourceLab(t)
	env := x.now().ID
	in := management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"a.php": "x"}))}
	c := x.checked(t, env, in)
	dir := filepath.Join(x.host.incoming(), checkPrefix+c.ID)
	back := func() {
		t.Helper()
		f, err := readCheck(dir)
		must(t, err)
		f.rec.View.State, f.rec.View.FinishedAt = "running", ""
		f.rec.Files = ""
		raw, err := json.Marshal(f.rec)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(dir, recordFile), raw, 0600))
		must(t, os.WriteFile(filepath.Join(dir, "archive"), []byte("x"), 0600))
		must(t, os.MkdirAll(filepath.Join(dir, "project", "a"), 0700))
	}
	// After the inventory was written, the check is complete.
	back()
	for range 2 {
		if now, err := x.ManagementCheck(t.Context(), c.ID); err != nil || now.State != "ready" || now.Files != 1 {
			t.Fatalf("%+v %v", now, err)
		}
		must(t, x.cleanFiles(t.Context()))
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 || len(x.trees(t)) != 1 {
		t.Fatal(left)
	}
	// Before that it is not, and its files have no owner.
	must(t, x.inventoryContext(t.Context(), true, func(db *inventory.Store, _ inventory.Server) error { return db.DropPrepared(c.ID) }))
	back()
	if now, err := x.ManagementCheck(t.Context(), c.ID); err != nil || now.State != "failed" || now.Refusal.Code != "interrupted" {
		t.Fatalf("%+v %v", now, err)
	}
	half := filepath.Join(x.host.treeRoot(), ".new-"+uuid.NewString())
	must(t, os.MkdirAll(filepath.Join(half, "app"), 0700))
	d, err := tree.Begin(x.host.treeRoot())
	must(t, err)
	defer d.Discard()
	past := time.Now().Add(-2 * waitingTime)
	must(t, os.Chtimes(filepath.Join(x.host.treeRoot(), x.oneTree(t)), past, past))
	must(t, os.Chtimes(half, past, past))
	must(t, x.cleanFiles(t.Context()))
	trees, drafts, err := tree.Trees(x.host.treeRoot())
	if err != nil || len(trees) != 0 || len(drafts) != 1 || d.Folder("goes-on") != nil {
		t.Fatal("files without an owner stay, or a draft at work is gone", trees, drafts, err)
	}
	must(t, d.Discard())
	in.Upload = x.upload(t, zipFiles(t, map[string]string{"a.php": "x"}))
	if again := x.checked(t, env, in); again.State != "ready" {
		t.Fatalf("%+v", again.Refusal)
	}
	x.clear(t)
	// A folder without a record is one that was just made.
	must(t, os.Mkdir(filepath.Join(x.host.incoming(), checkPrefix+uuid.NewString()), 0700))
	must(t, os.Mkdir(filepath.Join(x.host.incoming(), uploadPrefix+uuid.NewString()), 0700))
	must(t, x.cleanFiles(t.Context()))
	if entries, _ := os.ReadDir(x.host.incoming()); len(entries) != 2 { // The failed check and the ready one, no upload.
		t.Fatal(entries)
	}
}

// A ZIP can be checked again, whatever its check said and for whom.
func TestUploadStaysAfterItsCheck(t *testing.T) {
	x := newSourceLab(t)
	env := x.now().ID
	waits := func(id string) bool { _, err := x.Upload(t.Context(), id); return err == nil }
	in := management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"a.php": "x", "b": "x"}))}
	if c := x.checked(t, "", in); c.State != "ready" || !waits(in.Upload) {
		t.Fatalf("%+v", c)
	}
	in.Writable = []management.WritableFolder{{Path: "b", Kind: "kept"}}
	if c := x.checked(t, env, in); c.State != "failed" || !waits(in.Upload) {
		t.Fatalf("%+v", c)
	}
	in.Writable = nil
	if c := x.checked(t, env, in); c.State != "ready" || !waits(in.Upload) {
		t.Fatalf("%+v", c)
	}
	// Also when the files were there from an earlier check.
	in.Upload = x.upload(t, zipFiles(t, map[string]string{"a.php": "x", "b": "x"}))
	if c := x.checked(t, env, in); c.State != "ready" || !waits(in.Upload) {
		t.Fatalf("%+v", c)
	}
}

// A deployment holds the lock of the server and can take minutes. A check that
// is ready meanwhile waits for it, but keeps nobody from the store of files, and
// does not wait for ever.
func TestCheckWaitsForTheServer(t *testing.T) {
	x := newSourceLab(t)
	env := x.now().ID
	in := management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"a.php": "x"}))}
	waiting := func() management.FileCheck {
		t.Helper()
		c, err := x.ManagementCheckBegin(t.Context(), env, in, true)
		must(t, err)
		for range 500 {
			if f, err := readCheck(filepath.Join(x.host.incoming(), checkPrefix+c.ID)); err == nil && f.rec.Files != "" {
				return c
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("not at the last step")
		return c
	}
	var c management.FileCheck
	must(t, x.inventoryContext(t.Context(), true, func(*inventory.Store, inventory.Server) error {
		c = waiting()
		short, stop := context.WithTimeout(t.Context(), 2*time.Second)
		defer stop()
		done, err := x.host.lockTrees(short)
		if err != nil {
			return errors.Join(errors.New("the check holds the store of files"), err)
		}
		done()
		// Nothing removes files that nobody has recorded yet.
		if err = x.cleanFiles(short); err != nil || len(x.trees(t)) != 1 {
			return errors.Join(errors.New("cleaned too much"), err)
		}
		return nil
	}))
	if c = x.wait(t, c.ID); c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	var err error
	old := recordTime
	recordTime = 200 * time.Millisecond
	defer func() { recordTime = old }()
	in.Upload = x.upload(t, zipFiles(t, map[string]string{"b.php": "x"}))
	must(t, x.inventoryContext(t.Context(), true, func(*inventory.Store, inventory.Server) error {
		// Its last step is too short to look at.
		if c, err = x.ManagementCheckBegin(t.Context(), env, in, true); err != nil {
			return err
		}
		if c = x.wait(t, c.ID); c.State != "failed" || c.Refusal.Code != "time_limit" {
			return fmt.Errorf("%+v", c.Refusal)
		}
		return nil
	}))
	if len(x.prepared(t)) != 1 {
		t.Fatal("recorded too late")
	}
}

// Step E: a deployment takes the lock of the server, asks preparedFor and
// records its version in the same go. Newer checks then cannot take the files
// away before the version names them.
func TestDeploymentKeepsItsFiles(t *testing.T) {
	x := newSourceLab(t)
	env := x.now().ID
	check := func(text string) management.CheckInput {
		return management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"public/index.php": text, "app.php": "x"}))}
	}
	first := x.checked(t, env, check("one"))
	x.checked(t, env, check("two"))
	image, err := x.phpImage("8.5")
	must(t, err)
	var used inventory.Prepared
	var third management.FileCheck
	// The third check has a draft while it runs, so only the files count here.
	there := func() bool {
		_, err := tree.Read(x.host.treeRoot(), used.Files)
		return err == nil
	}
	must(t, x.updateSite(t.Context(), x.domain, false, func(db *inventory.Store, s site.Site) (err error) {
		if used, err = x.preparedFor(t.Context(), db, s, first.ID, image, nil); err != nil {
			return err
		}
		if third, err = x.ManagementCheckBegin(t.Context(), env, check("three"), true); err != nil {
			return err
		}
		made := false // The third check has its files and waits for this lock.
		for range 1000 {
			if err = x.cleanFiles(t.Context()); err != nil || !there() {
				return errors.Join(errors.New("the files are gone"), err)
			}
			if made {
				break
			}
			f, err := readCheck(filepath.Join(x.host.incoming(), checkPrefix+third.ID))
			made = err == nil && f.rec.Files != ""
			time.Sleep(10 * time.Millisecond)
		}
		if !made {
			return errors.New("the third check did not come to its last step")
		}
		release := site.Release{Image: sourceImage, Folder: "public", Names: true, Tree: site.Tree{Files: used.Files, Folders: site.EncodeFolders(nil), Origin: used.Origin, Name: used.Name}}
		_, err = x.launchPrivate(t.Context(), db, s, release, s.Revision, "")
		return err
	}))
	if third = x.wait(t, third.ID); third.State != "ready" {
		t.Fatalf("%+v", third.Refusal)
	}
	x.checked(t, env, check("four"))
	must(t, x.cleanFiles(t.Context()))
	for _, p := range x.prepared(t) {
		if p.ID == first.ID {
			t.Fatal("still prepared")
		}
	}
	if !there() || len(x.trees(t)) != 3 {
		t.Fatal(x.trees(t))
	}
	if _, err = tree.Verify(t.Context(), x.host.treeRoot(), used.Files); err != nil {
		t.Fatal(err)
	}
}

func (x *sourceLab) oneTree(t *testing.T) string {
	t.Helper()
	trees, _, err := tree.Trees(x.host.treeRoot())
	if err != nil || len(trees) != 1 {
		t.Fatal(trees, err)
	}
	return trees[0]
}

// A name is shown without signs that nobody can see.
func TestShownMigration(t *testing.T) {
	x := newSourceLab(t)
	c := x.checked(t, "", management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"artisan": "x", "database/migrations/2026_a\u200db.php": "x"}))})
	if c.State != "ready" || !slices.Equal(c.Migrations, []string{"database/migrations/2026_a?b.php"}) {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
}

func TestPreparedChanged(t *testing.T) {
	x := newSourceLab(t)
	x.hub.Repo("acme/shop", false)
	x.hub.Push("acme/shop", "one", map[string]string{"index.php": "x", "storage/a": "x"})
	first := site.Source{Repository: "acme/shop", Branch: "main"}
	x.source(t, first)
	env := x.now().ID
	c := x.checked(t, env, management.CheckInput{Source: "git"})
	image, err := x.phpImage("8.5")
	must(t, err)
	ask := func(id string, change func(*[]site.Folder)) (p inventory.Prepared, err error) {
		folders, use := []site.Folder{{Path: "storage", Kept: true}}, image
		if change != nil {
			change(&folders)
		}
		must(t, x.deploymentRead(t.Context(), env, func(db *inventory.Store, s site.Site) error {
			p, err = x.preparedFor(t.Context(), db, s, id, use, folders)
			return nil
		}))
		return
	}
	if p, err := ask(c.ID, nil); err != nil || p.ID != c.ID {
		t.Fatal(err)
	}
	stale := agent.Refusal("prepared_changed")
	if _, err = ask(uuid.NewString(), nil); err != stale {
		t.Fatal(err)
	}
	if _, err = ask(c.ID, func(f *[]site.Folder) { *f = append(*f, site.Folder{Path: "cache"}) }); err != stale {
		t.Fatal(err)
	}
	x.source(t, site.Source{Repository: "acme/shop", Branch: "next"})
	if _, err = ask(c.ID, nil); err != stale {
		t.Fatal(err)
	}
	if now := x.wait(t, c.ID); now.State != "ready" || now.Changed != "prepared_changed" {
		t.Fatalf("%+v", now)
	}
	x.source(t, first)
	if _, err = ask(c.ID, nil); err != nil {
		t.Fatal(err)
	}
	// After a day nobody remembers what was reviewed.
	raw, err := sql.Open("sqlite", x.host.database())
	must(t, err)
	defer raw.Close()
	created := func(at string) {
		t.Helper()
		_, err := raw.Exec("UPDATE prepared_files SET created_at=datetime('now',?)", at)
		must(t, err)
	}
	created("-1441 minutes")
	if _, err = ask(c.ID, nil); err != stale {
		t.Fatal(err)
	}
	created("-1430 minutes")
	if _, err = ask(c.ID, nil); err != nil {
		t.Fatal(err)
	}
	// This release has another image for the same PHP version.
	old := image
	image.Image = "ghcr.io/keelstead/php@sha256:" + strings.Repeat("6", 64)
	if _, err = ask(c.ID, nil); err != stale {
		t.Fatal(err)
	}
	image = old
	must(t, os.RemoveAll(filepath.Join(x.host.treeRoot(), x.oneTree(t))))
	if _, err = ask(c.ID, nil); !errors.Is(err, stale) {
		t.Fatal(err)
	}
}

func TestSourceOfASite(t *testing.T) {
	x := newSourceLab(t)
	next := site.Source{Repository: "acme/shop", Branch: "main", Folder: "app"}
	p, j, r := x.sourceJob(t, next)
	if *p.CurrentSource != (site.Source{}) || *p.Source != next {
		t.Fatalf("%+v", p)
	}
	x.source(t, site.Source{Repository: "acme/other", Branch: "main"})
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || out.Info != "stale_plan" {
		t.Fatal(out)
	}
	x.source(t, next)
	before := x.now()
	x.source(t, site.Source{}) // Back to ZIP files.
	if now := x.now(); now.Revision != before.Revision || now.Active != before.Active {
		t.Fatal("something online changed")
	}
	// A site from an image stays one.
	x.deploy(site.Release{Image: sourceImage, Folder: "public", Names: true})
	in := management.Selection{Source: &next}
	if _, _, err := x.ManagementDeployment(t.Context(), before.ID, management.SaveSource, in); planCode(err) != string(site.FilesImage) {
		t.Fatal(err)
	}
	page, err := x.ManagementFiles(t.Context(), before.ID)
	if err != nil || page.Reason != string(site.FilesImage) || page.Upgrade != "" {
		t.Fatalf("%+v %v", page, err)
	}
	if _, err = x.ManagementCheckBegin(t.Context(), before.ID, management.CheckInput{Source: "git"}, true); planCode(err) != string(site.FilesImage) {
		t.Fatal(err)
	}
}

func TestFilesBeforeTheUpgrade(t *testing.T) {
	h := setupHostLab(t, 32)
	s, err := h.Create(site.Spec{Domain: "store.test", Type: "php", Health: "/", Port: 8080})
	must(t, err)
	page, err := h.ManagementFiles(t.Context(), s.ID)
	if err != nil || page.Reason != string(site.FilesUpgrade) || page.Upgrade == "" {
		t.Fatalf("%+v %v", page, err)
	}
	if _, err = h.UploadBegin(t.Context(), management.UploadInput{Name: "a.zip", Size: 1}); planCode(err) != string(site.FilesUpgrade) {
		t.Fatal(err)
	}
	if _, err = h.ManagementCheckBegin(t.Context(), "", management.CheckInput{Source: "git", Repository: "acme/shop"}, true); planCode(err) != string(site.FilesUpgrade) {
		t.Fatal(err)
	}
	must(t, h.cleanFiles(t.Context()))
}

func TestCommits(t *testing.T) {
	x := newSourceLab(t)
	env := x.now().ID
	if _, err := x.ManagementCommits(t.Context(), env, true, true); err != agent.Refusal("no_repository") {
		t.Fatal(err)
	}
	x.hub.Repo("acme/shop", true)
	first := x.hub.Push("acme/shop", "one", map[string]string{"index.php": "1"})
	x.change(t, "access-add", gitHubSecret("acme", registryToken))
	x.source(t, site.Source{Repository: "acme/shop", Branch: "main"})
	if _, err := x.ManagementCommits(t.Context(), env, false, false); err != agent.Refusal("two_factor_required") {
		t.Fatal(err)
	}
	list, err := x.ManagementCommits(t.Context(), env, false, true)
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != first || list.Online != nil || list.More || list.CheckedAt == "" {
		t.Fatalf("%+v %v", list, err)
	}
	// The first one goes online.
	release := commitOf(t, x.SiteManager, "one")
	release.Tree.Origin, release.Tree.Revision = "github", first
	x.deploy(release)
	second := x.hub.Push("acme/shop", "two", nil)
	asked := len(x.hub.Asked())
	list, err = x.ManagementCommits(t.Context(), env, true, true) // The button, seconds later.
	if err != nil || len(x.hub.Asked()) != asked || len(list.Items) != 0 || list.Online == nil || list.Online.ID != first || !list.Online.Online {
		t.Fatalf("%+v %v", list, err)
	}
	older := func(d time.Duration) {
		c := &x.work().commits
		c.mu.Lock()
		defer c.mu.Unlock()
		a := c.lists[env]
		a.at = a.at.Add(-d)
		c.lists[env] = a
	}
	older(commitsPause)
	if list, err = x.ManagementCommits(t.Context(), env, false, true); err != nil || len(x.hub.Asked()) != asked {
		t.Fatal("asked again before five minutes", err)
	}
	if list, err = x.ManagementCommits(t.Context(), env, true, true); err != nil || len(list.Items) != 1 || list.Items[0].ID != second || list.Online == nil {
		t.Fatalf("%+v %v", list, err)
	}
	older(commitsAge)
	asked = len(x.hub.Asked())
	if again, err := x.ManagementCommits(t.Context(), env, false, true); err != nil || len(x.hub.Asked()) != asked+1 || !reflect.DeepEqual(again.Items, list.Items) || again.CheckedAt == "" {
		t.Fatal("not one request for a branch that did not move", x.hub.Asked()[asked:], err)
	}
	// Another source has another list at once.
	x.source(t, site.Source{Repository: "acme/shop", Branch: "gone"})
	if _, err = x.ManagementCommits(t.Context(), env, false, true); planCode(err) != github.NotFound {
		t.Fatal(err)
	}
	for i := range github.Commits + 5 {
		x.hub.Push("acme/shop", strconv.Itoa(i), nil)
	}
	x.source(t, site.Source{Repository: "acme/shop", Branch: "main"})
	older(commitsPause)
	if list, err = x.ManagementCommits(t.Context(), env, true, true); err != nil || len(list.Items) != github.Commits || !list.More {
		t.Fatal(len(list.Items), list.More, err)
	}
}

// Files that CI or a terminal sends use the same way.
func TestPrepareFiles(t *testing.T) {
	x := newSourceLab(t)
	data := zipFiles(t, map[string]string{"index.php": "x"})
	from := FileSource{Origin: "ci", Revision: strings.Repeat("a", 40), Size: int64(len(data)), SHA256: sumOf(data)}
	got, err := x.PrepareFiles(t.Context(), x.domain, from, bytes.NewReader(data))
	if err != nil || got.ID == "" || !slices.Equal(x.trees(t), []string{got.Files}) {
		t.Fatal(got, err)
	}
	// The body is read before anybody can say that nothing is needed.
	body := bytes.NewReader(data)
	again, err := x.PrepareFiles(t.Context(), x.domain, from, body)
	if err != nil || again.Files != got.Files || again.ID == got.ID || body.Len() != 0 {
		t.Fatal(again, err, body.Len())
	}
	broken := errors.New("connection lost")
	for name, c := range map[string]struct {
		body io.Reader
		size int64
		sum  string
		want string
	}{
		"short":     {bytes.NewReader(data[1:]), from.Size, from.SHA256, "wrong_size"},
		"long":      {io.MultiReader(bytes.NewReader(data), strings.NewReader("x")), from.Size, from.SHA256, "wrong_size"},
		"other sum": {bytes.NewReader(data), from.Size, sumOf(nil), "wrong_sum"},
		"broken":    {io.MultiReader(bytes.NewReader(data[:10]), iotest.ErrReader(broken)), from.Size, from.SHA256, "unavailable"},
	} {
		f := from
		f.Size, f.SHA256, f.Revision = c.size, c.sum, strings.Repeat("b", 40)
		if _, err := x.PrepareFiles(t.Context(), x.domain, f, c.body); planCode(err) != c.want {
			t.Error(name, err)
		}
	}
	// Cancelling ends a body that says nothing, and removes what came.
	ctx, cancel := context.WithCancel(t.Context())
	silent, feed := io.Pipe()
	go func() { _, _ = feed.Write(data[:10]); cancel() }()
	from.Revision = strings.Repeat("c", 40)
	if _, err = x.PrepareFiles(ctx, x.domain, from, silent); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	checks, err := x.host.checks()
	must(t, err)
	for _, c := range checks {
		if left, _ := os.ReadDir(c.dir); len(left) != 1 || c.live {
			t.Fatal(left)
		}
	}
	if len(x.trees(t)) != 1 {
		t.Fatal("more files")
	}
}

func TestPackagesOfAProject(t *testing.T) {
	x := newSourceLab(t)
	x.change(t, "access-add", composerSecret("repo.example.com", "ada", registryToken))
	x.change(t, "access-add", composerSecret("cdn.example.com", "", ""))
	env := x.now().ID
	project := zipFiles(t, map[string]string{"composer.json": "{}", "composer.lock": "{}", "bin/run": "x"})
	in := management.CheckInput{Source: "files", Upload: x.upload(t, project)}
	var asked packageRequest
	var secret []byte
	x.tools.packages.install = func(ctx context.Context, d *tree.Draft, p packageRequest, step func(string)) (packageReport, error) {
		asked = p
		step("download")
		if a, ok, err := p.Hosts(ctx, "repo.example.com"); err != nil || !ok || a.User != "ada" || string(a.Secret) != registryToken {
			t.Error("no secret", err)
		} else {
			secret = a.Secret
		}
		if a, ok, err := p.Hosts(ctx, "cdn.example.com"); err != nil || !ok || len(a.Secret) != 0 {
			t.Error("the host is not allowed", err)
		}
		if _, ok, err := p.Hosts(ctx, "evil.example.com"); err != nil || ok {
			t.Error("an unknown host is allowed", err)
		}
		if st, err := os.Stat(p.Project); err != nil || st.Mode().Perm() != 0700 || string(read(t, filepath.Join(p.Project, "bin/run"))) != "x" {
			t.Error("the project is not there", err)
		}
		return packageReport{Count: 87, Plugins: []string{"acme/plugin"}, Scripts: []string{"post-install-cmd"}}, d.File("vendor/autoload.php", false, 1, strings.NewReader("x"))
	}
	c := x.checked(t, env, in)
	if c.State != "ready" || *c.Packages != (management.Packages{State: "installed", Count: 87}) || states(c) != "get:done unpack:done packages:done" || !slices.Equal(noticeOf(c, "plugins_skipped"), []string{"acme/plugin", "post-install-cmd"}) {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	s := x.now()
	if want := (site.Site{ID: env, ApplicationID: s.ApplicationID, EnvironmentName: s.EnvironmentName, ServerID: s.ServerID}); !reflect.DeepEqual(asked.Site, want) || asked.Image.PHP != "8.5" || asked.Job != c.ID {
		t.Fatalf("%+v", asked)
	}
	if len(secret) == 0 || strings.Trim(string(secret), "\x00") != "" {
		t.Fatal("the secret stays in memory")
	}
	if list, err := tree.Read(x.host.treeRoot(), x.prepared(t)[0].Files); err != nil || !list.HasFolder("vendor") {
		t.Fatal(err)
	}
	for _, a := range x.saved(t) {
		if !slices.Equal(a.Sites, []string{x.domain}) {
			t.Errorf("%+v", a)
		}
	}
	if _, err := os.Stat(asked.Project); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the copy for Composer stays", err)
	}
	// Without two-factor login the secret stays locked.
	in.PHP, in.Upload = "8.4", x.upload(t, project)
	x.tools.packages.install = func(ctx context.Context, _ *tree.Draft, p packageRequest, _ func(string)) (packageReport, error) {
		_, _, err := p.Hosts(ctx, "repo.example.com")
		return packageReport{}, err
	}
	c, err := x.ManagementCheckBegin(t.Context(), env, in, false)
	must(t, err)
	if c = x.wait(t, c.ID); c.Refusal == nil || c.Refusal.Code != "two_factor_required" {
		t.Fatalf("%+v", c.Refusal)
	}
	noToken(t, labRoot(x.SiteManager), c)
	uses := func(want int) {
		t.Helper()
		for _, a := range x.saved(t) {
			if len(a.Sites) != want {
				t.Fatalf("%+v", a)
			}
		}
	}
	// A failed check changes nothing. One that needs no host ends the use, and
	// the same files as before need the hosts again.
	uses(1)
	x.checked(t, env, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"index.php": "x"}))})
	uses(0)
	in.PHP, in.Upload = "", x.upload(t, project)
	if again := x.checked(t, env, in); again.State != "ready" {
		t.Fatalf("%+v", again.Refusal)
	}
	uses(1)
	// A new site has no ID yet. Its packages still belong to this server.
	x.tools.packages.install = func(_ context.Context, _ *tree.Draft, p packageRequest, _ func(string)) (packageReport, error) {
		asked = p
		return packageReport{}, nil
	}
	in.Upload = x.upload(t, zipFiles(t, map[string]string{"composer.json": "{}", "composer.lock": "{}", "new.php": "x"}))
	if c = x.checked(t, "", in); c.State != "ready" || !reflect.DeepEqual(asked.Site, site.Site{ServerID: s.ServerID}) || asked.Job != c.ID {
		t.Fatalf("%+v %+v %+v", c, c.Refusal, asked)
	}
}

// laravelZip is a project as Laravel makes it, with vendor and without the link
// that "php artisan storage:link" would add.
func laravelZip(t *testing.T, front, artisan string) []byte {
	return zipFiles(t, map[string]string{
		"shop/public/index.php": front, "shop/artisan": artisan, "shop/version.txt": "zip", "shop/vendor/autoload.php": "<?php", "shop/vendor/laravel/framework/a.php": "<?php",
		"shop/composer.json": `{"require":{"laravel/framework":"^12"}}`, "shop/bootstrap/cache/.gitignore": "*",
		"shop/storage/app/public/.gitignore": "*", "shop/storage/framework/views/.gitignore": "*",
	})
}

// fromZip goes the way of the form: a check without a site, its suggestions, a
// check of the site with them, and the version of what that one prepared.
func (x *sourceLab) fromZip(t *testing.T, data []byte) site.Release {
	t.Helper()
	upload := x.upload(t, data)
	first := x.checked(t, "", management.CheckInput{Source: "files", Upload: upload})
	if first.State != "ready" || first.Detected.Preset != "laravel" {
		t.Fatalf("%+v %+v", first, first.Refusal)
	}
	d := first.Detected
	c := x.checked(t, x.now().ID, management.CheckInput{Source: "files", Upload: upload, Writable: d.Writable})
	if c.State != "ready" || !reflect.DeepEqual(c.Writable, d.Writable) {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	folders, err := management.WritableFolders(c.Writable, d.Root)
	must(t, err)
	var commands []site.Command
	for _, l := range d.Commands {
		commands = append(commands, site.Command{Text: l.Text, Limit: l.Limit})
	}
	row := x.prepared(t)[0]
	reviewed, err := readCheck(filepath.Join(x.host.incoming(), checkPrefix+first.ID))
	must(t, err)
	if row.ID != c.ID || row.Files != reviewed.rec.Files {
		t.Fatal("the site gets other files than the form", row)
	}
	return site.Release{Image: row.Image, Folder: d.Root, Names: true, Tree: site.Tree{Files: row.Files, Folders: site.EncodeFolders(folders), Commands: site.EncodeCommands(commands), Origin: row.Origin, Name: row.Name}}
}

// A ZIP of a Laravel project becomes the first version with what the check
// suggests. The link for public files is part of what was checked.
// TestFoldersDocker does the same with the real images.
func TestZipToFirstVersion(t *testing.T) {
	x := newSourceLab(t)
	x.tools.images = func() []engine.PHPImage { return []engine.PHPImage{{PHP: "8.5", Image: sourceImage}} }
	laravel(t, x.docker)
	r := x.fromZip(t, laravelZip(t, "<?php", "<?php"))
	list, err := tree.Read(x.host.treeRoot(), r.Tree.Files)
	must(t, err)
	if !slices.ContainsFunc(list.Entries, func(e tree.Entry) bool {
		return e.Path == "public/storage" && e.Kind == tree.Link && e.Target == "../storage/app/public"
	}) {
		t.Fatal("no link", list.Entries)
	}
	if got, err := list.Visitors(r.Folder, []string{"storage", "bootstrap/cache"}); err != nil || !slices.Equal(got, []string{"/storage"}) {
		t.Fatal(got, err)
	}
	s := x.deploy(r)
	if s.Revision != 1 || s.Active.Tree.Files != r.Tree.Files || s.Active.Tree.Name != "shop.zip" {
		t.Fatalf("%+v", s.Active)
	}
	if got := x.started(); !slices.Equal(got, []string{"php artisan package:discover"}) {
		t.Fatal(got)
	}
	if runs := x.runs(s.Active.ID); len(runs) != 1 || runs[0].State != inventory.StepOK {
		t.Fatalf("%+v", runs)
	}
	contents, err := s.Active.SavedContents()
	must(t, err)
	if !slices.ContainsFunc(contents.Values, func(v string) bool {
		return strings.HasPrefix(v, site.VisitorVariable+"=") && strings.Contains(v, "/storage")
	}) {
		t.Fatal("PHP would run uploaded files", contents.Values)
	}
	if state := x.folders(); len(state.Folders) != 2 || !state.Folders[1].Public || state.Folders[1].Path != "storage" {
		t.Fatalf("%+v", state)
	}
}

// The check never replaces a link or a folder of the project.
func TestCheckKeepsAnOwnLink(t *testing.T) {
	for name, own := range map[string]string{"a folder": "public/storage/logo.svg", "a file": "public/storage"} {
		x := newSourceLab(t)
		files := map[string]string{"public/index.php": "<?php", "artisan": "x", "composer.json": `{"require":{"laravel/framework":"^12"}}`, "vendor/a.php": "x", own: "mine"}
		c := x.checked(t, x.now().ID, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, files))})
		if c.State != "ready" {
			t.Fatalf("%s: %+v", name, c.Refusal)
		}
		list, err := tree.Read(x.host.treeRoot(), x.prepared(t)[0].Files)
		must(t, err)
		if slices.ContainsFunc(list.Entries, func(e tree.Entry) bool { return e.Kind == tree.Link }) || !list.HasFolder("storage") {
			t.Fatal(name, list.Entries)
		}
	}
}

// The form of a new site and the settings of one refuse a folder with the same
// code.
func TestFolderCodesAreTheSame(t *testing.T) {
	x := newSourceLab(t)
	x.deploy(commitOf(t, x.SiteManager, "one"))
	s := x.now()
	upload := x.upload(t, zipFiles(t, map[string]string{"public/index.php": "x", "notes": "x"}))
	many := []management.WritableFolder{}
	for i := range site.WritableFolders + 1 {
		many = append(many, versionRow(fmt.Sprint("f", i)))
	}
	leave := versionRow("a")
	leave.LeaveOut = []string{"b"}
	code := func(err error, c management.FileCheck) string {
		if err != nil {
			return planCode(err)
		} else if c.Refusal != nil {
			return c.Refusal.Code
		}
		return c.State
	}
	for want, rows := range map[string][]management.WritableFolder{
		"writable_many": many, "writable_nested": {keptRow("a"), versionRow("a/b")}, "writable_vendor": {keptRow("vendor")},
		"writable_invalid": {keptRow("../a")}, "writable_invalid ": {keptRow("a", "../b")}, "writable_invalid  ": {leave},
		"writable_file": {keptRow("public/index.php")}, "writable_served": {keptRow("public")},
	} {
		want = strings.TrimSpace(want)
		_, _, err := x.ManagementDeployment(t.Context(), s.ID, management.SaveFolders, management.Selection{Folders: rows})
		if err == nil || planCode(err) != want {
			t.Error("settings", rows, err, want)
		}
		for _, id := range []string{"", s.ID} {
			c, err := x.ManagementCheckBegin(t.Context(), id, management.CheckInput{Source: "files", Upload: upload, Writable: rows}, true)
			if err == nil {
				c = x.wait(t, c.ID)
			}
			// Nobody knows the root folder of a new site yet.
			if got := code(err, c); got != want && !(id == "" && want == "writable_served" && got == "ready") {
				t.Error("check", id, rows, got, want)
			}
		}
	}
}
