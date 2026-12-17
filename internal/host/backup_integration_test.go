// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package host

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// Use only in a disposable, socket-only PostgreSQL 16 container.
func requireBackupLab(t *testing.T) {
	t.Helper()
	if os.Getenv("KEELSTEAD_TEST_BACKUP_LAB") != "1" {
		t.Skip("requires a disposable backup lab")
	}
	interfaces, err := net.Interfaces()
	must(t, err)
	if os.Geteuid() != 0 || len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 {
		t.Fatal("run as root in a network-isolated test container")
	}
}

func startUploads(t *testing.T, dir string) *atomic.Int32 {
	t.Helper()
	must(t, os.WriteFile(dir+"/a-record", []byte("101"), 0600))
	must(t, os.WriteFile(dir+"/asset", bytes.Repeat([]byte{'p'}, 8<<20), 0600))
	var writes atomic.Int32
	done, stop := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if e := os.WriteFile(fmt.Sprintf("%s/new-%d", dir, i), []byte("new"), 0600); e != nil {
				t.Error(e)
				return
			}
			writes.Add(1)
			time.Sleep(time.Millisecond)
		}
	}()
	t.Cleanup(func() { close(stop); <-done })
	return &writes
}

func TestBusyPostgresBackup(t *testing.T) {
	requireBackupLab(t)
	m, id := backupFixture(t)
	s, err := m.Create(site.Spec{Type: "docker", Domain: "backup.test", Health: "/", Port: 8080})
	must(t, err)
	must(t, m.EnableUploads(s.Domain))
	must(t, m.writeSite(s.Domain, func(db *inventory.Store, x site.Site) error { return planImportDB(db, &x, "db", read(t, m.host.key())) }))
	s, err = m.recorded(s.Domain)
	must(t, err)
	dir, err := m.host.uploadDir(s, false, 65532)
	must(t, err)
	pg := func(in []byte, args ...string) []byte {
		cmd := exec.Command("/usr/sbin/runuser", append([]string{"-u", "postgres", "--"}, args...)...)
		cmd.Stdin = bytes.NewReader(in)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(string(out), err)
		}
		return out
	}
	db := s.Database.Physical()
	pg(nil, "createdb", db)
	t.Cleanup(func() { pg(nil, "dropdb", db) })
	pg(nil, "psql", "-v", "ON_ERROR_STOP=1", "-d", db, "-c", "create table uploads(id integer, name text);insert into uploads values (101,'a-record')")
	count := startUploads(t, dir)
	for _, domain := range []string{s.Domain, ""} {
		before := count.Load()
		receipt, manifest, plain := openBackup(t, m, id, domain)
		writes := count.Load() - before
		if writes < 1 {
			t.Fatal("writer idle")
		}
		prefix := "sites/" + s.ID + "/"
		dbIndex, files := -1, -1
		for i, e := range manifest.Entries {
			switch e.Name {
			case prefix + "postgres.dump":
				dbIndex = i
			case prefix + "uploads":
				files = i
			}
		}
		if dbIndex < 0 || dbIndex >= files {
			t.Fatal("failed database first", dbIndex, files)
		}
		dest := t.TempDir()
		unpack := backup.UnpackSite
		if domain == "" {
			unpack = backup.Unpack
		}
		_, _, err = unpack(t.Context(), bytes.NewReader(plain), receipt.ID, dest)
		must(t, err)
		pg(nil, "createdb", db+"check")
		pg(read(t, filepath.Join(dest, prefix, "postgres.dump")), "pg_restore", "-e", "-d", db+"check")
		row := strings.TrimSpace(string(pg(nil, "psql", "-At", "-d", db+"check", "-c", "select id,name from uploads")))
		if row != "101|a-record" || string(read(t, filepath.Join(dest, prefix, "uploads/a-record"))) != "101" {
			t.Fatal("restored row mismatch")
		}
		pg(nil, "dropdb", db+"check")
		t.Log("verified", receipt.Scope, "db and upload restored, writes", writes)
	}
}

func TestBusyUploadPromotion(t *testing.T) {
	requireBackupLab(t)
	m, _, req := promotionFixture(t, "docker", "")
	for _, d := range []string{stageSource, stageTarget} {
		must(t, m.EnableUploads(d))
	}
	prod, err := m.recorded(stageSource)
	must(t, err)
	dir, err := m.host.uploadDir(prod, false, 65532)
	must(t, err)
	count := startUploads(t, dir)
	routes := m.router.(*testRoutes)
	routes.reloads = 0
	req = previewPromotion(t, m, req)
	before := count.Load()
	var out bytes.Buffer
	_, err = m.Promote(t.Context(), req, &out)
	must(t, err)
	writes := count.Load() - before
	receipt, err := m.VerifyBackup(strings.TrimSpace(strings.TrimPrefix(out.String(), "Production backup: ")))
	must(t, err)
	if routes.reloads != 0 || writes < 1 || receipt.Scope != prod.ID {
		t.Fatal("promotion test failed")
	}
	t.Log("verified promotion backup during", writes, "writes, no reload")
}

// Real PostgreSQL capture and socket dispatch, with Docker commands and
// Caddy simulated by the same adapters as the host promotion tests.
func queuedMigrationFixture(t *testing.T) (SiteManager, agent.Request) {
	requireBackupLab(t)
	m, _ := backupFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	t.Cleanup(srv.Close)
	d := &stageDocker{testDocker: &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}}
	m.services = func() []Check { return nil }
	m.connect = func() (candidateEngine, error) { return d, nil }
	_, err := m.Create(site.Spec{Domain: stageSource, Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	setup := func(domain, image string) {
		must(t, m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
			return planImportDB(db, &s, "app", read(t, m.host.key()))
		}))
		must(t, m.Authorize(domain, stageRepo))
		item, err := m.recorded(domain)
		must(t, err)
		pg := func(action string) {
			b, e := exec.Command("/usr/sbin/runuser", "-u", "postgres", "--", action, item.Database.Physical()).CombinedOutput()
			if e != nil {
				t.Fatal(string(b), e)
			}
		}
		pg("createdb")
		t.Cleanup(func() { pg("dropdb") })
		c, e := m.Launch(t.Context(), domain, image, 0)
		must(t, e)
		must(t, m.Activate(t.Context(), domain, c.ID, "local", 0))
	}
	setup(stageSource, sourceImage)
	base, err := m.CloneBaseline(stageSource, stageTarget, 1, "")
	must(t, err)
	must(t, m.writeSite(stageSource, func(db *inventory.Store, s site.Site) error {
		_, e := db.AllocateStaging(s, stageTarget, base.ID)
		return e
	}))
	setup(stageTarget, stageRepo+"@sha256:"+strings.Repeat("b", 64))
	a, stop := labAgent(t, m)
	commands := [][]string{{"migrate", "first-private-command"}, {"migrate", "second-private-command"}}
	for i, cmd := range commands {
		j := a.success(agent.Request{Operation: "migrate", Domain: stageTarget, ExpectedRevision: 1, MigrationID: fmt.Sprintf("change%d", i), BackupConfirmed: true, Commands: [][]string{cmd}})
		evidence, e := m.JobJournal(j.ID)
		must(t, e)
		if len(evidence.Jobs) != 1 || evidence.Jobs[0].Step != "exit-0" {
			t.Fatal(evidence)
		}
	}
	o := previewPromotion(t, m, PromotionRequest{Production: stageSource, Stage: stageTarget, Baseline: base.ID, StageRevision: 1})
	stop()
	r := queuedPromotion(o)
	r.Schema = "expand"
	r.Commands = commands
	return m, r
}

func TestQueuedMigrationPromotion(t *testing.T) {
	m, r := queuedMigrationFixture(t)
	a, _ := labAgent(t, m)
	j := a.success(r)
	evidence, e := m.JobJournal(j.ID)
	must(t, e)
	if len(evidence.Jobs) != 4 || len(evidence.Backups) != 1 || evidence.Backups[0].RequestID != j.ID {
		t.Fatal(evidence)
	}
	for i, op := range []string{"site.migrate", "site.migrate", "site.private", "site.promote"} {
		if evidence.Jobs[i].Operation != op || evidence.Jobs[i].Finished == "" {
			t.Fatal(evidence)
		}
	}
	for _, path := range []string{m.host.database(), filepath.Join(m.host.data, "queue.db")} {
		if bytes.Contains(read(t, path), []byte("private-command")) {
			t.Fatal("plaintext command persisted")
		}
	}
}
