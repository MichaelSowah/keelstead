// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"filippo.io/age"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

func backupFixture(t *testing.T) (SiteManager, age.Identity) {
	l, o, id := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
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
	dirs, err := os.ReadDir(m.host.backups())
	must(t, err)
	if len(dirs) != 1 {
		t.Fatal("partial backup published")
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
				return backup.Encrypt(t.Context(), io.Discard, recipient, &backup.Manifest{}, func(w *backup.Writer) error { return m.host.siteFiles(t.Context(), t.TempDir(), w, db, &env) })
			}))
			if len(env.Revisions) != 1 || env.Revisions[0].Release.Image != sourceImage || env.Revisions[0].Release.Runtime != runtime {
				t.Fatal("lost pinned image")
			}
			_, err = m.Backup(t.Context(), stageTarget, "test")
			must(t, err)
		})
	}
}
func TestBackupChangingUploads(t *testing.T) {
	m, id := backupFixture(t)
	dir := t.TempDir()
	must(t, os.WriteFile(dir+"/example", []byte("a"), 0600))
	for _, test := range []string{"changed", "link", "hardlink"} {
		err := backup.Encrypt(context.Background(), io.Discard, id.(*age.HybridIdentity).Recipient(), &backup.Manifest{}, func(w *backup.Writer) error {
			if test == "link" {
				must(t, os.Symlink(m.host.key(), dir+"/link"))
				defer os.Remove(dir + "/link")
			}
			if test == "hardlink" {
				must(t, os.Link(dir+"/example", dir+"/second"))
			}
			return w.StableTree("uploads", dir, func() error { return os.WriteFile(dir+"/example", []byte("b"), 0600) })
		})
		if err == nil {
			t.Fatal(test)
		}
	}
}
