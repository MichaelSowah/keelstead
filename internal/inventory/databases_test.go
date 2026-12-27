// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"os"
	"os/exec"
	"reflect"
	"syscall"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/testutil"
)

var databaseTables = []string{"further_databases", "database_names", "database_accounts", "visible_settings"}

// The upgrade only adds empty tables. A database that existed before keeps its
// row, and with it the generated names and both passwords.
func TestDatabasesUpgrade(t *testing.T) {
	s, path, old := setupFixture(t, 29)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	key := hostKey(t, s)
	d, err := s.PlanDatabase(shop, "shop", key)
	workerCheck(t, err)
	shop.Database = d
	workerCheck(t, s.FinishDatabase(shop))
	before := inventoryRows(t, s.db)
	archive := uuid.NewString()
	workerCheck(t, s.UpgradeDatabasesSchema(t.Context(), archive))
	checkNodeVersion(t, s.db, 30)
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
	if len(after.tables) != len(before.tables)+len(databaseTables) {
		t.Fatal("unexpected tables", len(after.tables)-len(before.tables))
	}
	for _, name := range databaseTables {
		if rows, ok := after.tables[name]; !ok || len(rows) != 0 {
			t.Fatal("missing or backfilled", name)
		}
	}
	workerCheck(t, s.UpgradeDatabasesSchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	if err = s.UpgradeSetupSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("implicit downgrade", err)
	}
	got, err := s.Site("shop.test")
	workerCheck(t, err)
	if got.Database.Physical() != d.Physical() || got.Database.Role(false) != d.Role(false) || got.Database.Role(true) != d.Role(true) {
		t.Fatal("names changed", got.Database)
	}
	workerCheck(t, s.Close())
	db, err := Open(path, true)
	workerCheck(t, err)
	defer db.Close()
	_, err = retirementSchema(t.Context(), inspect.Queries(db.db), 30)
	workerCheck(t, err)
	t.Run("preview", func(t *testing.T) {
		testutil.RequireInspector(t)
		_, err := PreviewRetired(t.Context(), path, old.ID)
		workerCheck(t, err)
	})
}

func TestDatabasesUpgradeRefusals(t *testing.T) {
	for mode, q := range map[string]string{
		"wrong layout": "ALTER TABLE private_sites ADD COLUMN experimental TEXT",
		"foreign keys": "PRAGMA foreign_keys=OFF",
		"newer":        "PRAGMA user_version=32",
		"unfinished":   "UPDATE jobs SET finished_at=NULL",
		"old":          "",
		"no archive":   "",
	} {
		t.Run(mode, func(t *testing.T) {
			version, archive := 29, uuid.NewString()
			if mode == "old" {
				version = 28
			}
			if mode == "no archive" {
				archive = ""
			}
			s, _, _ := setupFixture(t, version)
			if q != "" {
				_, err := s.db.Exec(q)
				workerCheck(t, err)
			}
			before := inventoryRows(t, s.db)
			if err := s.UpgradeDatabasesSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
		})
	}
	s, path, _ := setupFixture(t, 29)
	_, err := s.db.Exec("PRAGMA user_version=30")
	workerCheck(t, err)
	workerCheck(t, s.Close())
	if db, err := Open(path, false); err == nil {
		db.Close()
		t.Fatal("trusted the version number")
	}
}

func TestDatabasesUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KS_TEST_DATABASES_MIGRATION"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), DatabasesSchemaVersion, uuid.NewString(), func(_ *sql.Tx, phase string) error {
			if phase == os.Getenv("KS_TEST_DATABASES_PHASE") {
				return syscall.Kill(os.Getpid(), syscall.SIGKILL)
			}
			return nil
		}))
		t.Fatal("missed kill")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, _ := setupFixture(t, 29)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestDatabasesUpgradeCrash$")
			cmd.Env = append(os.Environ(), "KS_TEST_DATABASES_MIGRATION="+path, "KS_TEST_DATABASES_PHASE="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 30)
				return
			}
			checkNodeVersion(t, db.db, 29)
			if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
				t.Fatal("partial upgrade")
			}
		})
	}
}

// The tables themselves keep names unique on the whole server, so that no
// path through the code can hand one login to two databases.
func TestDatabaseTablesRefuse(t *testing.T) {
	s, _, old := setupFixture(t, 30)
	a, b := approvedSite(t, s, old.ServerID, "a.test"), approvedSite(t, s, old.ServerID, "b.test")
	job := func(target string) string {
		id := uuid.NewString()
		_, err := s.db.Exec("INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'database.create',?,'complete',CURRENT_TIMESTAMP)", id, target)
		workerCheck(t, err)
		return id
	}
	one, two := job(a.ID), job(b.ID)
	add := func(query string, args ...any) error {
		_, err := s.db.Exec(query, args...)
		return err
	}
	const further = "INSERT INTO further_databases(id,site_id,name,config) VALUES(?,?,?,1)"
	const names = "INSERT INTO database_names(database_id,site_id,engine,name) VALUES(?,?,?,?)"
	const accounts = "INSERT INTO database_accounts(name,database_id,site_id,job_id,role) VALUES(?,?,?,?,?)"
	workerCheck(t, add(further, one, a.ID, "analytics"))
	workerCheck(t, add(further, two, b.ID, "analytics")) // Its variables belong to one site.
	workerCheck(t, add(names, one, a.ID, "postgresql", "analytics"))
	workerCheck(t, add(accounts, "analytics_owner", one, a.ID, one, "owner"))
	workerCheck(t, add(accounts, "analytics_app", one, a.ID, one, "application"))
	workerCheck(t, add(accounts, "anna", one, a.ID, one, "read"))
	workerCheck(t, add(accounts, "ben", one, a.ID, one, "read"))
	for name, err := range map[string]error{
		"same database twice on a site": add(further, job(a.ID), a.ID, "analytics"),
		"same name on another site":     add(names, two, b.ID, "postgresql", "analytics"),
		"unknown engine":                add(names, two, b.ID, "sqlite", "other"),
		"same login on another site":    add(accounts, "anna", two, b.ID, two, "write"),
		"an owner's name for a user":    add(accounts, "analytics_owner", two, b.ID, two, "read"),
		"two owners":                    add(accounts, "second_owner", one, a.ID, one, "owner"),
		"two applications":              add(accounts, "second_app", one, a.ID, one, "application"),
		"unknown permission":            add(accounts, "carl", one, a.ID, one, "superuser"),
		"no job":                        add(accounts, "carl", one, a.ID, uuid.NewString(), "read"),
		"visible without a value":       add("INSERT INTO visible_settings(site_id,name,revision) VALUES(?,'APP_NAME',1)", a.ID),
	} {
		if err == nil {
			t.Error("accepted: " + name)
		}
	}
}

// A permanent removal takes every row of its own site and none of another.
func TestDatabaseTablesPurge(t *testing.T) {
	s, _, old := setupFixture(t, 30)
	other := approvedSite(t, s, old.ServerID, "other.test")
	fill := func(id, prefix string) {
		job := uuid.NewString()
		for _, q := range []struct {
			query string
			args  []any
		}{
			{"INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'database.create',?,'complete',CURRENT_TIMESTAMP)", []any{job, id}},
			{"INSERT INTO further_databases(id,site_id,name,config) VALUES(?,?,'more',1)", []any{job, id}},
			{"INSERT INTO database_names(database_id,site_id,engine,name) VALUES(?,?,'postgresql',?)", []any{job, id, prefix}},
			{"INSERT INTO database_accounts(name,database_id,site_id,job_id,role) VALUES(?,?,?,?,'owner')", []any{prefix + "_owner", job, id, job}},
			{"INSERT INTO settings(site_id,revision,name,secret,removed) VALUES(?,99,'APP_NAME',0,0)", []any{id}},
			{"INSERT INTO visible_settings(site_id,name,revision) VALUES(?,'APP_NAME',99)", []any{id}},
		} {
			_, err := s.db.Exec(q.query, q.args...)
			workerCheck(t, err)
		}
	}
	fill(old.ID, "gone")
	fill(other.ID, "kept")
	tx, err := s.db.Begin()
	workerCheck(t, err)
	defer tx.Rollback()
	workerCheck(t, retirePayload(t.Context(), tx, old.ID))
	for _, name := range databaseTables {
		var mine, others int
		workerCheck(t, tx.QueryRow("SELECT count(*) FILTER (WHERE site_id=?1), count(*) FILTER (WHERE site_id=?2) FROM "+name, old.ID, other.ID).Scan(&mine, &others))
		if mine != 0 || others != 1 {
			t.Errorf("%s: %d rows of the removed site, %d of the other", name, mine, others)
		}
	}
}
