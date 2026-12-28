// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// fileEngine runs versions from files on the image of the lab. The published
// images have another name, and CheckFolder knows only those.
type fileEngine struct {
	labEngine
	image, id string
}

func (e fileEngine) Pull(ctx context.Context, image string) (string, error) {
	if image == e.image {
		return e.id, nil
	}
	return e.labEngine.Pull(ctx, image)
}

func (fileEngine) CheckFolder(context.Context, site.Site) (string, error) { return "", nil }

// A site from a ZIP with packages goes online with real Docker, and comes back
// on another server that reaches neither GitHub nor a package host.
func TestPackageLabBackup(t *testing.T) {
	crashChild(t, os.Geteuid())
	l := newLab(t)
	x := newSourceLab(t)
	siteUser, siteGroup = 65532, 65532
	php := os.Getenv("KEELSTEAD_TEST_PHP")
	_, digest, _ := strings.Cut(strings.TrimSpace(l.shell("docker image inspect --format '{{index .RepoDigests 0}}' "+php)), "@")
	image, id := stageRepo+"@"+digest, strings.TrimSpace(l.shell("docker image inspect --format '{{.Id}}' "+php))
	l.shell("docker tag " + php + " " + stageRepo + ":lab")
	connect := func() (candidateEngine, error) {
		d, err := l.m.connect()
		if err != nil {
			return nil, err
		}
		return fileEngine{d.(labEngine), image, id}, nil
	}
	x.connect = connect
	x.tools.images = func() []engine.PHPImage { return []engine.PHPImage{l.image} }
	remove := func(m SiteManager, name string) {
		t.Helper()
		d, err := m.connect()
		must(t, err)
		defer d.Close()
		s, err := m.recorded(name)
		if errors.Is(err, site.ErrMissing) {
			return // Deleted, with its container.
		}
		must(t, err)
		s.Candidate = s.Active
		must(t, d.Remove(context.Background(), s))
	}
	ask := func(m SiteManager, name string) string {
		t.Helper()
		s, err := m.recorded(name)
		must(t, err)
		r, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", s.Active.Port))
		must(t, err)
		defer r.Body.Close()
		body, err := io.ReadAll(r.Body)
		must(t, err)
		return string(body)
	}

	must(t, os.WriteFile("/root/list-mode", []byte("clean"), 0600))
	x.change(t, "access-add", composerSecret("private.example.com", "me", labSecret))
	dir := l.project(`{"name":"acme/site","autoload":{"psr-4":{"App\\":"app/"}},"repositories":[{"packagist.org":false}]}`, labPackage{name: "acme/x", url: "https://private.example.com/x.zip"})
	files := map[string]string{"cache/base.txt": "x", "data/logs/.gitignore": "*", "public/index.php": `<?php
require __DIR__ . '/../vendor/autoload.php';
file_put_contents('/app/data/seen', 'by the site');
echo class_exists('App\Kernel') ? 'kernel ' : 'none ', file_exists('/app/vendor/acme/x/src/Plugin.php') ? 'package ' : 'none ', @file_get_contents('/app/data/who') ?: 'nobody';`}
	for _, name := range []string{"composer.json", "composer.lock", "app/Kernel.php"} {
		files[name] = string(read(t, filepath.Join(dir, name)))
	}
	c, err := x.ManagementCheckBegin(t.Context(), x.now().ID, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, files)), PHP: "8.5"}, true)
	must(t, err)
	if c = x.wait(t, c.ID); c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	release := site.Release{Image: image, Folder: "public", Names: true, Tree: site.Tree{Files: x.trees(t)[0], Folders: site.EncodeFolders([]site.Folder{{Path: "cache"}, {Path: "data", Kept: true}}), Origin: "zip"}}
	s := x.deploy(release)
	defer remove(x.SiteManager, x.domain)
	const nobody, known = "kernel package nobody", "kernel package shop"
	if got := ask(x.SiteManager, x.domain); got != nobody {
		t.Fatal(got)
	}
	// Another site has the very same files, and data of its own.
	second := x.other(t, "second.test")
	second.deploy(release)
	defer remove(x.SiteManager, second.domain)

	// The site has a link and a log that never rests.
	data := x.mount(s.Active, "/app/data")
	must(t, os.WriteFile(filepath.Join(data, "who"), []byte("shop"), 0644))
	must(t, os.Symlink("/etc/passwd", filepath.Join(data, "link")))
	quiet, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		f, err := os.OpenFile(filepath.Join(data, "logs/app.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			return
		}
		defer f.Close()
		const line = "one more line of the log\n"
		_, _ = f.WriteString(strings.Repeat(line, 1<<20)) // Long enough that reading it takes a while.
		for {
			select {
			case <-quiet:
				return
			case <-time.After(100 * time.Microsecond):
				_, _ = f.WriteString(line)
			}
		}
	}()
	named := func(who string, kept []KeptWarning) {
		t.Helper()
		if len(kept) != 1 || kept[0].Path != "data" || kept[0].Count != 2 {
			t.Fatalf("%s %+v", who, kept)
		}
		for _, n := range kept[0].Named {
			if n != (backup.Named{Path: "link", Reason: backup.NamedLink}) && n != (backup.Named{Path: "logs/app.log", Reason: backup.NamedChanged}) {
				t.Fatalf("%s %+v", who, n)
			}
		}
	}
	restored := func(m SiteManager, name string) {
		t.Helper()
		if got := ask(m, name); got != known {
			t.Fatal(got)
		}
		dir := on(m, x.filesLab, name).mount(on(m, x.filesLab, name).now().Active, "/app/data")
		if got := read(t, filepath.Join(dir, "seen")); string(got) != "by the site" {
			t.Fatalf("%q", got)
		}
		log := string(read(t, filepath.Join(dir, "logs/app.log")))
		if !strings.HasPrefix(log, "one more line of the log\n") {
			t.Fatalf("%.50q", log)
		}
		if _, err := os.Lstat(filepath.Join(dir, "link")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("a link", err)
		}
	}

	all, _, server := openBackup(t, x.SiteManager, x.key, "")
	one, _, single := openBackup(t, x.SiteManager, x.key, x.domain)
	close(quiet)
	<-done
	named("server", all.Kept)
	named("site", one.Kept)
	l.requests()
	l.deleted(t, x, s, second, data)
	remove(x.SiteManager, second.domain) // The new server has the same IDs.

	target, run := restoreFixture(t, x.SiteManager, all.ID, server)
	plan, err := run("")
	must(t, err)
	plan, err = run(plan.Confirmation)
	must(t, err)
	if len(plan.NotStarted) != 0 {
		t.Fatalf("%+v", plan)
	}
	named("plan", plan.Kept)
	defer remove(target, x.domain)
	defer remove(target, second.domain)
	list, err := tree.Verify(t.Context(), target.host.treeRoot(), s.Active.Tree.Files)
	must(t, err)
	if !list.HasFolder("vendor/acme/x") {
		t.Fatal("no packages")
	}
	restored(target, x.domain)
	if got := ask(target, second.domain); got != nobody {
		t.Fatal("the data of another site", got)
	}

	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, single, 0600))
	copied := newFilesLab(t)
	siteUser, siteGroup = 65532, 65532
	copied.connect = connect
	restore := func(confirm string) (ImportPlan, error) {
		return copied.RestoreSite(t.Context(), one.ID, path, "copy.test", confirm, bytes.NewReader(read(t, x.host.key())))
	}
	imported, err := restore("")
	must(t, err)
	_, err = restore(imported.Confirmation)
	must(t, err)
	defer remove(copied.SiteManager, "copy.test")
	named("copy", imported.Kept)
	restored(copied.SiteManager, "copy.test")
	if got := l.requests(); len(got) != 0 {
		t.Fatal("a restore asked somebody else:", got)
	}
}

// deleted removes a site for good while another one with the same files runs. The
// removal is killed again and again.
func (l *lab) deleted(t *testing.T, x *sourceLab, s site.Site, second *filesLab, data string) {
	t.Helper()
	ctx := t.Context()
	saves := func() string {
		t.Helper()
		r, _, _ := openBackup(t, x.SiteManager, x.key, "")
		return r.ID
	}
	must(t, os.WriteFile(filepath.Join(second.mount(second.now().Active, "/app/data"), "mine"), []byte("of the second site"), 0644))
	for i := range 20000 {
		dir := fmt.Sprintf("%s/many/%d", data, i%100)
		must(t, os.MkdirAll(dir, 0755))
		must(t, os.WriteFile(fmt.Sprint(dir, "/", i), nil, 0644))
	}
	survives := func(name string) {
		t.Helper()
		now := second.now()
		r, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", now.Active.Port))
		must(t, err)
		defer r.Body.Close()
		body, err := io.ReadAll(r.Body)
		must(t, err)
		if string(body) != "kernel package nobody" || string(read(t, filepath.Join(second.mount(now.Active, "/app/data"), "mine"))) != "of the second site" {
			t.Fatalf("%s %q", name, body)
		}
		_, err = tree.Verify(ctx, x.host.treeRoot(), s.Active.Tree.Files)
		must(t, err)
	}
	must(t, x.Delete(ctx, x.domain, Confirmation(x.now())))
	purge := crashPurger(x.SiteManager)
	purge.readers.docker = engine.InspectRetired
	// The link is in no backup, so none is a proof.
	proof := saves()
	if _, err := purge.check(ctx, s.ID, proof); err == nil || !strings.Contains(err.Error(), "kept folder data: link") {
		t.Fatal(err)
	}
	must(t, os.Remove(filepath.Join(data, "link")))
	proof = saves()
	for _, at := range []string{"intent:", "before:isolate", "after:isolate", "before:remove held folder", "partly:remove held folder", "partly:remove held folder", "after:remove held folder", "verified:remove held folder", "after:remove empty holding", "before:finalize", "verified:finalize"} {
		p, err := purge.check(ctx, s.ID, proof)
		must(t, err)
		killAt(t, purge, s.ID, p, at)
		st := purgeStatusAfterKill(t, x.SiteManager, s.ID)
		if (st.Finished != "") != (at == "verified:finalize") {
			t.Fatalf("%s %+v", at, st)
		}
		must(t, x.cleanVersions(ctx))
		survives(at)
	}
	if _, err := os.Lstat(filepath.Join(x.host.sites, s.ApplicationID, s.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	// Its files go with the last site that has them.
	last := second.now()
	must(t, x.Delete(ctx, second.domain, Confirmation(last)))
	p, err := purge.check(ctx, last.ID, saves())
	must(t, err)
	_, err = purge.confirm(ctx, last.ID, p.Token, approvePurge)
	must(t, err)
	// The first removal was killed before it forgot the check of its site, so
	// the clean-up does that a day later.
	checks, err := x.host.checks()
	must(t, err)
	for _, c := range checks {
		must(t, os.RemoveAll(c.dir))
	}
	long := time.Now().Add(-2 * waitingTime)
	must(t, os.Chtimes(filepath.Join(x.host.treeRoot(), s.Active.Tree.Files), long, long))
	must(t, x.cleanFiles(ctx))
	if names := x.trees(t); len(checks) != 1 || len(names) != 0 {
		t.Fatal(len(checks), names)
	}
	saves()
}

// How long a project with a large vendor folder takes.
func TestPackageLabBackupSize(t *testing.T) {
	packageLab(t)
	h := newFilesLab(t)
	d, err := tree.Begin(h.host.treeRoot())
	must(t, err)
	must(t, d.File("public/index.php", false, 5, strings.NewReader("<?php")))
	must(t, d.Folder("bootstrap/cache"))
	const count, size = 20000, 7 << 10
	data := bytes.Repeat([]byte("0123456789abcdef"), size/16)
	for i := range count {
		copy(data, fmt.Sprintf("%08d", i))
		must(t, d.File(fmt.Sprintf("vendor/p%03d/src/F%05d.php", i%200, i), false, size, bytes.NewReader(data)))
	}
	name, err := d.Publish(t.Context())
	must(t, err)
	r := commitOf(t, h.SiteManager, "one", cacheOnly...)
	r.Tree.Files = name
	h.deploy(r)
	start := time.Now()
	b, err := h.Backup(t.Context(), "", "test")
	must(t, err)
	saved := time.Since(start)
	_, plain := readBackup(t, h.SiteManager, h.key, b)
	target, run := restoreFixture(t, h.SiteManager, b.ID, plain)
	start = time.Now()
	plan, err := run("")
	must(t, err)
	checked := time.Since(start)
	start = time.Now()
	_, err = run(plan.Confirmation)
	must(t, err)
	t.Logf("%d files, %d MiB: backup %s with %d MiB, check of a restore %s, restore %s", count, count*size>>20, saved.Round(time.Millisecond), b.Size>>20, checked.Round(time.Millisecond), time.Since(start).Round(time.Millisecond))
	_, err = tree.Verify(t.Context(), target.host.treeRoot(), name)
	must(t, err)
}
