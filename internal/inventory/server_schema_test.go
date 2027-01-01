// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
)

// serverTables with the rows that the upgrade itself writes.
var serverTables = map[string]int{"restored_from": 0, "site_checks": 0, "disk_limits": 0, "server_details": 0, "destinations": 0, "schedule_destinations": 0,
	"remote_copies": 0, "message_services": 0, "muted_events": 0, "metric_alerts": 1, "panel_address": 0}

// serverFixture has a site of every type and a backup schedule.
func serverFixture(t *testing.T) (*Store, string, site.Site) {
	t.Helper()
	s, path, old := appsFixture(t)
	workerCheck(t, s.UpgradeAppsSchema(t.Context(), uuid.NewString()))
	_, err := s.SaveBackupSchedule(old.ID, "daily", 30, "")
	workerCheck(t, err)
	return s, path, old
}

func TestServerUpgrade(t *testing.T) {
	s, path, _ := serverFixture(t)
	if ready, err := s.ServerReady(); err != nil || ready {
		t.Fatal(ready, err)
	}
	before, archive := inventoryRows(t, s.db), uuid.NewString()
	workerCheck(t, s.UpgradeServerSchema(t.Context(), archive))
	checkNodeVersion(t, s.db, 40)
	after := inventoryRows(t, s.db)
	for name, rows := range before.tables {
		got := after.tables[name]
		if name == "purge_audit" {
			got = got[:len(got)-1]
		}
		if !reflect.DeepEqual(rows, got) {
			t.Fatal(name)
		}
	}
	for key, ddl := range before.objects {
		if after.objects[key] != ddl {
			t.Fatal(key, after.objects[key])
		}
	}
	if len(after.tables) != len(before.tables)+len(serverTables) {
		t.Fatal(len(after.tables), len(before.tables))
	}
	for name, n := range serverTables {
		if rows, found := after.tables[name]; !found || len(rows) != n {
			t.Fatal(name, found, rows)
		}
	}
	workerCheck(t, s.UpgradeServerSchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	if err := s.UpgradeAppsSchema(t.Context(), archive); err == nil {
		t.Fatal("implicit downgrade")
	}
	if ready, err := s.ServerReady(); err != nil || !ready {
		t.Fatal(ready, err)
	}
	workerCheck(t, s.Close())
	db, err := Open(path, true)
	workerCheck(t, err)
	defer db.Close()
	_, err = retirementSchema(t.Context(), inspect.Queries(db.db), 40)
	workerCheck(t, err)
}

// The tables refuse what no part of Keelstead may ever write.
func TestServerSchemaRules(t *testing.T) {
	s, _, old := serverFixture(t)
	workerCheck(t, s.UpgradeServerSchema(t.Context(), uuid.NewString()))
	id, other, long := uuid.NewString(), uuid.NewString(), strings.Repeat("a", 254)
	_, err := s.db.Exec("PRAGMA foreign_keys=OFF")
	workerCheck(t, err)
	for _, c := range []struct {
		good bool
		q    string
		args []any
	}{
		{true, "INSERT INTO restored_from VALUES(?,?)", []any{id, other}},
		{false, "INSERT INTO restored_from VALUES(?,?)", []any{id, id}},
		{false, "INSERT INTO restored_from VALUES(?,'shop')", []any{id}},
		{true, "INSERT INTO site_checks VALUES(?,0)", []any{id}},
		{false, "INSERT INTO site_checks VALUES(?,2)", []any{id}},
		{false, "INSERT INTO disk_limits VALUES(?,0)", []any{id}},
		{true, "INSERT INTO destinations(id,name,kind,settings) VALUES(?,'Vault','s3','{}')", []any{id}},
		{false, "INSERT INTO destinations(id,name,kind,settings) VALUES(?,'Vault','ftp','{}')", []any{id}},
		{false, "INSERT INTO destinations(id,name,kind,settings) VALUES(?,'Vault','s3','no')", []any{id}},
		{false, "INSERT INTO destinations(id,name,kind,settings,keep_days) VALUES(?,'Vault','s3','{}',1)", []any{id}},
		{false, "INSERT INTO remote_copies(destination_id,backup_id,size,state) VALUES(?,?,1,'gone')", []any{id, other}},
		{false, "INSERT INTO message_services(kind,service,settings) VALUES('sms','x','{}')", nil},
		{false, "INSERT INTO muted_events VALUES('Site down')", nil},
		{true, "INSERT INTO metric_alerts(id,metric,threshold,email,slack) VALUES(?,'load',200.5,1,0)", []any{id}},
		{false, "INSERT INTO metric_alerts(id,metric,threshold,email,slack) VALUES(?,'cpu',101,1,0)", []any{id}},
		{false, "INSERT INTO metric_alerts(id,metric,threshold,email,slack) VALUES(?,'cpu',0,1,0)", []any{id}},
		{true, "INSERT INTO panel_address(singleton,domain) VALUES(1,'panel.example.com')", nil},
		{false, "INSERT INTO panel_address(singleton,domain) VALUES(1,'panel.example.com {')", nil},
		{false, "INSERT INTO panel_address(singleton,domain) VALUES(1,?)", []any{long}},
		{false, "INSERT INTO panel_address(singleton,domain) VALUES(2,'panel.example.com')", nil},
	} {
		tx, err := s.db.Begin()
		workerCheck(t, err)
		if _, err = tx.Exec(c.q, c.args...); (err == nil) != c.good || err != nil && !strings.Contains(err.Error(), "CHECK") {
			t.Error(c.q, err)
		}
		workerCheck(t, tx.Rollback())
	}
	_, err = s.db.Exec("PRAGMA foreign_keys=ON")
	workerCheck(t, err)

	// A name is used once, whatever its case. A destination in use cannot go, and
	// a schedule that goes lets it free.
	_, err = s.db.Exec("INSERT INTO destinations(id,name,kind,settings) VALUES(?,'Vault','s3','{}')", id)
	workerCheck(t, err)
	if _, err = s.db.Exec("INSERT INTO destinations(id,name,kind,settings) VALUES(?,'vAULT','s3','{}')", other); err == nil {
		t.Error("two destinations with one name")
	}
	plan, err := s.BackupSchedule(old.ID)
	workerCheck(t, err)
	_, err = s.db.Exec("INSERT INTO schedule_destinations VALUES(?,?)", plan.ID, id)
	workerCheck(t, err)
	if _, err = s.db.Exec("DELETE FROM destinations"); err == nil {
		t.Error("a destination in use was removed")
	}
	workerCheck(t, s.RemoveBackupSchedule(old.ID))
	_, err = s.db.Exec("DELETE FROM destinations")
	workerCheck(t, err)
}

func TestServerUpgradeRefusals(t *testing.T) {
	for mode, q := range map[string]string{
		"wrong layout": "ALTER TABLE image_sites ADD COLUMN experimental TEXT",
		"foreign keys": "PRAGMA foreign_keys=OFF; INSERT INTO proxy_sites VALUES('missing'); PRAGMA foreign_keys=ON",
		"newer":        "PRAGMA user_version=41",
		"only number":  "PRAGMA user_version=40",
		"unfinished":   "UPDATE jobs SET finished_at=NULL",
		"old":          "PRAGMA user_version=38",
		"no archive":   "",
	} {
		t.Run(mode, func(t *testing.T) {
			s, _, _ := setupFixture(t, 39)
			archive := uuid.NewString()
			if q == "" {
				archive = ""
			} else {
				_, err := s.db.Exec(q)
				workerCheck(t, err)
			}
			before := inventoryRows(t, s.db)
			if err := s.UpgradeServerSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
		})
	}
}

func TestServerUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KEELSTEAD_TEST_SERVER_DB"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), ServerSchemaVersion, uuid.NewString(), func(_ *sql.Tx, phase string) error {
			if phase == os.Getenv("KEELSTEAD_TEST_KILL") {
				return killSelf()
			}
			return nil
		}))
		t.Fatal("not killed")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, _ := serverFixture(t)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestServerUpgradeCrash$")
			cmd.Env = append(os.Environ(), "KEELSTEAD_TEST_SERVER_DB="+path, "KEELSTEAD_TEST_KILL="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 40)
				return
			}
			checkNodeVersion(t, db.db, 39)
			if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
				t.Fatal("partial upgrade")
			}
			workerCheck(t, db.UpgradeServerSchema(t.Context(), uuid.NewString()))
			checkNodeVersion(t, db.db, 40)
		})
	}
}
