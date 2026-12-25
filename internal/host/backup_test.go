// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

// backupFixture is a server that an older release installed.
func backupFixture(t *testing.T) (SiteManager, age.Identity) {
	return serverFixture(t, func(l layout, o Options) error { _, err := initFirst(l, o); return err })
}

func newServer(t *testing.T) (SiteManager, age.Identity) {
	return serverFixture(t, func(l layout, o Options) error { _, err := l.initialize(o, testMount); return err })
}

func serverFixture(t *testing.T, install func(layout, Options) error) (SiteManager, age.Identity) {
	t.Helper()
	l, o, id := sandbox(t)
	must(t, install(l, o))
	var err error
	l.sites, err = filepath.EvalSymlinks(l.sites)
	must(t, err)
	return SiteManager{host: l, supported: func() error { return nil }, router: &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}}, id
}

func openBackup(t *testing.T, m SiteManager, id age.Identity, domain string) (Receipt, backup.Manifest, []byte) {
	t.Helper()
	r, err := m.Backup(t.Context(), domain, "test")
	must(t, err)
	_, err = m.VerifyBackup(r.ID)
	must(t, err)
	path := filepath.Join(m.host.backups(), r.ID, backup.Archive)
	data := read(t, path)
	if bytes.Contains(data, []byte("manifest.json")) {
		t.Fatal("unencrypted")
	}
	reader, err := age.Decrypt(bytes.NewReader(data), id)
	must(t, err)
	plain, err := io.ReadAll(reader)
	must(t, err)
	if bytes.Contains(plain, read(t, m.host.key())) {
		t.Fatal("host key in archive")
	}
	manifest, err := backup.Verify(bytes.NewReader(plain), r.ID)
	must(t, err)
	if manifest.Scope != r.Scope || manifest.ServerID != r.ServerID {
		t.Fatal("receipt mismatch")
	}
	return r, manifest, plain
}
func TestBackupScopeIntegrity(t *testing.T) {
	m, id := backupFixture(t)
	for _, name := range []string{"a.test", "b.test"} {
		_, err := m.Create(site.Spec{Domain: name, Type: "docker", Health: "/", Port: 8080})
		must(t, err)
		_, err = m.ChangeSettings(name, map[string]site.Setting{"VALUE": {Value: "hidden-" + name, Secret: true}})
		must(t, err)
	}
	b, err := m.recorded("b.test")
	must(t, err)
	r, manifest, plain := openBackup(t, m, id, "a.test")
	for _, value := range []string{b.ID, b.Domain, "host/", "hidden-"} {
		if bytes.Contains(plain, []byte(value)) {
			t.Fatal("unscoped or unencrypted record")
		}
	}
	if len(manifest.Environments) != 1 || !bytes.Contains(plain, []byte("ciphertext")) {
		t.Fatal("missing encrypted record")
	}
	bad := bytes.Replace(plain, []byte("ciphertext"), []byte("CIPHERTEXT"), 1)
	for _, payload := range [][]byte{bad, plain[:len(plain)-1], append(plain, 0)} {
		if _, err = backup.Verify(bytes.NewReader(payload), r.ID); err == nil {
			t.Fatal("accepted damaged archive")
		}
	}
	if _, err = backup.Verify(bytes.NewReader(plain), b.ID); err == nil {
		t.Fatal("wrong ID")
	}
	must(t, os.Truncate(filepath.Join(m.host.backups(), r.ID, backup.Archive), 12))
	if _, err = m.VerifyBackup(r.ID); err == nil {
		t.Fatal("accepted truncated ciphertext")
	}
	must(t, m.Delete(t.Context(), b.Domain, Confirmation(b)))
	_, err = m.Create(b.Spec)
	must(t, err)
	_, host, _ := openBackup(t, m, id, "")
	if len(host.Environments) != 3 || !host.Environments[2].Retired || host.Environments[2].Site.ID != b.ID {
		t.Fatal("lost retired environment")
	}
}

func TestBackupDirectHistory(t *testing.T) {
	m, id := backupFixture(t)
	ctx := t.Context()
	s, err := m.Create(site.Spec{Domain: "a.test", Type: "static", Health: "/", SPA: true})
	must(t, err)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	for i, v := range []string{"first index", "second index"} {
		must(t, os.WriteFile(dir+"/index.html", []byte(v), 0600))
		c, err := m.Prepare(ctx, s.Domain, "static", dir, int64(i), false)
		must(t, err)
		if _, err = m.Backup(ctx, s.Domain, "test"); err == nil {
			t.Fatal("backed up pending candidate")
		}
		must(t, m.Activate(ctx, s.Domain, c.ID, "local", int64(i)))
	}
	must(t, m.Rollback(ctx, s.Domain, 2))
	_, err = m.Create(site.Spec{Domain: "b.test", Type: "proxy", Health: "/ready"})
	must(t, err)
	var hits, status atomic.Int32
	status.Store(200)
	origin := testUpstream(t, &hits, &status, false)
	_, err = m.AuthorizeOrigin(ctx, "b.test", origin, false)
	must(t, err)
	c, err := m.Prepare(ctx, "b.test", "proxy", origin, 0, false)
	must(t, err)
	must(t, m.Activate(ctx, "b.test", c.ID, "local", 0))
	_, host, data := openBackup(t, m, id, "")
	if len(host.Environments[0].Revisions) != 3 || host.Environments[1].Revisions[0].Release.Origin.URL != origin || !bytes.Contains(data, []byte("first index")) || !bytes.Contains(data, []byte("second index")) {
		t.Fatal("incomplete history")
	}
	first := host.Environments[0].Revisions[0].Release
	must(t, os.Remove(filepath.Join(m.host.publicRoot(), s.ID, first.Digest, "public", "index.html")))
	if _, err = m.Backup(ctx, "", "test"); err == nil {
		t.Fatal("accepted missing static file")
	}
	dirs, readErr := os.ReadDir(m.host.backups())
	must(t, readErr)
	var partial *PartialBackup
	if !errors.As(err, &partial) || len(partial.Saved) != 1 || len(partial.Skipped) != 1 || partial.Skipped[0] != "a.test" || len(dirs) != 2 {
		t.Fatal("expected independent site recovery", err)
	}
	if partial.Saved[0].Scope != host.Environments[1].Site.ID {
		t.Fatal("wrong fallback scope")
	}
	if _, err = m.VerifyBackup(partial.Saved[0].ID); err != nil {
		t.Fatal(err)
	}
}

func TestBackupContainerHistory(t *testing.T) {
	for kind, runtime := range map[string]string{"docker": "", "go": "go1.26.0", "php": "FrankenPHP v1.0.0 PHP 8.4.1 extensions Core,json,pdo_pgsql"} {
		t.Run(kind, func(t *testing.T) {
			m, _, _ := stagingFixture(t, kind, runtime)
			s, err := m.recorded(stageSource)
			must(t, err)
			env := backup.Environment{Site: s}
			must(t, m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
				recipient, err := vault.Recipient(h.Recipient)
				if err != nil {
					return err
				}
				return backup.Encrypt(t.Context(), io.Discard, recipient, &backup.Manifest{}, func(w *backup.Writer) error { return m.siteFiles(t.Context(), t.TempDir(), w, db, &env) })
			}))
			if len(env.Revisions) != 1 || env.Revisions[0].Release.Image != sourceImage || env.Revisions[0].Release.Runtime != runtime {
				t.Fatal("lost pinned image")
			}
			_, err = m.Backup(t.Context(), stageTarget, "test")
			must(t, err)
		})
	}
}
func TestBackupRejectsLinkedUploads(t *testing.T) {
	m, id := backupFixture(t)
	dir := t.TempDir()
	must(t, os.WriteFile(dir+"/example", []byte("a"), 0600))
	for _, test := range []string{"link", "hardlink"} {
		err := backup.Encrypt(t.Context(), io.Discard, id.(*age.HybridIdentity).Recipient(), &backup.Manifest{}, func(w *backup.Writer) error {
			if test == "link" {
				must(t, os.Symlink(m.host.key(), dir+"/link"))
				defer os.Remove(dir + "/link")
			}
			if test == "hardlink" {
				must(t, os.Link(dir+"/example", dir+"/second"))
			}
			return w.Uploads("uploads", dir, t.TempDir())
		})
		if err == nil {
			t.Fatal(test)
		}
	}
}

func TestFallbackHistoryAndRetention(t *testing.T) {
	m, id := backupFixture(t)
	ctx := t.Context()
	for _, name := range []string{"good.test", "busy.test"} {
		_, err := m.Create(site.Spec{Domain: name, Type: "static", Health: "/"})
		must(t, err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.WriteFile(dir+"/index.html", []byte("ok"), 0600))
	c, err := m.Prepare(ctx, "busy.test", "static", dir, 0, false)
	must(t, err)
	_, err = m.Backup(ctx, "", "test")
	var p *PartialBackup
	if !errors.As(err, &p) || len(p.Saved) != 1 || len(p.Skipped) != 1 || p.Skipped[0] != "busy.test" {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(m.host.backups(), p.Saved[0].ID, backup.Archive))
	must(t, err)
	defer f.Close()
	plain, err := age.Decrypt(f, id)
	must(t, err)
	b, err := backup.Verify(plain, p.Saved[0].ID)
	must(t, err)
	if len(b.Environments) != 1 || b.Environments[0].Site.Domain != "good.test" {
		t.Fatal("wrong fallback")
	}
	if !errors.Is(m.backupHealth(time.Now()).Err, ErrBackupWarning) {
		t.Fatal("hidden partial capture")
	}
	must(t, m.Activate(ctx, "busy.test", c.ID, "local", 0))
	var sets []Receipt
	if len(p.Saved[0].Sites) != 0 {
		t.Fatal("a backup of one site needs no list")
	}
	for range 3 {
		r, e := m.Backup(ctx, "", "test")
		must(t, e)
		sets = append(sets, r)
	}
	// The receipt names the active sites in the set. It survives a reread.
	var ids []string
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		sites, e := db.Sites()
		for _, s := range sites {
			ids = append(ids, s.ID)
		}
		return e
	}))
	saved, err := m.readReceipt(sets[2].ID)
	must(t, err)
	slices.Sort(ids)
	slices.Sort(saved.Sites)
	if len(ids) != 2 || !slices.Equal(ids, saved.Sites) {
		t.Fatal(ids, saved.Sites)
	}
	if err := m.backupHealth(time.Now()).Err; err != nil {
		t.Fatal(err)
	}
	if !errors.Is(m.backupHealth(time.Now().Add(37*time.Hour)).Err, ErrBackupWarning) {
		t.Fatal("stale capture")
	}
	if _, err = m.Prune(1, ""); err == nil {
		t.Fatal("unsafe retention")
	}
	plan, err := m.Prune(2, "")
	must(t, err)
	if len(plan.Remove) != 1 || plan.Remove[0].ID != sets[0].ID {
		t.Fatal(plan)
	}
	r, err := m.Backup(ctx, "", "test")
	must(t, err)
	if _, err = m.Prune(2, plan.Confirmation); err == nil {
		t.Fatal("stale confirmation")
	}
	plan, err = m.Prune(2, "")
	must(t, err)
	_, err = m.Prune(2, plan.Confirmation)
	must(t, err)
	for _, v := range []Receipt{sets[2], r, p.Saved[0]} {
		_, err = m.VerifyBackup(v.ID)
		must(t, err)
	}
	if _, err = m.VerifyBackup(sets[1].ID); err == nil {
		t.Fatal("old host set survived")
	}
	history, err := m.BackupHistory()
	must(t, err)
	if len(history) != 7 {
		t.Fatal(len(history))
	}
}

func TestBackupLiteralUnixBackslash(t *testing.T) {
	_, id := backupFixture(t)
	dir := t.TempDir()
	name := "receipt\\2026"
	must(t, os.WriteFile(filepath.Join(dir, name), []byte("ok"), 0600))
	var buffer bytes.Buffer
	manifest := backup.Manifest{}
	must(t, backup.Encrypt(t.Context(), &buffer, id.(*age.HybridIdentity).Recipient(), &manifest, func(w *backup.Writer) error { return w.Uploads("uploads", dir, t.TempDir()) }))
	if len(manifest.Entries) != 2 || !strings.HasSuffix(manifest.Entries[1].Name, name) {
		t.Fatal("changed upload name")
	}
}

func TestUnfinishedAttemptAndDamagedRetention(t *testing.T) {
	m, _ := backupFixture(t)
	_, err := m.Create(site.Spec{Domain: "safe.test", Type: "static", Health: "/"})
	must(t, err)
	var sets []Receipt
	for range 3 {
		r, e := m.Backup(t.Context(), "", "test")
		must(t, e)
		sets = append(sets, r)
	}
	p, err := m.Prune(2, "")
	must(t, err)
	must(t, os.Truncate(filepath.Join(m.host.backups(), sets[2].ID, backup.Archive), 3))
	if _, err = m.Prune(2, p.Confirmation); err == nil {
		t.Fatal("ignored truncated survivor")
	}
	_, err = m.VerifyBackup(sets[0].ID)
	must(t, err)
	func() {
		defer func() { _ = recover() }()
		_, _ = m.track("manual", "host", func() (Receipt, error) { panic("interruption") })
	}()
	history, err := m.BackupHistory()
	must(t, err)
	if history[0].State != "unfinished" {
		t.Fatal("interruption invisible")
	}
}

func TestCaptureKilledBeforePublication(t *testing.T) {
	if dir := os.Getenv("KS_CAPTURE_TEST_DIR"); dir != "" {
		id, err := age.GenerateX25519Identity()
		must(t, err)
		l := layout{data: dir}
		guard, err := lock(dir)
		must(t, err)
		defer guard.Close()
		_, err = l.capture(t.Context(), &backup.Manifest{Recipient: id.Recipient().String()}, func(tmp string, _ *backup.Writer) error {
			return syscall.Kill(os.Getpid(), syscall.SIGKILL)
		})
		t.Fatal("missed capture kill", err)
	}
	m, _ := backupFixture(t)
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCaptureKilledBeforePublication$")
	cmd.Env = append(os.Environ(), "KS_CAPTURE_TEST_DIR="+m.host.data)
	if out, err := cmd.CombinedOutput(); err == nil || cmd.ProcessState == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("%v: %s", err, out)
	}
	entries, err := os.ReadDir(m.host.backups())
	must(t, err)
	if len(entries) != 1 || !captureName.MatchString(entries[0].Name()) {
		t.Fatal(entries)
	}
	must(t, m.Reconcile(t.Context()))
	entries, err = os.ReadDir(m.host.backups())
	must(t, err)
	if len(entries) != 0 {
		t.Fatal(entries)
	}
}

func TestCleanInterruptedCapture(t *testing.T) {
	m, _ := backupFixture(t)
	r, err := m.Backup(t.Context(), "", "test")
	must(t, err)
	root := m.host.backups()
	makeDir := func() string {
		dir, err := os.MkdirTemp(root, ".capture-")
		must(t, err)
		return dir
	}
	write := func(dir, name string) string {
		p := filepath.Join(dir, name)
		must(t, os.WriteFile(p, []byte("test"), 0600))
		return p
	}
	abandoned := makeDir()
	for _, name := range []string{".init-123", "inventory.db", "postgres-456", "upload-789"} {
		write(abandoned, name)
	}
	active := makeDir()
	archive := write(active, backup.Archive)
	guard, err := lock(active)
	must(t, err)
	defer guard.Close()
	unknown := makeDir()
	keep := write(unknown, "notes")
	partial := write(unknown, ".init-42")
	outside := write(t.TempDir(), "keep")
	link := filepath.Join(makeDir(), "postgres-123")
	must(t, os.Symlink(outside, link))
	alias := filepath.Join(root, ".capture-123")
	must(t, os.Symlink(filepath.Dir(outside), alias))
	for range 2 {
		must(t, m.Reconcile(t.Context()))
		if _, e := os.Stat(abandoned); !os.IsNotExist(e) {
			t.Fatalf("capture retained: %v", e)
		}
		for _, p := range []string{archive, keep, partial, outside, link, alias} {
			_, e := os.Lstat(p)
			must(t, e)
		}
		_, err = m.VerifyBackup(r.ID)
		must(t, err)
	}
	must(t, guard.Close())
	_, err = m.Backup(t.Context(), "", "test")
	must(t, err)
	if _, e := os.Stat(active); !os.IsNotExist(e) {
		t.Fatal("next backup did not reclaim abandoned capture", e)
	}
}
