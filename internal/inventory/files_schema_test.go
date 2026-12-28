// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"fmt"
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

var filesTables = []string{"file_sources", "release_files", "migration_files", "prepared_files", "site_folders", "file_command_sets", "access_secrets", "access_uses", "file_command_runs"}

var (
	treeA, treeB = strings.Repeat("a", 64), strings.Repeat("b", 64)
	commitA      = strings.Repeat("c", 40)
)

const (
	addReleaseFiles = "INSERT INTO release_files(job_id,files,folders,commands,origin,revision,name) VALUES(?,?,'[]','','github',?,'shop/app')"
	addPrepared     = "INSERT INTO prepared_files(id,site_id,origin,revision,name,folder,image,size,sha256,state) VALUES(?,?,'zip','','shop.zip','','x',10,'',?)"
	addFolder       = "INSERT INTO site_folders(site_id,path,kept,listed) VALUES(?,?,?,1)"
	addFileCommands = "INSERT INTO file_command_sets(site_id,number,job_id,commands,approved) VALUES(?,?,?,'{}',1)"
	addFileRun      = "INSERT INTO file_command_runs(id,job_id,site_id,folders,number,command,state) VALUES(?,?,?,?,?,'php one',?)"
	addAccess       = "INSERT INTO access_secrets(id,kind,name) VALUES(?,?,?)"
)

// fillFiles gives a site one row in each of its tables.
func fillFiles(t *testing.T, s *Store, item site.Site) string {
	t.Helper()
	r := rows{t, s}
	job := r.job(item.ID, false)
	r.must("INSERT INTO candidates(job_id,site_id,expected_revision,image) VALUES(?,?,0,'x')", job, item.ID)
	r.must(addReleaseFiles, job, treeA, commitA)
	r.must("UPDATE release_files SET key=?,contents='{}' WHERE job_id=?", treeB, job)
	r.must("INSERT INTO file_sources(site_id,repository,branch,folder) VALUES(?,'shop/app','main','')", item.ID)
	r.must(addPrepared, uuid.NewString(), item.ID, "preparing")
	r.must(addFolder, item.ID, "storage", 1)
	r.must(addFileCommands, item.ID, 1, job)
	r.must(addFileRun, uuid.NewString(), job, item.ID, treeB, 1, "planned")
	host := uuid.NewString()
	r.must(addAccess, host, "composer", host)
	r.must("INSERT INTO access_uses(site_id,access_id) VALUES(?,?)", item.ID, host)
	return job
}

func countFiles(t *testing.T, db rowReader, table, id string) (n int) {
	t.Helper()
	where := "site_id=?"
	switch table {
	case "release_files":
		where = "job_id IN (SELECT job_id FROM candidates WHERE site_id=?)"
	case "migration_files":
		where = "job_id IN (SELECT job_id FROM migrations WHERE environment_id=?)"
	}
	workerCheck(t, db.QueryRow("SELECT count(*) FROM "+table+" WHERE "+where, id).Scan(&n))
	return n
}

func TestFilesUpgrade(t *testing.T) {
	s, path, old := setupFixture(t, 32)
	key := hostKey(t, s)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	servedRelease(t, s, shop.ID, 3000)
	rows{t, s}.must(addName, shop.ID, "www.shop.test")
	rows{t, s}.must(addSet, shop.ID, 1, rows{t, s}.job(shop.ID, false))
	rows{t, s}.must(addCron, uuid.NewString(), shop.ID, "nightly")
	saveCredential(t, s, key, "ghcr.io", "a private token")
	item, err := s.Site("shop.test")
	workerCheck(t, err)
	records, err := s.BackupRecords(t.Context(), item)
	workerCheck(t, err)
	before := inventoryRows(t, s.db)
	workerCheck(t, s.UpgradeFilesSchema(t.Context(), uuid.NewString()))
	checkNodeVersion(t, s.db, 33)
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
	if len(after.tables) != len(before.tables)+len(filesTables) {
		t.Fatal("unexpected tables", len(after.tables)-len(before.tables))
	}
	for _, name := range filesTables {
		if rows, ok := after.tables[name]; !ok || len(rows) != 0 {
			t.Fatal("missing or backfilled", name)
		}
	}
	// A site from finished images reads and backs up as before.
	if got, err := s.Site("shop.test"); err != nil || !got.Equal(item) {
		t.Fatal("a site changed", err)
	}
	if got, err := s.BackupRecords(t.Context(), item); err != nil || !reflect.DeepEqual(got, records) {
		t.Fatal("the records of a backup changed", err)
	}
	workerCheck(t, s.UpgradeFilesSchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	if err := s.UpgradeRoutingSchema(t.Context(), uuid.NewString()); err == nil || !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("implicit downgrade", err)
	}
	workerCheck(t, s.Close())
	db, err := Open(path, true)
	workerCheck(t, err)
	defer db.Close()
	_, err = retirementSchema(t.Context(), inspect.Queries(db.db), 33)
	workerCheck(t, err)
	t.Run("preview", func(t *testing.T) {
		testutil.RequireInspector(t)
		_, err := PreviewRetired(t.Context(), path, old.ID)
		workerCheck(t, err)
	})
}

func TestFilesUpgradeRefusals(t *testing.T) {
	for mode, q := range map[string]string{
		"wrong layout": "ALTER TABLE private_sites ADD COLUMN experimental TEXT",
		"foreign keys": "PRAGMA foreign_keys=OFF",
		"newer":        fmt.Sprintf("PRAGMA user_version=%d", FilesSchemaVersion+1),
		"only number":  "PRAGMA user_version=33",
		"unfinished":   "UPDATE jobs SET finished_at=NULL",
		"old":          "PRAGMA user_version=31",
		"no archive":   "",
	} {
		t.Run(mode, func(t *testing.T) {
			s, _, _ := setupFixture(t, 32)
			archive := uuid.NewString()
			if mode == "no archive" {
				archive = ""
			}
			if q != "" {
				_, err := s.db.Exec(q)
				workerCheck(t, err)
			}
			before := inventoryRows(t, s.db)
			if err := s.UpgradeFilesSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
		})
	}
}

func TestFilesUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KS_TEST_FILES_MIGRATION"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), FilesSchemaVersion, uuid.NewString(), func(_ *sql.Tx, phase string) error {
			if phase == os.Getenv("KS_TEST_FILES_PHASE") {
				return syscall.Kill(os.Getpid(), syscall.SIGKILL)
			}
			return nil
		}))
		t.Fatal("missed kill")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, _ := setupFixture(t, 32)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestFilesUpgradeCrash$")
			cmd.Env = append(os.Environ(), "KS_TEST_FILES_MIGRATION="+path, "KS_TEST_FILES_PHASE="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 33)
				return
			}
			checkNodeVersion(t, db.db, 32)
			if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
				t.Fatal("partial upgrade")
			}
		})
	}
}

func TestFilesTablesRefuse(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	a := earlierSite(t, s, old.ServerID, "a.test")
	r := rows{t, s}
	job := fillFiles(t, s, a)
	id := uuid.NewString()
	r.must(addAccess, id, "github", "Shop")
	r.must(addAccess, uuid.NewString(), "composer", "shop")
	for name, err := range map[string]error{
		"a repository without a branch":     r.add("UPDATE file_sources SET branch=''"),
		"files without a digest":            r.add("UPDATE release_files SET files=''"),
		"files of no version":               r.add(addReleaseFiles, r.job(a.ID, false), treeA, commitA),
		"a list of folders without a key":   r.add("UPDATE release_files SET key='' WHERE job_id=?", job),
		"a short commit":                    r.add("UPDATE release_files SET revision='abc'"),
		"an unknown origin":                 r.add("UPDATE release_files SET origin='ftp'"),
		"ready without files":               r.add("UPDATE prepared_files SET state='ready'"),
		"files that are not ready":          r.add("UPDATE prepared_files SET files=?", treeA),
		"failed without a reason":           r.add("UPDATE prepared_files SET state='failed'"),
		"the same folder twice":             r.add(addFolder, a.ID, "storage", 1),
		"a version folder that is recorded": r.add("UPDATE site_folders SET kept=0,made_at='t'"),
		"the same list twice":               r.add(addFileCommands, a.ID, 1, job),
		"the same command twice":            r.add(addFileRun, uuid.NewString(), job, a.ID, treeB, 1, "planned"),
		"a result that never started":       r.add(addFileRun, uuid.NewString(), job, a.ID, treeB, 2, "ok"),
		"an unknown state":                  r.add(addFileRun, uuid.NewString(), job, a.ID, treeB, 2, "done"),
		"a migration that creates files":    r.add(addFileRun, uuid.NewString(), job, a.ID, treeB, 0, "planned"),
		"too much output":                   r.add("UPDATE file_command_runs SET output=?", strings.Repeat("é", 32769)),
		"a second token of one owner":       r.add(addAccess, uuid.NewString(), "github", "shop"),
		"a check of a token without a date": r.add("UPDATE access_secrets SET result='ok'"),
		"a sentence as the result":          r.add("UPDATE access_secrets SET checked_at='t',result='GitHub said no'"),
		"a use of no access secret":         r.add("INSERT INTO access_uses(site_id,access_id) VALUES(?,?)", a.ID, uuid.NewString()),
		"an access secret that is in use":   r.add("DELETE FROM access_secrets WHERE id IN (SELECT access_id FROM access_uses)"),
		"an unknown kind of access":         r.add(addAccess, uuid.NewString(), "gitlab", "shop"),
	} {
		if err == nil {
			t.Error("accepted: " + name)
		}
	}
	workerCheck(t, r.add("UPDATE prepared_files SET state='ready',files=?", treeA))
}

// A permanent removal takes every row of its own site and none of another. The
// access secrets belong to the server.
func TestFilesTablesPurge(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	other := earlierSite(t, s, old.ServerID, "other.test")
	fillFiles(t, s, old)
	fillFiles(t, s, other)
	rows{t, s}.must(addAccess, uuid.NewString(), "github", "shop")
	tx, err := s.db.Begin()
	workerCheck(t, err)
	defer tx.Rollback()
	workerCheck(t, retirePayload(t.Context(), tx, old.ID))
	for _, name := range filesTables {
		if name == "access_secrets" || name == "migration_files" {
			continue
		}
		if mine, others := countFiles(t, tx, name, old.ID), countFiles(t, tx, name, other.ID); mine != 0 || others != 1 {
			t.Errorf("%s: %d rows of the removed site, %d of the other", name, mine, others)
		}
	}
	var access int
	workerCheck(t, tx.QueryRow("SELECT count(*) FROM access_secrets").Scan(&access))
	if access != 3 {
		t.Fatal("a site took the access secrets with it")
	}
}

// On another server no saved command is approved, nothing waits, and no version
// has folders yet. The access secrets move to the new key.
func TestRestoreSuspendsFiles(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	key := hostKey(t, s)
	shop := earlierSite(t, s, old.ServerID, "shop.example.com")
	job := fillFiles(t, s, shop)
	id := uuid.NewString()
	rows{t, s}.must(addAccess, id, "github", "shop")
	tx, err := s.db.Begin()
	workerCheck(t, err)
	record, err := seal(tx, key, AccessScope(id), []byte("a GitHub token"))
	workerCheck(t, err)
	workerCheck(t, put(tx, AccessScope(id), record))
	workerCheck(t, tx.Commit())
	src, err := s.Server()
	workerCheck(t, err)
	target, next := src, vault.Generate()
	target.ID, target.Job = uuid.NewString(), uuid.NewString()
	workerCheck(t, s.Rebind(target, 1, key, next, uuid.NewString()))
	token, err := s.Secret(next, AccessScope(id))
	if err != nil || string(token) != "a GitHub token" {
		t.Fatal("lost the token", err)
	}
	var approved, waiting int
	var files, contents, folderKey string
	workerCheck(t, s.db.QueryRow("SELECT (SELECT count(*) FROM file_command_sets WHERE approved=1),(SELECT count(*) FROM prepared_files)+(SELECT count(*) FROM file_command_runs)").Scan(&approved, &waiting))
	workerCheck(t, s.db.QueryRow("SELECT files,contents,key FROM release_files WHERE job_id=?", job).Scan(&files, &contents, &folderKey))
	if approved+waiting != 0 || files != treeA || contents != "" || folderKey != "" {
		t.Fatal(approved, waiting, files, contents, folderKey)
	}
}

func TestFilesRecords(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	fillFiles(t, s, shop)
	rows{t, s}.must(addAccess, uuid.NewString(), "github", "shop")
	records, err := s.BackupRecords(t.Context(), shop)
	workerCheck(t, err)
	for _, name := range filesTables {
		local := name == "prepared_files" || name == "access_secrets" || name == "access_uses" || name == "file_command_runs" || name == "migration_files"
		if len(records[name]) == 1 == local {
			t.Error(name, len(records[name]))
		}
	}
	if row := records["release_files"][0]; row["files"] != treeA || row["name"] != "shop/app" || row["contents"] != nil || row["key"] != nil {
		t.Fatal("a backup names folders of this server", row)
	}
}
