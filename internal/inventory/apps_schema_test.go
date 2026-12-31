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

var appsTables = []string{"wordpress", "release_wordpress", "image_sites", "release_image", "proxy_sites", "release_proxy", "site_news"}

// appsFixture has a site of every type that schema 38 knows.
func appsFixture(t *testing.T) (*Store, string, site.Site) {
	t.Helper()
	s, path, old := typesFixture(t)
	workerCheck(t, s.UpgradeTypesSchema(t.Context(), uuid.NewString()))
	_, err := s.Register(old.ServerID, pythonSpec("python.test"))
	workerCheck(t, err)
	return s, path, old
}

func TestAppsUpgrade(t *testing.T) {
	s, path, old := appsFixture(t)
	// A setup that somebody can still continue keeps its place.
	change := uuid.NewString()
	_, err := s.db.Exec(`INSERT INTO planned_changes(id,site_id,kind,image,options,plan_sha256,finished_at) VALUES(?,?,'setup','','{}',?,CURRENT_TIMESTAMP)`, change, old.ID, strings.Repeat("a", 64))
	workerCheck(t, err)
	for i, stage := range []string{"register", "database", "check"} {
		_, err = s.db.Exec("INSERT INTO planned_stages VALUES(?,?,?,?,?)", change, i, stage, []string{"done", "failed", "planned"}[i], change)
		workerCheck(t, err)
	}
	sites, err := s.Sites()
	workerCheck(t, err)
	if ready, err := s.AppsReady(); err != nil || ready {
		t.Fatal(ready, err)
	}
	before, archive := inventoryRows(t, s.db), uuid.NewString()
	workerCheck(t, s.UpgradeAppsSchema(t.Context(), archive))
	checkNodeVersion(t, s.db, 39)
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
		if after.objects[key] != ddl && !strings.HasSuffix(key, "planned_stages") {
			t.Fatal(key, after.objects[key])
		}
	}
	if len(after.tables) != len(before.tables)+len(appsTables) {
		t.Fatal(len(after.tables), len(before.tables))
	}
	for _, name := range appsTables {
		if rows, found := after.tables[name]; !found || len(rows) != 0 {
			t.Fatal(name, found, rows)
		}
	}
	workerCheck(t, s.UpgradeAppsSchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	if err = s.UpgradeTypesSchema(t.Context(), archive); err == nil {
		t.Fatal("implicit downgrade")
	}
	if got, e := s.Sites(); e != nil || !reflect.DeepEqual(sites, got) {
		t.Fatal("a site changed", e)
	}
	if ready, err := s.AppsReady(); err != nil || !ready {
		t.Fatal(ready, err)
	}
	workerCheck(t, s.Close())
	db, err := Open(path, true)
	workerCheck(t, err)
	defer db.Close()
	_, err = retirementSchema(t.Context(), inspect.Queries(db.db), 39)
	workerCheck(t, err)
}

// The tables refuse what no part of Keelstead may ever write.
func TestAppsSchemaRules(t *testing.T) {
	s, _, _ := appsFixture(t)
	workerCheck(t, s.UpgradeAppsSchema(t.Context(), uuid.NewString()))
	item, err := s.Site("docker.test")
	workerCheck(t, err)
	job := uuid.NewString()
	_, err = s.db.Exec("PRAGMA foreign_keys=OFF")
	workerCheck(t, err)
	big := `["` + strings.Repeat("a", 1<<20) + `"]`
	for _, c := range []struct {
		good bool
		q    string
		args []any
	}{
		{true, "INSERT INTO wordpress VALUES(?,'standard',0,1,'')", []any{item.ID}},
		{true, "INSERT INTO wordpress VALUES(?,'managed',1,0,'owner')", []any{item.ID}},
		{true, "INSERT INTO wordpress VALUES(?,'project',0,0,'')", []any{item.ID}},
		{false, "INSERT INTO wordpress VALUES(?,'open',0,1,'')", []any{item.ID}},
		{false, "INSERT INTO wordpress VALUES(?,'project',0,1,'')", []any{item.ID}},
		{false, "INSERT INTO wordpress VALUES(?,'project',1,0,'')", []any{item.ID}},
		{false, "INSERT INTO wordpress VALUES(?,'project',0,0,'owner')", []any{item.ID}},
		{false, "INSERT INTO wordpress VALUES(?,'standard',0,1,?)", []any{item.ID, strings.Repeat("a", 61)}},
		{true, "INSERT INTO release_wordpress VALUES(?,'7.2','standard','[]')", []any{job}},
		{true, `INSERT INTO release_wordpress VALUES(?,'7.2','managed','[{"name":"a"}]')`, []any{job}},
		{false, `INSERT INTO release_wordpress VALUES(?,'7.2','standard','[{"name":"a"}]')`, []any{job}},
		{false, "INSERT INTO release_wordpress VALUES(?,'','managed','[]')", []any{job}},
		{false, "INSERT INTO release_wordpress VALUES(?,'7.2','managed',?)", []any{job, big}},
		{true, "INSERT INTO image_sites VALUES(?,0,1)", []any{item.ID}},
		{false, "INSERT INTO image_sites VALUES(?,2,1)", []any{item.ID}},
		{true, "INSERT INTO release_image VALUES(?,'[]','','')", []any{job}},
		{true, "INSERT INTO release_image VALUES(?,'[]',?,'{}')", []any{job, strings.Repeat("a", 64)}},
		{false, "INSERT INTO release_image VALUES(?,'[]',?,'')", []any{job, strings.Repeat("a", 64)}},
		{false, "INSERT INTO release_image VALUES(?,'[]','','{}')", []any{job}},
		{false, "INSERT INTO release_image VALUES(?,'no','','')", []any{job}},
		{true, "INSERT INTO proxy_sites VALUES(?)", []any{item.ID}},
		{true, "INSERT INTO release_proxy VALUES(?,1)", []any{job}},
		{false, "INSERT INTO release_proxy VALUES(?,3)", []any{job}},
		{true, "INSERT INTO site_news(site_id,found) VALUES(?,'{}')", []any{item.ID}},
		{false, "INSERT INTO site_news(site_id,found) VALUES(?,'no')", []any{item.ID}},
		{false, "INSERT INTO site_news(site_id,found) VALUES(?,?)", []any{item.ID, big}},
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
	for _, name := range appsTables {
		var parent, from string
		workerCheck(t, s.db.QueryRow(`SELECT "table","from" FROM pragma_foreign_key_list(?)`, name).Scan(&parent, &from))
		if parent+"."+from != "sites.site_id" && parent+"."+from != "candidates.job_id" {
			t.Error(name, parent, from)
		}
	}
}

func TestAppsUpgradeRefusals(t *testing.T) {
	for mode, q := range map[string]string{
		"wrong layout": "ALTER TABLE package_groups ADD COLUMN experimental TEXT",
		"foreign keys": "PRAGMA foreign_keys=OFF; INSERT INTO go_clients VALUES('missing'); PRAGMA foreign_keys=ON",
		"newer":        "PRAGMA user_version=40",
		"only number":  "PRAGMA user_version=39",
		"unfinished":   "UPDATE jobs SET finished_at=NULL",
		"old":          "PRAGMA user_version=37",
		"no archive":   "",
	} {
		t.Run(mode, func(t *testing.T) {
			s, _, _ := setupFixture(t, 38)
			archive := uuid.NewString()
			if q == "" {
				archive = ""
			} else {
				_, err := s.db.Exec(q)
				workerCheck(t, err)
			}
			before := inventoryRows(t, s.db)
			if err := s.UpgradeAppsSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
		})
	}
}

func TestAppsUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KEELSTEAD_TEST_APPS_DB"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), AppsSchemaVersion, uuid.NewString(), func(_ *sql.Tx, phase string) error {
			if phase == os.Getenv("KEELSTEAD_TEST_KILL") {
				return killSelf()
			}
			return nil
		}))
		t.Fatal("not killed")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, _ := appsFixture(t)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestAppsUpgradeCrash$")
			cmd.Env = append(os.Environ(), "KEELSTEAD_TEST_APPS_DB="+path, "KEELSTEAD_TEST_KILL="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 39)
				return
			}
			checkNodeVersion(t, db.db, 38)
			if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
				t.Fatal("partial upgrade")
			}
			workerCheck(t, db.UpgradeAppsSchema(t.Context(), uuid.NewString()))
			checkNodeVersion(t, db.db, 39)
		})
	}
}
