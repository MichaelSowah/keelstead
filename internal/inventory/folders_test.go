// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
	"github.com/keelstead/keelstead/internal/vault"
)

func folderFixture(t *testing.T, version int) (*Store, string, site.Site) {
	t.Helper()
	s, path, old := retiredFixture(t, 26)
	workerCheck(t, s.UpgradePurgeSchema(t.Context(), uuid.NewString()))
	if version == FolderSchemaVersion {
		workerCheck(t, s.UpgradeFolderSchema(t.Context(), uuid.NewString()))
	}
	return s, path, old
}

func TestFolderUpgrade(t *testing.T) {
	s, path, old := folderFixture(t, 27)
	_, err := s.Register(old.ServerID, site.Spec{Type: "node", Domain: "node.test", Health: "/", Port: 8080})
	workerCheck(t, err)
	before := inventoryRows(t, s.db)
	archive := uuid.NewString()
	workerCheck(t, s.UpgradeFolderSchema(t.Context(), archive))
	checkNodeVersion(t, s.db, 28)
	after := inventoryRows(t, s.db)
	for name, rows := range before.tables {
		if name == "purge_audit" {
			if n := len(after.tables[name]); n != len(rows)+1 || !reflect.DeepEqual(rows, after.tables[name][:n-1]) {
				t.Fatal("audit history changed")
			}
			continue
		}
		if !reflect.DeepEqual(rows, after.tables[name]) {
			t.Fatal(name)
		}
	}
	for key, ddl := range before.objects {
		if after.objects[key] != ddl {
			t.Fatal(key)
		}
	}
	// Existing releases and migrations keep today's behavior without a row.
	if len(after.tables) != len(before.tables)+2 || len(after.tables["release_folders"]) != 0 || len(after.tables["migration_folders"]) != 0 {
		t.Fatal("unexpected tables or backfilled rows")
	}
	workerCheck(t, s.UpgradeFolderSchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	if err = s.UpgradePurgeSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("implicit downgrade", err)
	}
	workerCheck(t, s.Close())
	db, err := Open(path, true)
	workerCheck(t, err)
	defer db.Close()
	_, err = retirementSchema(t.Context(), inspect.Queries(db.db), 28)
	workerCheck(t, err)
	t.Run("preview and audit", func(t *testing.T) {
		testutil.RequireInspector(t)
		if _, err := PreviewRetired(t.Context(), path, old.ID); err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		workerCheck(t, ExportPurgeAudit(t.Context(), path, &b))
		if !strings.Contains(b.String(), archive) {
			t.Fatal(b.String())
		}
	})
}

func TestFolderUpgradeRefusals(t *testing.T) {
	for mode, q := range map[string]string{
		"wrong layout": "ALTER TABLE worker_groups ADD COLUMN experimental TEXT",
		"foreign keys": "PRAGMA foreign_keys=OFF",
		"newer":        "PRAGMA user_version=30",
		"unfinished":   "UPDATE jobs SET finished_at=NULL",
		"old":          "",
		"no archive":   "",
	} {
		t.Run(mode, func(t *testing.T) {
			var s *Store
			archive := uuid.NewString()
			switch mode {
			case "old":
				s, _, _ = retiredFixture(t, 26)
			default:
				s, _, _ = folderFixture(t, 27)
			}
			if mode == "no archive" {
				archive = ""
			}
			if q != "" {
				_, err := s.db.Exec(q)
				workerCheck(t, err)
			}
			before := inventoryRows(t, s.db)
			if err := s.UpgradeFolderSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
		})
	}
	// A database is not schema 28 because its version says so.
	s, path, _ := folderFixture(t, 27)
	_, err := s.db.Exec("PRAGMA user_version=28")
	workerCheck(t, err)
	workerCheck(t, s.Close())
	if db, err := Open(path, false); err == nil {
		db.Close()
		t.Fatal("trusted the version number")
	}
}

func TestFolderUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KS_TEST_FOLDER_MIGRATION"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), FolderSchemaVersion, uuid.NewString(), func(_ *sql.Tx, phase string) error {
			if phase == os.Getenv("KS_TEST_FOLDER_PHASE") {
				return syscall.Kill(os.Getpid(), syscall.SIGKILL)
			}
			return nil
		}))
		t.Fatal("missed kill")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, _ := folderFixture(t, 27)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestFolderUpgradeCrash$")
			cmd.Env = append(os.Environ(), "KS_TEST_FOLDER_MIGRATION="+path, "KS_TEST_FOLDER_PHASE="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 28)
				return
			}
			checkNodeVersion(t, db.db, 27)
			if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
				t.Fatal("partial upgrade")
			}
		})
	}
}

func TestReleaseFolderRecord(t *testing.T) {
	for _, version := range []int{27, 28} {
		s, _, old := folderFixture(t, version)
		item, err := s.Register(old.ServerID, site.Spec{Type: "static", Domain: "files.test", Health: "/"})
		workerCheck(t, err)
		bundle := site.Candidate{Digest: strings.Repeat("a", 64), IndexHash: strings.Repeat("b", 64)}
		chosen := bundle
		chosen.Folder = "dist/en"
		before := inventoryRows(t, s.db)
		if version == 27 {
			if _, err = s.StageArtifact(item, chosen); !errors.Is(err, site.FolderUpgrade) || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
			c, err := s.StageArtifact(item, bundle)
			workerCheck(t, err)
			if c.Folder != "" {
				t.Fatal(c)
			}
			continue
		}
		for _, bad := range []site.Candidate{{Folder: "/public"}, {Folder: ".."}, {Files: strings.Repeat("c", 64)}} {
			bad.Digest, bad.IndexHash = bundle.Digest, bundle.IndexHash
			if _, err = s.StageArtifact(item, bad); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(bad, err)
			}
		}
		c, err := s.StageArtifact(item, chosen)
		workerCheck(t, err)
		item, err = s.Site(item.Domain)
		workerCheck(t, err)
		if item.Candidate.ID != c.ID || item.Candidate.Folder != "dist/en" || item.Candidate.Files != "" {
			t.Fatal(item.Candidate)
		}
		// The same digest is only the same release with the same folder.
		rows := inventoryRows(t, s.db)
		again, err := s.StageArtifact(item, chosen)
		workerCheck(t, err)
		if again.ID != c.ID {
			t.Fatal("identical request replaced the candidate")
		}
		for _, other := range []string{"", ".", "dist"} {
			bundle.Folder = other
			_, err = s.StageArtifact(item, bundle)
			if err == nil || !strings.Contains(err.Error(), c.ID) || !strings.Contains(err.Error(), "dist/en") {
				t.Fatal(other, err)
			}
		}
		if !reflect.DeepEqual(rows, inventoryRows(t, s.db)) {
			t.Fatal("refusal changed the waiting candidate")
		}
		// Never fall back to the whole bundle on a damaged record.
		_, err = s.db.Exec("UPDATE release_folders SET folder='../etc'")
		workerCheck(t, err)
		if _, err = s.Site(item.Domain); err == nil {
			t.Fatal("accepted a damaged folder")
		}
	}
}

func TestProxyFilesIdentity(t *testing.T) {
	s, _, old := folderFixture(t, 28)
	item, err := s.Register(old.ServerID, site.Spec{Type: "proxy", Domain: "proxy.test", Health: "/"})
	workerCheck(t, err)
	o := site.Origin{URL: "http://127.0.0.1:15000", Address: "127.0.0.1:15000"}
	workerCheck(t, s.ApproveOrigin(item, o))
	c := site.Candidate{Origin: o, Digest: o.Digest("/"), Files: strings.Repeat("c", 64), Folder: "web"}
	first, err := s.StageArtifact(item, c)
	workerCheck(t, err)
	item, err = s.Site(item.Domain)
	workerCheck(t, err)
	if item.Candidate.Files != c.Files || item.Candidate.Folder != "web" {
		t.Fatal(item.Candidate)
	}
	again, err := s.StageArtifact(item, c)
	workerCheck(t, err)
	if again.ID != first.ID {
		t.Fatal("identical request replaced the candidate")
	}
	for _, next := range []string{strings.Repeat("d", 64), ""} {
		c.Files = next
		if next == "" {
			c.Folder = ""
		}
		if _, err = s.StageArtifact(item, c); err == nil || !strings.Contains(err.Error(), first.ID) {
			t.Fatal(err)
		}
	}
	// A folder without files has no meaning for a proxy.
	workerCheck(t, s.DiscardArtifact(item))
	item, err = s.Site(item.Domain)
	workerCheck(t, err)
	c.Folder = "web"
	if _, err = s.StageArtifact(item, c); err == nil {
		t.Fatal("accepted a proxy folder without files")
	}
}

// Permanent removal accounts for and deletes both new tables.
func TestPurgeFolderRows(t *testing.T) {
	testutil.RequireInspector(t)
	ctx := t.Context()
	s, path, old := folderFixture(t, 28)
	kept, err := s.Register(old.ServerID, site.Spec{Type: "static", Domain: "kept.test", Health: "/"})
	workerCheck(t, err)
	_, err = s.StageArtifact(kept, site.Candidate{Digest: strings.Repeat("a", 64), IndexHash: strings.Repeat("b", 64), Folder: "dist"})
	workerCheck(t, err)
	database, migration, release := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, q := range [][]any{
		{"INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'database.create',?,'complete',CURRENT_TIMESTAMP)", database, old.ID},
		{"INSERT INTO databases(id,site_id,name,config) VALUES(?,?,?,0)", database, old.ID, "app"},
		{"INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.migrate',?,'exit-0',CURRENT_TIMESTAMP)", migration, old.ID},
		{"INSERT INTO migrations(job_id,environment_id,database_id,name,image,config,fingerprint) VALUES(?,?,?,'one','example.com/a@sha256:" + strings.Repeat("c", 64) + "',0,zeroblob(32))", migration, old.ID, database},
		{"INSERT INTO migration_folders VALUES(?,'web')", migration},
		{"INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.candidate',?,'discarded',CURRENT_TIMESTAMP)", release, old.ID},
		{"INSERT INTO candidates(job_id,site_id,expected_revision,image) VALUES(?,?,0,'example.com/a@sha256:" + strings.Repeat("c", 64) + "')", release, old.ID},
		{"INSERT INTO release_folders VALUES(?,'web','')", release},
	} {
		_, err := s.db.Exec(q[0].(string), q[1:]...)
		workerCheck(t, err)
	}
	preview, err := PreviewRetired(ctx, path, old.ID)
	workerCheck(t, err)
	if got := strings.Join(preview.Payload, " "); !strings.Contains(got, "release_folders=1") || !strings.Contains(got, "migration_folders=1") {
		t.Fatal(got)
	}
	p, err := s.PurgeStatus(ctx, old.ID)
	workerCheck(t, err)
	hash, err := s.PurgeDigest(ctx, old.ID)
	workerCheck(t, err)
	p.ID, p.Waived, p.Count = uuid.NewString(), true, 1
	p.Steps = []PurgeStep{{"inventory", hash}}
	workerCheck(t, s.StartPurge(ctx, &p, strings.Repeat("f", 64)))
	// A changed folder is a changed target.
	_, err = s.db.Exec("UPDATE release_folders SET folder='other' WHERE job_id=?", release)
	workerCheck(t, err)
	if changed, err := s.PurgeDigest(ctx, old.ID); err != nil || changed == hash {
		t.Fatal("folder missing from the approved payload", err)
	}
	_, err = s.db.Exec("UPDATE release_folders SET folder='web' WHERE job_id=?", release)
	workerCheck(t, err)
	workerCheck(t, s.PurgeProgress(ctx, &p, "started"))
	workerCheck(t, s.PurgeProgress(ctx, &p, "verified"))
	rows := inventoryRows(t, s.db)
	if len(rows.tables["migration_folders"]) != 0 || len(rows.tables["release_folders"]) != 1 {
		t.Fatal("wrong rows removed")
	}
	checkNodeVersion(t, s.db, 28)
}

// Settings and database credentials need the host key check on record.
func hostKey(t *testing.T, s *Store) []byte {
	t.Helper()
	key := vault.Generate()
	h, err := s.Server()
	workerCheck(t, err)
	r, err := vault.SealVersion(key, Proof(h.ID), []byte(h.ID), vault.Version)
	workerCheck(t, err)
	tx, err := s.db.Begin()
	workerCheck(t, err)
	defer tx.Rollback()
	workerCheck(t, put(tx, Proof(h.ID), r))
	workerCheck(t, tx.Commit())
	return key
}

func TestMigrationFolder(t *testing.T) {
	var key []byte
	const repo = "ghcr.io/example/app"
	image := repo + "@sha256:" + strings.Repeat("b", 64)
	args := []string{"app", "migrate"}
	setup := func(t *testing.T, version int, kind string) (*Store, site.Site, site.Site) {
		s, _, old := folderFixture(t, version)
		key = hostKey(t, s)
		ready := func(item site.Site, err error) site.Site {
			t.Helper()
			workerCheck(t, err)
			workerCheck(t, s.Authorize(item, repo))
			item.Database, err = s.PlanDatabase(item, "app", key)
			workerCheck(t, err)
			workerCheck(t, s.FinishDatabase(item))
			item, err = s.Site(item.Domain)
			workerCheck(t, err)
			item.Active = site.Candidate{Image: image, Config: item.Config}
			return item
		}
		prod := ready(s.Register(old.ServerID, site.Spec{Type: kind, Domain: "live.test", Health: "/", Port: 8080}))
		return s, prod, ready(s.RegisterStaging(prod, "stage.test"))
	}
	t.Run("identity", func(t *testing.T) {
		s, prod, stage := setup(t, 28, "node")
		stage.Active.Folder = "a"
		begin := func(item site.Site, folder string) (string, error) {
			return s.BeginMigration(item, "one", site.Candidate{Image: image, Folder: folder}, item.Config, key, args, false)
		}
		if _, err := begin(stage, "../a"); err == nil {
			t.Fatal("accepted an invalid folder")
		}
		job, err := begin(stage, "a")
		workerCheck(t, err)
		workerCheck(t, s.FinishCommand(job, 0))
		if again, err := begin(stage, "a"); !errors.Is(err, ErrApplied) || again != job {
			t.Fatal(again, err)
		}
		for _, folder := range []string{"", "b", "."} {
			if _, err = begin(stage, folder); err == nil || errors.Is(err, ErrApplied) {
				t.Fatal("reused the ID in another folder", folder, err)
			}
		}
		p, err := s.ReconcileMigrations(prod, stage)
		workerCheck(t, err)
		if len(p.Pending) != 1 || p.Pending[0].Folder != "a" {
			t.Fatal(p.Pending)
		}
		// Staging moved on without testing the migration there.
		moved := stage
		moved.Active.Folder = "b"
		if _, err = s.ReconcileMigrations(prod, moved); err == nil || !strings.Contains(err.Error(), "in a") || !strings.Contains(err.Error(), "in b") {
			t.Fatal(err)
		}
		// The same command applied elsewhere is not the same migration.
		other, err := begin(prod, "b")
		workerCheck(t, err)
		workerCheck(t, s.FinishCommand(other, 0))
		if _, err = s.ReconcileMigrations(prod, stage); err == nil || !strings.Contains(err.Error(), "conflicting") {
			t.Fatal(err)
		}
	})
	t.Run("document root", func(t *testing.T) {
		s, prod, stage := setup(t, 28, "php")
		job, err := s.BeginMigration(stage, "one", site.Candidate{Image: image}, stage.Config, key, args, false)
		workerCheck(t, err)
		workerCheck(t, s.FinishCommand(job, 0))
		stage.Active.Folder = "public"
		if p, err := s.ReconcileMigrations(prod, stage); err != nil || len(p.Pending) != 1 {
			t.Fatal("a PHP document root changed the migration", err)
		}
		if _, err = s.BeginMigration(stage, "two", site.Candidate{Image: image, Folder: "public"}, stage.Config, key, args, false); err == nil {
			t.Fatal("PHP migration left the application folder")
		}
	})
	t.Run("copies", func(t *testing.T) {
		s, prod, stage := setup(t, 28, "node")
		for _, name := range []string{"one", "two"} {
			job, err := s.BeginMigration(prod, name, site.Candidate{Image: image, Folder: map[string]string{"one": "a"}[name]}, prod.Config, key, args, false)
			workerCheck(t, err)
			workerCheck(t, s.FinishCommand(job, 0))
		}
		workerCheck(t, s.CopyHistory(prod, stage))
		history, err := s.Migrations(stage.ID)
		workerCheck(t, err)
		if len(history) != 2 || history[1].Folder != "a" || history[0].Folder != "" {
			t.Fatal(history)
		}
		records, err := s.BackupRecords(t.Context(), prod)
		workerCheck(t, err)
		if rows := records["migration_folders"]; len(rows) != 1 || rows[0]["folder"] != "a" {
			t.Fatal(rows)
		}
	})
	t.Run("27", func(t *testing.T) {
		s, prod, stage := setup(t, 27, "node")
		if _, err := s.BeginMigration(stage, "one", site.Candidate{Image: image, Folder: "a"}, stage.Config, key, args, false); !errors.Is(err, site.FolderUpgrade) {
			t.Fatal(err)
		}
		job, err := s.BeginMigration(stage, "one", site.Candidate{Image: image}, stage.Config, key, args, false)
		workerCheck(t, err)
		workerCheck(t, s.FinishCommand(job, 0))
		if p, err := s.ReconcileMigrations(prod, stage); err != nil || len(p.Pending) != 1 {
			t.Fatal(err)
		}
		if records, err := s.BackupRecords(t.Context(), stage); err != nil || records["migration_folders"] != nil {
			t.Fatal(err)
		}
	})
}

func TestFolderSettingConflict(t *testing.T) {
	s, _, old := folderFixture(t, 28)
	key := hostKey(t, s)
	php, err := s.Register(old.ServerID, site.Spec{Type: "php", Domain: "php.test", Health: "/", Port: 8080})
	workerCheck(t, err)
	root := map[string]site.Setting{"SERVER_ROOT": {Value: "/app/private-value", Secret: true}}
	served := php
	served.Active.Folder = "public"
	if _, err = s.ChangeSettings(served, key, root); !errors.Is(err, site.FolderSetting) {
		t.Fatal(err)
	}
	// The standard server configuration inserts these too.
	for _, name := range []string{"SERVER_NAME", "FRANKENPHP_CONFIG", "CADDY_GLOBAL_OPTIONS", "CADDY_EXTRA_CONFIG", "CADDY_SERVER_EXTRA_DIRECTIVES", "MERCURE_TRUSTED_ISSUERS", "MERCURE_EXTRA_DIRECTIVES"} {
		value := map[string]site.Setting{name: {Value: "root /app"}}
		if _, err = s.ChangeSettings(served, key, value); !errors.Is(err, site.FolderSetting) {
			t.Fatal(name, err)
		}
		_, err = s.ChangeSettings(php, key, value)
		workerCheck(t, err)
		changed, err := s.Site(php.Domain)
		workerCheck(t, err)
		if err = s.CheckFolder(changed, site.Candidate{Folder: "public"}); !errors.Is(err, site.FolderSetting) {
			t.Fatal(name, err)
		}
		_, err = s.ChangeSettings(changed, key, map[string]site.Setting{name: {Unset: true}})
		workerCheck(t, err)
		php, err = s.Site(php.Domain)
		workerCheck(t, err)
	}
	served = php
	served.Active.Folder = "public"
	_, err = s.ChangeSettings(served, key, map[string]site.Setting{"MERCURE_URL": {Value: "https://example.com"}})
	workerCheck(t, err)
	php, err = s.Site(php.Domain)
	workerCheck(t, err)
	_, err = s.ChangeSettings(php, key, root)
	workerCheck(t, err)
	php, err = s.Site(php.Domain)
	workerCheck(t, err)
	if err = s.CheckFolder(php, site.Candidate{Folder: "public"}); !errors.Is(err, site.FolderSetting) || strings.Contains(err.Error(), "private-value") {
		t.Fatal(err)
	}
	workerCheck(t, s.CheckFolder(php, site.Candidate{}))
	// Removing the setting always works.
	served = php
	served.Active.Folder = "public"
	_, err = s.ChangeSettings(served, key, map[string]site.Setting{"SERVER_ROOT": {Unset: true}})
	workerCheck(t, err)
	// The name means nothing special to other types.
	node, err := s.Register(old.ServerID, site.Spec{Type: "node", Domain: "node.test", Health: "/", Port: 8080})
	workerCheck(t, err)
	node.Active.Folder = "web"
	_, err = s.ChangeSettings(node, key, root)
	workerCheck(t, err)
}

func TestAmbiguousFolder(t *testing.T) {
	s, _, old := folderFixture(t, 28)
	item, err := s.Register(old.ServerID, site.Spec{Type: "static", Domain: "files.test", Health: "/"})
	workerCheck(t, err)
	want := func(expected bool) {
		t.Helper()
		if got, err := s.UsesFolder(item); err != nil || got != expected {
			t.Fatal(got, err)
		}
	}
	want(false)
	c, err := s.StageArtifact(item, site.Candidate{Digest: strings.Repeat("a", 64), IndexHash: strings.Repeat("b", 64), Folder: "web"})
	workerCheck(t, err)
	item, err = s.Site(item.Domain)
	workerCheck(t, err)
	want(true) // Never activated, but open.
	workerCheck(t, s.DiscardArtifact(item))
	item, err = s.Site(item.Domain)
	workerCheck(t, err)
	want(false)
	// A retained release counts after the site moved back to the default.
	route := uuid.NewString()
	_, err = s.db.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?,'site.activate',?,'complete')", route, item.ID)
	workerCheck(t, err)
	_, err = s.db.Exec("INSERT INTO route_changes(job_id,site_id,candidate_id,revision,mode,committed) VALUES(?,?,?,1,'local',1)", route, item.ID, c.ID)
	workerCheck(t, err)
	want(true)
	s, _, old = folderFixture(t, 27)
	item = old
	want(false)
}
