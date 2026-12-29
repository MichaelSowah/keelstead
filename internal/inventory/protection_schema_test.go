// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"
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

// protectionTables belong to a site. The other new tables do not.
var protectionTables = []string{"visitor_names", "sftp_accounts", "backup_schedules", "trash"}
var newTables = append([]string{"cloudflare_networks", "purge_extras"}, protectionTables...)

// before35 is the last inventory that exists before this upgrade.
func before35(t *testing.T) (*Store, string, site.Site) {
	t.Helper()
	s, path, old := setupFixture(t, 34)
	checkNodeVersion(t, s.db, 34)
	return s, path, old
}

func TestProtectionUpgrade(t *testing.T) {
	s, path, old := before35(t)
	shop, gone := earlierSite(t, s, old.ServerID, "shop.test"), earlierSite(t, s, old.ServerID, "gone.test")
	fillCI(t, s, shop, strings.Repeat("1", 64))
	p, err := s.BeginRetirement(gone)
	workerCheck(t, err)
	workerCheck(t, s.Archive(p))
	before := inventoryRows(t, s.db)
	archive := uuid.NewString()
	workerCheck(t, s.UpgradeProtectionSchema(t.Context(), archive))
	checkNodeVersion(t, s.db, 35)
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
	if len(after.tables) != len(before.tables)+len(newTables) {
		t.Fatal("unexpected tables", len(after.tables)-len(before.tables))
	}
	for _, name := range newTables {
		if rows, ok := after.tables[name]; !ok || len(rows) != 0 {
			t.Fatal("missing or backfilled", name)
		}
	}
	workerCheck(t, s.UpgradeProtectionSchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	if err := s.UpgradeCISchema(t.Context(), archive); err == nil || !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("implicit downgrade", err)
	}
	if got, err := s.Site("shop.test"); err != nil || !got.Equal(shop) {
		t.Fatal("a site changed", err)
	}
	workerCheck(t, s.Close())
	db, err := Open(path, true)
	workerCheck(t, err)
	defer db.Close()
	_, err = retirementSchema(t.Context(), inspect.Queries(db.db), 35)
	workerCheck(t, err)
	t.Run("preview", func(t *testing.T) {
		testutil.RequireInspector(t)
		_, err := PreviewRetired(t.Context(), path, gone.ID)
		workerCheck(t, err)
	})
}

func TestProtectionUpgradeRefusals(t *testing.T) {
	for mode, q := range map[string]string{
		"wrong layout": "ALTER TABLE ci_commands ADD COLUMN experimental TEXT",
		"foreign keys": "PRAGMA foreign_keys=OFF",
		"newer":        fmt.Sprintf("PRAGMA user_version=%d", ProtectionSchemaVersion+1),
		"only number":  "PRAGMA user_version=35",
		"unfinished":   "UPDATE jobs SET finished_at=NULL",
		"old":          "PRAGMA user_version=33",
		"no archive":   "",
	} {
		t.Run(mode, func(t *testing.T) {
			s, _, _ := before35(t)
			archive := uuid.NewString()
			if mode == "no archive" {
				archive = ""
			}
			if q != "" {
				_, err := s.db.Exec(q)
				workerCheck(t, err)
			}
			before := inventoryRows(t, s.db)
			if err := s.UpgradeProtectionSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
		})
	}
}

func TestProtectionUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KS_TEST_PROTECTION_MIGRATION"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), ProtectionSchemaVersion, uuid.NewString(), func(_ *sql.Tx, phase string) error {
			if phase == os.Getenv("KS_TEST_PROTECTION_PHASE") {
				return syscall.Kill(os.Getpid(), syscall.SIGKILL)
			}
			return nil
		}))
		t.Fatal("missed kill")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, _ := before35(t)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestProtectionUpgradeCrash$")
			cmd.Env = append(os.Environ(), "KS_TEST_PROTECTION_MIGRATION="+path, "KS_TEST_PROTECTION_PHASE="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 35)
				return
			}
			checkNodeVersion(t, db.db, 34)
			if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
				t.Fatal("partial upgrade")
			}
		})
	}
}

const (
	addAccount  = "INSERT INTO sftp_accounts(name,site_id,uid,label,public_key,home,enabled,last_used) VALUES(?,?,?,'laptop','ssh-ed25519 AAAA','storage/app',?,'2026-01-01T00:00:00Z')"
	addSchedule = "INSERT INTO backup_schedules(id,site_id,kind,keep_days) VALUES(?,?,?,?)"
	addTrash    = "INSERT INTO trash(id,site_id,place,path,directory,size,reason,state) VALUES(?,?,'',?,0,12,'deleted','kept')"
)

// fillProtection gives a site one row in each table.
func fillProtection(t *testing.T, s *Store, item site.Site, key []byte, account string, uid int) {
	t.Helper()
	tx, err := s.db.Begin()
	workerCheck(t, err)
	defer tx.Rollback()
	workerCheck(t, SaveVisitor(tx, item, key, "Client", []byte("$2a$hash of "+account)))
	workerCheck(t, tx.Commit())
	r := rows{t, s}
	r.must(addAccount, account, item.ID, uid, 1)
	r.must(addSchedule, uuid.NewString(), item.ID, "hourly", 7)
	r.must(addTrash, uuid.NewString(), item.ID, []byte("a\nb\xff.txt"))
}

func countProtection(t *testing.T, db rowReader, table, id string) (n int) {
	t.Helper()
	workerCheck(t, db.QueryRow("SELECT count(*) FROM "+table+" WHERE site_id=?", id).Scan(&n))
	return n
}

func (s *Store) visitorHash(t *testing.T, item site.Site, key []byte) string {
	t.Helper()
	hash, err := s.Secret(key, VisitorScope(item, "Client"))
	workerCheck(t, err)
	return string(hash)
}

func TestProtectionTablesRefuse(t *testing.T) {
	s, _, old := setupFixture(t, 35)
	a, b := earlierSite(t, s, old.ServerID, "a.test"), earlierSite(t, s, old.ServerID, "b.test")
	r := rows{t, s}
	key := hostKey(t, s)
	fillProtection(t, s, a, key, "shop", 2001)
	r.must(addSchedule, uuid.NewString(), nil, "weekly", 14)
	r.must(addAccount, "off", b.ID, nil, 0)
	r.must(addAccount, "off-too", b.ID, nil, 0)
	account := func(change string) error { return r.add("UPDATE sftp_accounts SET " + change + " WHERE name='shop'") }
	schedule := func(change string) error {
		return r.add("UPDATE backup_schedules SET "+change+" WHERE site_id=?", a.ID)
	}
	trash := func(change string) error { return r.add("UPDATE trash SET " + change) }
	for name, err := range map[string]error{
		"a visitor of a missing site":    r.add("INSERT INTO visitor_names(site_id,name) VALUES('x','a')"),
		"a visitor with a colon":         r.add("INSERT INTO visitor_names(site_id,name) VALUES(?,'a:b')", a.ID),
		"a visitor without a name":       r.add("INSERT INTO visitor_names(site_id,name) VALUES(?,'')", a.ID),
		"one visitor twice":              r.add("INSERT INTO visitor_names(site_id,name) VALUES(?,'Client')", a.ID),
		"an account of two sites":        r.add(addAccount, "shop", b.ID, 2002, 1),
		"one user number twice":          r.add(addAccount, "other", b.ID, 2001, 1),
		"an account of a missing site":   r.add(addAccount, "other", "x", 2002, 1),
		"an account with capitals":       account("name='Shop'"),
		"an account with a slash":        account("name='a/b'"),
		"an account like an option":      account("name='-a'"),
		"the number of root":             account("uid=0"),
		"the number of a system user":    account("uid=999"),
		"the number of the sites":        account("uid=65532"),
		"on without a user":              account("uid=NULL"),
		"a key with two lines":           account("public_key='ssh-ed25519 a'||char(10)||'b'"),
		"an account without a key":       account("public_key=''"),
		"another kind of schedule":       schedule("kind='monthly'"),
		"another period":                 schedule("keep_days=1"),
		"a schedule without an identity": schedule("id=''"),
		"one identity twice":             schedule("id=(SELECT id FROM backup_schedules WHERE site_id IS NULL)"),
		"two schedules of a site":        r.add(addSchedule, uuid.NewString(), a.ID, "daily", nil),
		"two schedules of the server":    r.add(addSchedule, uuid.NewString(), nil, "daily", nil),
		"a schedule of a missing site":   r.add(addSchedule, uuid.NewString(), "x", "daily", nil),
		"trash of a missing site":        trash("site_id='x'"),
		"trash without a path":           trash("path=x''"),
		"trash with another reason":      trash("reason='lost'"),
		"trash with an unknown state":    trash("state='gone'"),
		"trash with a negative size":     trash("size=-1"),
		"trash with a short identity":    trash("id='x'"),
		"trash that is neither and both": trash("directory=2"),
	} {
		if err == nil {
			t.Error("accepted: " + name)
		}
	}
	// The newest two checked backups stay anyway, so one week is allowed.
	for _, kind := range []string{"hourly", "daily", "weekly"} {
		for _, days := range []any{7, 14, 30, 90, nil} {
			workerCheck(t, r.add("UPDATE backup_schedules SET kind=?,keep_days=? WHERE site_id=?", kind, days, a.ID))
		}
	}
	tx, err := s.db.Begin()
	workerCheck(t, err)
	defer tx.Rollback()
	for name, hash := range map[string]string{"a:b": "x", "": "x", "a": "", strings.Repeat("a", 65): "x"} {
		if SaveVisitor(tx, a, key, name, []byte(hash)) == nil {
			t.Errorf("saved %q with %q", name, hash)
		}
	}
}

func TestProtectionTablesPurge(t *testing.T) {
	s, _, old := setupFixture(t, 35)
	key := hostKey(t, s)
	other := earlierSite(t, s, old.ServerID, "other.test")
	fillProtection(t, s, old, key, "old", 2001)
	fillProtection(t, s, other, key, "other", 2002)
	rows{t, s}.must(addSchedule, uuid.NewString(), nil, "daily", 30)
	tx, err := s.db.Begin()
	workerCheck(t, err)
	defer tx.Rollback()
	workerCheck(t, retirePayload(t.Context(), tx, old.ID))
	for _, name := range protectionTables {
		if gone, kept := countProtection(t, tx, name, old.ID), countProtection(t, tx, name, other.ID); gone != 0 || kept != 1 {
			t.Errorf("%s: %d rows of the removed site, %d of the other", name, gone, kept)
		}
	}
	var hashes, server int
	workerCheck(t, tx.QueryRow("SELECT (SELECT count(*) FROM secrets WHERE name LIKE 'visitor/%'),(SELECT count(*) FROM backup_schedules WHERE site_id IS NULL)").Scan(&hashes, &server))
	if hashes != 1 || server != 1 {
		t.Fatal(hashes, server)
	}
}

// Nobody gets into a deleted site, and nothing starts for it. Its names and its
// trash stay until it is deleted for good.
func TestDeletedSiteKeepsProtection(t *testing.T) {
	s, _, old := setupFixture(t, 35)
	key := hostKey(t, s)
	shop, other := earlierSite(t, s, old.ServerID, "shop.test"), earlierSite(t, s, old.ServerID, "other.test")
	fillProtection(t, s, shop, key, "shop", 2001)
	fillProtection(t, s, other, key, "other", 2002)
	p, err := s.BeginRetirement(shop)
	workerCheck(t, err)
	workerCheck(t, s.Archive(p))
	for id, want := range map[string][3]int{shop.ID: {0, 2001, 0}, other.ID: {1, 2002, 1}} {
		var enabled, uid int
		workerCheck(t, s.db.QueryRow("SELECT enabled,uid FROM sftp_accounts WHERE site_id=?", id).Scan(&enabled, &uid))
		if got := [3]int{enabled, uid, countProtection(t, s.db, "backup_schedules", id)}; got != want {
			t.Error(got, want)
		}
		if countProtection(t, s.db, "visitor_names", id) != 1 || countProtection(t, s.db, "trash", id) != 1 {
			t.Error("names or trash are gone")
		}
	}
	if s.visitorHash(t, shop, key) != "$2a$hash of shop" {
		t.Error("the password is gone")
	}
}

func TestRestoreProtection(t *testing.T) {
	s, _, old := setupFixture(t, 35)
	key, next := hostKey(t, s), vault.Generate()
	shop := earlierSite(t, s, old.ServerID, "shop.example.com")
	fillProtection(t, s, shop, key, "shop", 2001)
	rows{t, s}.must(addSchedule, uuid.NewString(), nil, "daily", 30)
	target, err := s.Server()
	workerCheck(t, err)
	target.ID, target.Job = uuid.NewString(), uuid.NewString()
	workerCheck(t, s.Rebind(target, 1, key, next, uuid.NewString()))
	if s.visitorHash(t, shop, next) != "$2a$hash of shop" || countProtection(t, s.db, "visitor_names", shop.ID) != 1 {
		t.Error("the names must come back as they were")
	}
	var enabled int
	var uid, used sql.NullString
	workerCheck(t, s.db.QueryRow("SELECT enabled,uid,last_used FROM sftp_accounts WHERE name='shop'").Scan(&enabled, &uid, &used))
	if enabled != 0 || uid.Valid || used.Valid {
		t.Error("the account belongs to the old server", enabled, uid, used)
	}
	var left int
	workerCheck(t, s.db.QueryRow("SELECT (SELECT count(*) FROM backup_schedules)+(SELECT count(*) FROM trash)").Scan(&left))
	if left != 0 {
		t.Error("schedules or trash of the old server:", left)
	}
}

// A site that is restored alone gets what its backup has, sealed for itself.
func TestImportProtection(t *testing.T) {
	s, _, old := setupFixture(t, 35)
	key := hostKey(t, s)
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	fillProtection(t, s, shop, key, "shop", 2001)
	rows{t, s}.must(addAccount, "free", shop.ID, 2002, 1)
	export := func(change func(map[string][]map[string]any)) []byte {
		records, err := s.BackupRecords(t.Context(), shop)
		workerCheck(t, err)
		for _, name := range []string{"backup_schedules", "trash"} {
			if records[name] != nil {
				t.Error("in the backup of a site: " + name)
			}
		}
		for _, column := range []string{"uid", "enabled", "last_used"} {
			if _, ok := records["sftp_accounts"][0][column]; ok {
				t.Error("in the backup of a site: " + column)
			}
		}
		if change != nil {
			change(records)
		}
		raw, err := json.Marshal(records)
		workerCheck(t, err)
		return raw
	}
	good := export(nil)
	rows{t, s}.must("DELETE FROM sftp_accounts WHERE name='free'")
	copied := earlierSite(t, s, old.ServerID, "copy.test")
	left, err := s.ImportProtection(copied, shop, good, key, key)
	workerCheck(t, err)
	if !reflect.DeepEqual(left, []string{"shop"}) || s.visitorHash(t, copied, key) != "$2a$hash of shop" {
		t.Fatal("left out", left)
	}
	var name, label, public, home string
	var enabled int
	var uid sql.NullInt64
	workerCheck(t, s.db.QueryRow("SELECT name,label,public_key,home,enabled,uid FROM sftp_accounts WHERE site_id=?", copied.ID).Scan(&name, &label, &public, &home, &enabled, &uid))
	if name != "free" || label != "laptop" || public != "ssh-ed25519 AAAA" || home != "storage/app" || enabled != 0 || uid.Valid {
		t.Fatal(name, label, public, home, enabled, uid)
	}
	set := func(table, column string, value any) func(map[string][]map[string]any) {
		return func(r map[string][]map[string]any) { r[table][0][column] = value }
	}
	other := earlierSite(t, s, old.ServerID, "other.test")
	for name, change := range map[string]func(map[string][]map[string]any){
		"a visitor of another site":     set("visitor_names", "site_id", other.ID),
		"an account of another site":    set("sftp_accounts", "site_id", other.ID),
		"a visitor without a password":  set("visitor_names", "name", "Other"),
		"an invalid name of an account": set("sftp_accounts", "name", "../a"),
		"too many visitors": func(r map[string][]map[string]any) {
			for range MaxVisitors {
				r["visitor_names"] = append(r["visitor_names"], r["visitor_names"][0])
			}
		},
	} {
		rows{t, s}.must(addAccount, "again", shop.ID, 2009, 1)
		raw := export(change)
		rows{t, s}.must("DELETE FROM sftp_accounts WHERE name='again'")
		if _, err := s.ImportProtection(other, shop, raw, key, key); err == nil {
			t.Error("accepted: " + name)
		}
	}
	if _, err = s.ImportProtection(other, shop, good, vault.Generate(), key); err == nil {
		t.Error("accepted another key")
	}
	if countProtection(t, s.db, "visitor_names", other.ID)+countProtection(t, s.db, "sftp_accounts", other.ID) != 0 {
		t.Error("a refused restore left something")
	}
	older, _, first := setupFixture(t, 34)
	if _, err = older.ImportProtection(first, shop, good, key, key); !errors.Is(err, ErrProtectionSchema) || !strings.Contains(err.Error(), "--to=35 first") {
		t.Error(err)
	}
	if left, err = older.ImportProtection(first, shop, []byte(`{"secrets":[]}`), key, key); err != nil || left != nil {
		t.Error(left, err)
	}
}
