// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/testutil"
	"github.com/keelstead/keelstead/internal/vault"
)

var servingTables = []string{"credentials", "release_serving", "site_limits"}

// The upgrade only adds empty tables. No row means what a site has today, so
// nothing is filled in for sites and releases that existed before.
func TestServingUpgrade(t *testing.T) {
	s, path, old := setupFixture(t, 30)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	before := inventoryRows(t, s.db)
	archive := uuid.NewString()
	workerCheck(t, s.UpgradeServingSchema(t.Context(), archive))
	checkNodeVersion(t, s.db, 31)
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
	if len(after.tables) != len(before.tables)+len(servingTables) {
		t.Fatal("unexpected tables", len(after.tables)-len(before.tables))
	}
	for _, name := range servingTables {
		if rows, ok := after.tables[name]; !ok || len(rows) != 0 {
			t.Fatal("missing or backfilled", name)
		}
	}
	workerCheck(t, s.UpgradeServingSchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	if err := s.UpgradeDatabasesSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("implicit downgrade", err)
	}
	if got := reload(t, s, "shop.test"); !reflect.DeepEqual(got, shop) {
		t.Fatal("site changed", got)
	}
	workerCheck(t, s.Close())
	db, err := Open(path, true)
	workerCheck(t, err)
	defer db.Close()
	_, err = retirementSchema(t.Context(), inspect.Queries(db.db), 31)
	workerCheck(t, err)
	t.Run("preview", func(t *testing.T) {
		testutil.RequireInspector(t)
		_, err := PreviewRetired(t.Context(), path, old.ID)
		workerCheck(t, err)
	})
}

func TestServingUpgradeRefusals(t *testing.T) {
	for mode, q := range map[string]string{
		"wrong layout": "ALTER TABLE visible_settings ADD COLUMN experimental TEXT",
		"foreign keys": "PRAGMA foreign_keys=OFF",
		"newer":        "PRAGMA user_version=32",
		"unfinished":   "UPDATE jobs SET finished_at=NULL",
		"old":          "",
		"no archive":   "",
	} {
		t.Run(mode, func(t *testing.T) {
			version, archive := 30, uuid.NewString()
			if mode == "old" {
				version = 29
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
			if err := s.UpgradeServingSchema(t.Context(), archive); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
		})
	}
	s, path, _ := setupFixture(t, 30)
	_, err := s.db.Exec("PRAGMA user_version=31")
	workerCheck(t, err)
	workerCheck(t, s.Close())
	if db, err := Open(path, false); err == nil {
		db.Close()
		t.Fatal("trusted the version number")
	}
}

func TestServingUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KS_TEST_SERVING_MIGRATION"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), ServingSchemaVersion, uuid.NewString(), func(_ *sql.Tx, phase string) error {
			if phase == os.Getenv("KS_TEST_SERVING_PHASE") {
				return syscall.Kill(os.Getpid(), syscall.SIGKILL)
			}
			return nil
		}))
		t.Fatal("missed kill")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, _ := setupFixture(t, 30)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestServingUpgradeCrash$")
			cmd.Env = append(os.Environ(), "KS_TEST_SERVING_MIGRATION="+path, "KS_TEST_SERVING_PHASE="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 31)
				return
			}
			checkNodeVersion(t, db.db, 30)
			if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
				t.Fatal("partial upgrade")
			}
		})
	}
}

// servedRelease records a release of the site as Step C will, with a job, an
// image and its own port.
func servedRelease(t *testing.T, s *Store, id string, port int) string {
	t.Helper()
	job, release := uuid.NewString(), uuid.NewString()
	for _, q := range []struct {
		query string
		args  []any
	}{
		{"INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.launch',?,'discarded',CURRENT_TIMESTAMP)", []any{job, id}},
		{"INSERT INTO releases(id,image,platform,image_id) VALUES(?,?,'linux/arm64','sha256:x')", []any{release, "ghcr.io/example/app@sha256:" + strings.Repeat("0", 32) + strings.ReplaceAll(release, "-", "")}},
		{"INSERT INTO candidates(job_id,site_id,expected_revision,release_id,image) SELECT ?,?,0,id,image FROM releases WHERE id=?", []any{job, id, release}},
		{"INSERT INTO release_serving(job_id,port,health,memory_mib,grace_seconds) VALUES(?,?,'/up',512,20)", []any{job, port}},
		{"INSERT INTO site_limits(site_id,grace_seconds) VALUES(?,20) ON CONFLICT DO NOTHING", []any{id}},
	} {
		_, err := s.db.Exec(q.query, q.args...)
		workerCheck(t, err)
	}
	return job
}

func TestServingTablesRefuse(t *testing.T) {
	s, _, old := setupFixture(t, 31)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	job := servedRelease(t, s, shop.ID, 8080)
	add := func(query string, args ...any) error {
		_, err := s.db.Exec(query, args...)
		return err
	}
	const credential = "INSERT INTO credentials(id,registry,path,username) VALUES(?,?,?,?)"
	workerCheck(t, add(credential, uuid.NewString(), "ghcr.io", "", "robot"))
	workerCheck(t, add(credential, uuid.NewString(), "ghcr.io", "team", "robot"))
	workerCheck(t, add("UPDATE credentials SET checked_at=CURRENT_TIMESTAMP,result='accepted' WHERE path='team'"))
	const serving = "UPDATE release_serving SET "
	workerCheck(t, add(serving+"port=NULL,memory_mib=NULL,grace_seconds=NULL"))
	for name, err := range map[string]error{
		"the same owner twice":     add(credential, uuid.NewString(), "ghcr.io", "team", "other"),
		"no registry":              add(credential, uuid.NewString(), "", "", "robot"),
		"no user name":             add(credential, uuid.NewString(), "quay.io", "", ""),
		"a result without a date":  add("UPDATE credentials SET result='accepted' WHERE path=''"),
		"a sentence as a result":   add("UPDATE credentials SET checked_at=CURRENT_TIMESTAMP,result='token abc refused'"),
		"port 0":                   add(serving + "port=0"),
		"port 65536":               add(serving + "port=65536"),
		"no health path":           add(serving + "health=''"),
		"a relative health path":   add(serving + "health='up'"),
		"too little memory":        add(serving + "memory_mib=127"),
		"no grace period":          add(serving + "grace_seconds=0"),
		"a minute and a second":    add(serving + "grace_seconds=61"),
		"an unknown release":       add("INSERT INTO release_serving(job_id,health) VALUES(?,'/')", uuid.NewString()),
		"a release twice":          add("INSERT INTO release_serving(job_id,health) VALUES(?,'/')", job),
		"a site limit of 61":       add("UPDATE site_limits SET grace_seconds=61"),
		"a site limit of 0":        add("UPDATE site_limits SET grace_seconds=0"),
		"limits of an unknown one": add("INSERT INTO site_limits VALUES(?,15)", uuid.NewString()),
	} {
		if err == nil {
			t.Error("accepted: " + name)
		}
	}
}

// A permanent removal takes every row of its own site, none of another, and
// never a credential: other sites may use it.
func TestServingTablesPurge(t *testing.T) {
	s, _, old := setupFixture(t, 31)
	other := approvedSite(t, s, old.ServerID, "other.test")
	gone, kept := servedRelease(t, s, old.ID, 3000), servedRelease(t, s, other.ID, 4000)
	_, err := s.db.Exec("INSERT INTO credentials(id,registry,path,username) VALUES(?,'ghcr.io','','robot')", uuid.NewString())
	workerCheck(t, err)
	tx, err := s.db.Begin()
	workerCheck(t, err)
	defer tx.Rollback()
	workerCheck(t, retirePayload(t.Context(), tx, old.ID))
	var mine, others, credentials int
	workerCheck(t, tx.QueryRow(`SELECT (SELECT count(*) FROM release_serving WHERE job_id=?1)+(SELECT count(*) FROM site_limits WHERE site_id=?2),
 (SELECT count(*) FROM release_serving WHERE job_id=?3)+(SELECT count(*) FROM site_limits WHERE site_id=?4),(SELECT count(*) FROM credentials)`,
		gone, old.ID, kept, other.ID).Scan(&mine, &others, &credentials))
	if mine != 0 || others != 2 || credentials != 1 {
		t.Fatal(mine, others, credentials)
	}
}

// The backup of one site has its own ports and limits, and no credential of
// the server. A restored copy keeps the grace period, as it keeps the memory.
func TestServingRecords(t *testing.T) {
	s, _, old := setupFixture(t, 31)
	key := hostKey(t, s)
	shop, other := approvedSite(t, s, old.ServerID, "shop.test"), approvedSite(t, s, old.ServerID, "other.test")
	job := servedRelease(t, s, shop.ID, 3000)
	servedRelease(t, s, other.ID, 4000)
	saveCredential(t, s, key, "ghcr.io", "a private token")
	records, err := s.BackupRecords(t.Context(), shop)
	workerCheck(t, err)
	if rows := records["release_serving"]; len(rows) != 1 || rows[0]["job_id"] != job || rows[0]["port"] != int64(3000) || rows[0]["health"] != "/up" {
		t.Fatal(rows)
	}
	if rows := records["site_limits"]; len(rows) != 1 || rows[0]["grace_seconds"] != int64(20) {
		t.Fatal(rows)
	}
	raw, err := json.Marshal(records)
	workerCheck(t, err)
	if strings.Contains(string(raw), "ghcr.io") && records["credentials"] != nil || strings.Contains(string(raw), "robot") || strings.Contains(string(raw), "@host") {
		t.Fatal("a site backup holds a credential of the server")
	}
	copied := approvedSite(t, s, old.ServerID, "copy.test")
	workerCheck(t, s.ImportRecords(copied, shop, raw, key, key))
	var grace int
	workerCheck(t, s.db.QueryRow("SELECT grace_seconds FROM site_limits WHERE site_id=?", copied.ID).Scan(&grace))
	if grace != 20 {
		t.Fatal(grace)
	}
	foreign := strings.ReplaceAll(string(raw), shop.ID, other.ID)
	if err = s.ImportRecords(approvedSite(t, s, old.ServerID, "third.test"), shop, []byte(foreign), key, key); err == nil {
		t.Fatal("imported the limits of another site")
	}

	// An older inventory cannot keep the grace period. The default applies.
	before, _, old := setupFixture(t, 30)
	beforeKey := hostKey(t, before)
	plain := approvedSite(t, before, old.ServerID, "plain.test")
	source := plain
	source.ID = shop.ID
	workerCheck(t, before.ImportRecords(plain, source, []byte(`{"site_limits":[{"site_id":"`+shop.ID+`","grace_seconds":20}]}`), key, beforeKey))
}

func saveCredential(t *testing.T, s *Store, key []byte, registry, token string) string {
	t.Helper()
	id := uuid.NewString()
	_, err := s.db.Exec("INSERT INTO credentials(id,registry,path,username) VALUES(?,?,'','robot')", id, registry)
	workerCheck(t, err)
	sealed, err := vault.SealVersion(key, CredentialScope(id), []byte(token), vault.Version)
	workerCheck(t, err)
	workerCheck(t, put(s.db, CredentialScope(id), sealed))
	return id
}

// A restore on a new server gives every token to the new key. Anything else
// under the reserved name of the server is refused, as before.
func TestCredentialKeyChange(t *testing.T) {
	fresh := func(t *testing.T) (*Store, []byte, string, Server) {
		s, _, _ := setupFixture(t, 31)
		key := hostKey(t, s)
		h, err := s.Server()
		workerCheck(t, err)
		return s, key, saveCredential(t, s, key, "ghcr.io", "a private token"), h
	}
	change := func(s *Store, h Server, from, to []byte) error {
		tx, err := s.db.Begin()
		workerCheck(t, err)
		defer tx.Rollback()
		if err = rekey(tx, h.ID, uuid.NewString(), vault.Version, from, to); err != nil {
			return err
		}
		return tx.Commit()
	}
	s, key, id, h := fresh(t)
	next := vault.Generate()
	workerCheck(t, change(s, h, key, next))
	if token, err := s.Secret(next, CredentialScope(id)); err != nil || string(token) != "a private token" {
		t.Fatal(string(token), err)
	}
	if _, err := s.Secret(key, CredentialScope(id)); err == nil {
		t.Fatal("the old key still opens the token")
	}
	// A token that lost its credential is an unknown record like any other.
	s, key, _, h = fresh(t)
	_, err := s.db.Exec("DELETE FROM credentials")
	workerCheck(t, err)
	if err = change(s, h, key, vault.Generate()); err == nil {
		t.Error("accepted a token without its credential")
	}
	s, key, _, h = fresh(t)
	stray := vault.Scope{Site: "@host", Environment: h.ID, Name: "other"}
	sealed, err := vault.SealVersion(key, stray, []byte("x"), vault.Version)
	workerCheck(t, err)
	workerCheck(t, put(s.db, stray, sealed))
	if err = change(s, h, key, vault.Generate()); err == nil {
		t.Error("accepted an unknown reserved record")
	}
	if err = s.PutSecret(key, CredentialScope(uuid.NewString()), []byte("x")); err == nil {
		t.Error("a site setting can write a credential")
	}
}

func TestCredentialNames(t *testing.T) {
	s, _, _ := setupFixture(t, 30)
	if names, err := s.CredentialNames(t.Context()); err != nil || len(names) != 0 {
		t.Fatal(names, err)
	}
	s, _, _ = setupFixture(t, 31)
	for _, c := range [][2]string{{"quay.io", ""}, {"ghcr.io", "team/shop"}, {"ghcr.io", ""}} {
		_, err := s.db.Exec("INSERT INTO credentials(id,registry,path,username) VALUES(?,?,?,'robot')", uuid.NewString(), c[0], c[1])
		workerCheck(t, err)
	}
	names, err := s.CredentialNames(t.Context())
	workerCheck(t, err)
	if want := []string{"ghcr.io", "ghcr.io/team/shop", "quay.io"}; !reflect.DeepEqual(names, want) {
		t.Fatal(names)
	}
}
