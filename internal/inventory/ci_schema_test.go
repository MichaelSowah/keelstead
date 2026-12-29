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

var ciTables = []string{"ci_keys", "ci_commands", "ci_address", "release_php", "ci_files"}

// before34 is the last inventory that exists before this upgrade.
func before34(t *testing.T) (*Store, string, site.Site) {
	t.Helper()
	s, path, old := setupFixture(t, 33)
	checkNodeVersion(t, s.db, 33)
	return s, path, old
}

// ciRequest records a deployment by a key, as releases before schema 34 do.
func ciRequest(t *testing.T, s *Store, siteID, actor, mode, started string) string {
	t.Helper()
	r := rows{t, s}
	job := r.job(siteID, false)
	r.must("UPDATE jobs SET started_at=? WHERE id=?", started, job)
	r.must("INSERT INTO candidates(job_id,site_id,expected_revision,image) VALUES(?,?,0,'x')", job, siteID)
	r.must("INSERT INTO ci_requests(job_id,actor,mode) VALUES(?,?,?)", job, actor, mode)
	return job
}

type ciRow struct {
	site, fingerprint, state string
	old, installed           bool
	used                     string
}

func ciRows(t *testing.T, s *Store) (out []ciRow) {
	t.Helper()
	workerCheck(t, s.eachOf("SELECT site_id,fingerprint,state,old,installed,coalesce(last_use,'') FROM ci_keys ORDER BY site_id,fingerprint", nil, func(row *sql.Rows) error {
		var r ciRow
		err := row.Scan(&r.site, &r.fingerprint, &r.state, &r.old, &r.installed, &r.used)
		out = append(out, r)
		return err
	}))
	return out
}

func TestCIUpgrade(t *testing.T) {
	s, path, old := before34(t)
	shop, other, gone := earlierSite(t, s, old.ServerID, "shop.test"), earlierSite(t, s, old.ServerID, "other.test"), earlierSite(t, s, old.ServerID, "gone.test")
	one, two := strings.Repeat("1", 64), strings.Repeat("2", 64)
	ciRequest(t, s, shop.ID, one, "local", "2026-01-01 00:00:00")
	ciRequest(t, s, shop.ID, one, "public", "2026-02-01 00:00:00")
	ciRequest(t, s, shop.ID, two, "public", "2026-01-15 00:00:00")
	ciRequest(t, s, other.ID, one, "public", "2026-03-01 00:00:00") // One key had a line for both.
	ciRequest(t, s, other.ID, "actor", "public", "2026-03-01 00:00:00")
	ciRequest(t, s, other.ID, strings.Repeat("A", 64), "public", "2026-03-01 00:00:00")
	ciRequest(t, s, gone.ID, two, "public", "2026-04-01 00:00:00")
	p, err := s.BeginRetirement(gone)
	workerCheck(t, err)
	workerCheck(t, s.Archive(p))
	before := inventoryRows(t, s.db)
	archive := uuid.NewString()
	workerCheck(t, s.UpgradeCISchema(t.Context(), archive))
	checkNodeVersion(t, s.db, 34)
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
	if len(after.tables) != len(before.tables)+len(ciTables) {
		t.Fatal("unexpected tables", len(after.tables)-len(before.tables))
	}
	for _, name := range ciTables[1:] {
		if rows, ok := after.tables[name]; !ok || len(rows) != 0 {
			t.Fatal("missing or backfilled", name)
		}
	}
	want := map[ciRow]bool{
		{shop.ID, one, "active", true, true, "2026-02-01 00:00:00"}:  true,
		{shop.ID, two, "active", true, true, "2026-01-15 00:00:00"}:  true,
		{other.ID, one, "active", true, true, "2026-03-01 00:00:00"}: true,
		{gone.ID, two, "removed", true, true, "2026-04-01 00:00:00"}: true,
	}
	got := ciRows(t, s)
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for _, r := range got {
		if !want[r] {
			t.Error("unexpected", r)
		}
	}
	workerCheck(t, s.UpgradeCISchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	if err := s.UpgradeRoutingSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("implicit downgrade", err)
	}
	if got, err := s.Site("shop.test"); err != nil || !got.Equal(shop) {
		t.Fatal("a site changed", err)
	}
	workerCheck(t, s.Close())
	db, err := Open(path, true)
	workerCheck(t, err)
	defer db.Close()
	_, err = retirementSchema(t.Context(), inspect.Queries(db.db), 34)
	workerCheck(t, err)
	t.Run("preview", func(t *testing.T) {
		testutil.RequireInspector(t)
		_, err := PreviewRetired(t.Context(), path, gone.ID)
		workerCheck(t, err)
	})
}

func TestCIUpgradeRefusals(t *testing.T) {
	for mode, q := range map[string]string{
		"wrong layout": "ALTER TABLE cron_pauses ADD COLUMN experimental TEXT",
		"foreign keys": "PRAGMA foreign_keys=OFF",
		"newer":        fmt.Sprintf("PRAGMA user_version=%d", CISchemaVersion+1),
		"only number":  "PRAGMA user_version=34",
		"unfinished":   "UPDATE jobs SET finished_at=NULL",
		"old":          "PRAGMA user_version=32",
		"no archive":   "",
	} {
		t.Run(mode, func(t *testing.T) {
			s, _, _ := before34(t)
			archive := uuid.NewString()
			if mode == "no archive" {
				archive = ""
			}
			if q != "" {
				_, err := s.db.Exec(q)
				workerCheck(t, err)
			}
			before := inventoryRows(t, s.db)
			if err := s.UpgradeCISchema(t.Context(), archive); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
		})
	}
}

func TestCIUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KS_TEST_CI_MIGRATION"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), CISchemaVersion, uuid.NewString(), func(_ *sql.Tx, phase string) error {
			if phase == os.Getenv("KS_TEST_CI_PHASE") {
				return syscall.Kill(os.Getpid(), syscall.SIGKILL)
			}
			return nil
		}))
		t.Fatal("missed kill")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, old := before34(t)
			ciRequest(t, s, old.ID, strings.Repeat("a", 64), "local", "2026-01-01 00:00:00")
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestCIUpgradeCrash$")
			cmd.Env = append(os.Environ(), "KS_TEST_CI_MIGRATION="+path, "KS_TEST_CI_PHASE="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 34)
				return
			}
			checkNodeVersion(t, db.db, 33)
			if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
				t.Fatal("partial upgrade")
			}
		})
	}
}

const addKey = "INSERT INTO ci_keys(site_id,fingerprint,name,public_key,state,old,installed,ends_at) VALUES(?,?,'laptop','ssh-ed25519 x',?,0,?,?)"

const addFiles = "INSERT INTO ci_files(id,site_id,fingerprint,expected_revision,revision,sha256,state,job_id) VALUES(?,?,?,0,'0123456789012345678901234567890123456789','0123456789012345678901234567890123456789012345678901234567890123','running',?)"

func TestCITablesRefuse(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	a, b := earlierSite(t, s, old.ServerID, "a.test"), earlierSite(t, s, old.ServerID, "b.test")
	r := rows{t, s}
	one, two := strings.Repeat("1", 64), strings.Repeat("2", 64)
	r.must(addKey, a.ID, one, "active", 1, nil)
	r.must(addKey, a.ID, two, "waiting", 0, "2026-01-01T00:00:00Z")
	version := ciRequest(t, s, a.ID, "actor", "local", "2026-01-01 00:00:00")
	for range 2 {
		r.must(addFiles, uuid.NewString(), a.ID, one, nil)
	}
	sent := func(change string) error { return r.add("UPDATE ci_files SET " + change) }
	set := func(change string) error {
		return r.add("UPDATE ci_keys SET "+change+" WHERE fingerprint=?", one)
	}
	for name, err := range map[string]error{
		"a new key for two sites":    r.add(addKey, b.ID, one, "active", 1, nil),
		"a removed key again":        r.add(addKey, a.ID, one, "waiting", 0, "2026-01-01T00:00:00Z"),
		"a fingerprint in capitals":  set("fingerprint='" + strings.Repeat("A", 64) + "'"),
		"a short fingerprint":        set("fingerprint='12'"),
		"a name with a space":        set("name='my key'"),
		"a new key without a name":   set("name=''"),
		"an unknown state":           set("state='paused'"),
		"an unknown reason":          set("state='stopped',reason='other'"),
		"a reason of an active key":  set("reason='went_online'"),
		"active without its line":    set("installed=0"),
		"waiting without an end":     r.add("UPDATE ci_keys SET ends_at=NULL WHERE fingerprint=?", two),
		"an end of an active key":    set("ends_at='2026-01-01T00:00:00Z'"),
		"a port out of range":        r.add("INSERT INTO ci_address(singleton,host,port) VALUES(1,'a',0)"),
		"a second address":           r.add("INSERT INTO ci_address(singleton,host,port) VALUES(2,'a',22)"),
		"settings that are no JSON":  r.add("INSERT INTO release_php(job_id,settings) VALUES(?,'x')", version),
		"settings of no version":     r.add("INSERT INTO release_php(job_id,settings) VALUES('x','{}')"),
		"files of a missing site":    sent("site_id='x'"),
		"files with a short commit":  sent("revision='abc'"),
		"files without a SHA-256":    sent("sha256=''"),
		"files with another state":   sent("state='online'"),
		"a failure without a reason": sent("state='failed'"),
		"a reason while it runs":     sent("reason='busy'"),
		"a reason with a path":       sent("state='failed',reason='/etc'"),
		"done without a version":     sent("state='done'"),
		"files and an image":         sent("image='registry.test/x'"),
		"neither files nor an image": sent("sha256='',revision=''"),
		"a code with a path":         sent("state='failed',reason='busy',code='/etc'"),
		"a code while it runs":       sent("code='busy'"),
		"a command while it runs":    sent("command='php x'"),
		"two files for one version":  r.add("UPDATE ci_files SET job_id=?", version),
		"commands of a missing site": r.add("INSERT INTO ci_commands(site_id,allowed) VALUES('x',1)"),
	} {
		if err == nil {
			t.Error("accepted: " + name)
		}
	}
	workerCheck(t, set("state='stopped',reason='went_online'"))
	// An old key can be at two sites.
	for _, id := range []string{a.ID, b.ID} {
		r.must("INSERT INTO ci_keys(site_id,fingerprint,name,public_key,state,old,installed) VALUES(?,?,'','','active',1,1)", id, strings.Repeat("3", 64))
	}
}

// fillCI gives a site one row in each table of its own.
func fillCI(t *testing.T, s *Store, item site.Site, fingerprint string) {
	t.Helper()
	r := rows{t, s}
	r.must(addKey, item.ID, fingerprint, "active", 1, nil)
	r.must("INSERT INTO ci_commands(site_id,allowed) VALUES(?,1)", item.ID)
	job := r.job(item.ID, false)
	r.must("INSERT INTO candidates(job_id,site_id,expected_revision,image) VALUES(?,?,0,'x')", job, item.ID)
	r.must(`INSERT INTO release_php(job_id,settings) VALUES(?,'{"threads":2}')`, job)
	r.must(addFiles, uuid.NewString(), item.ID, fingerprint, job)
}

func countCI(t *testing.T, db rowReader, table, id string) (n int) {
	t.Helper()
	where := "site_id=?"
	if table == "release_php" {
		where = "job_id IN (SELECT job_id FROM candidates WHERE site_id=?)"
	}
	workerCheck(t, db.QueryRow("SELECT count(*) FROM "+table+" WHERE "+where, id).Scan(&n))
	return n
}

func TestCITablesPurge(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	other := earlierSite(t, s, old.ServerID, "other.test")
	fillCI(t, s, old, strings.Repeat("1", 64))
	fillCI(t, s, other, strings.Repeat("2", 64))
	rows{t, s}.must("INSERT INTO ci_address(singleton,host,port) VALUES(1,'203.0.113.4',22)")
	tx, err := s.db.Begin()
	workerCheck(t, err)
	defer tx.Rollback()
	var mine int
	workerCheck(t, tx.QueryRow("SELECT count(*) FROM release_php p JOIN candidates c ON c.job_id=p.job_id WHERE c.site_id=?", old.ID).Scan(&mine))
	if mine != 1 {
		t.Fatal(mine)
	}
	workerCheck(t, retirePayload(t.Context(), tx, old.ID))
	var versions, address int
	workerCheck(t, tx.QueryRow("SELECT (SELECT count(*) FROM release_php),(SELECT count(*) FROM ci_address)").Scan(&versions, &address))
	if versions != 1 || address != 1 {
		t.Fatal(versions, address)
	}
	for _, name := range []string{"ci_keys", "ci_commands", "release_php", "ci_files"} {
		if gone, kept := countCI(t, tx, name, old.ID), countCI(t, tx, name, other.ID); gone != 0 || kept != 1 {
			t.Errorf("%s: %d rows of the removed site, %d of the other", name, gone, kept)
		}
	}
}

// A line that stays in root's file opens nothing after its site is deleted.
func TestDeletedSiteBlocksCIKeys(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	fillCI(t, s, shop, strings.Repeat("1", 64))
	rows{t, s}.must(addKey, shop.ID, strings.Repeat("2", 64), "waiting", 0, "2026-01-01T00:00:00Z")
	rows{t, s}.must(addFiles, uuid.NewString(), shop.ID, strings.Repeat("1", 64), nil)
	p, err := s.BeginRetirement(shop)
	workerCheck(t, err)
	workerCheck(t, s.Archive(p))
	// A check that ends later must not change what a backup has saved.
	if countCI(t, s.db, "ci_files", shop.ID) != 1 {
		t.Fatal("a request without a version stays")
	}
	got := ciRows(t, s)
	if len(got) != 2 || got[0].state != "removed" || got[1].state != "removed" || countCI(t, s.db, "ci_commands", shop.ID) != 0 {
		t.Fatal(got)
	}
}

func TestRestoreEndsCI(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	key := hostKey(t, s)
	shop := earlierSite(t, s, old.ServerID, "shop.example.com")
	fillCI(t, s, shop, strings.Repeat("1", 64))
	r := rows{t, s}
	r.must(addKey, shop.ID, strings.Repeat("2", 64), "waiting", 0, "2026-01-01T00:00:00Z")
	r.must("INSERT INTO ci_keys(site_id,fingerprint,name,public_key,state,reason,old,installed) VALUES(?,?,'','','stopped','went_online',1,1)", shop.ID, strings.Repeat("3", 64))
	r.must("INSERT INTO ci_address(singleton,host,port) VALUES(1,'203.0.113.4',22)")
	r.must(addFiles, uuid.NewString(), shop.ID, strings.Repeat("1", 64), nil)
	target, err := s.Server()
	workerCheck(t, err)
	target.ID, target.Job = uuid.NewString(), uuid.NewString()
	workerCheck(t, s.Rebind(target, 1, key, vault.Generate(), uuid.NewString()))
	if countCI(t, s.db, "ci_files", shop.ID) != 1 {
		t.Fatal("a request of the old server stays")
	}
	got := ciRows(t, s)
	if len(got) != 3 {
		t.Fatal(got)
	}
	for _, k := range got {
		if k.state != "removed" {
			t.Error(k)
		}
	}
	var left int
	workerCheck(t, s.db.QueryRow("SELECT (SELECT count(*) FROM ci_commands)+(SELECT count(*) FROM ci_address)").Scan(&left))
	if left != 0 || countCI(t, s.db, "release_php", shop.ID) != 1 {
		t.Fatal(left)
	}
}

// Keys and the switch belong to the server. The settings are part of a version.
func TestCIRecords(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	check := func(want int) {
		t.Helper()
		records, err := s.BackupRecords(t.Context(), shop)
		workerCheck(t, err)
		for _, name := range ciTables {
			if n := len(records[name]); name == "release_php" && n != want || name != "release_php" && records[name] != nil {
				t.Error(name, n)
			}
		}
	}
	check(0)
	fillCI(t, s, shop, strings.Repeat("1", 64))
	check(1)
}

// Each restore ends the lines before it, also one that root wrote after the
// last restore. The journal keeps this for every site, and says it once.
func TestSecondRestoreEndsCILines(t *testing.T) {
	for _, version := range []int{32, 34} {
		s, _, old := setupFixture(t, version)
		key := hostKey(t, s)
		shop, fp := earlierSite(t, s, old.ServerID, "shop.example.com"), strings.Repeat("1", 64)
		want := func(ended bool) {
			t.Helper()
			got, err := s.CILineEnded(shop.ID, fp)
			if version == 34 && err == nil {
				if k, e := s.CIKey(shop.ID, fp); e == nil {
					got = k.State != KeyActive
				}
			}
			if err != nil || got != ended {
				t.Fatal(version, got, err)
			}
		}
		want(false)
		for range 2 {
			target, err := s.Server()
			workerCheck(t, err)
			target.ID, target.Job = uuid.NewString(), uuid.NewString()
			next := vault.Generate()
			workerCheck(t, s.Rebind(target, 1, key, next, uuid.NewString()))
			key = next
			want(true)
			if version == 32 {
				for range 2 {
					workerCheck(t, s.WriteCILine(shop.ID, fp, func() error { return nil }))
				}
				want(false)
			}
		}
		var marks, sites, written int
		workerCheck(t, s.db.QueryRow("SELECT (SELECT count(*) FROM jobs WHERE operation='ci.end'),(SELECT count(*) FROM sites),(SELECT count(*) FROM jobs WHERE operation='ci.key')").Scan(&marks, &sites, &written))
		if marks != sites || written != min(1, 34-version) {
			t.Fatal(marks, sites, written)
		}
	}
}
