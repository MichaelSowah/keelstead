// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/vault"
)

func TestQueueVersionAndLegacyUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	key := vault.Generate()
	q, e := Open(path, key, &fake{})
	must(t, e)
	checkVersion := func(db *sql.DB) {
		t.Helper()
		var v int
		must(t, db.QueryRow("PRAGMA user_version").Scan(&v))
		if v != queueSchemaVersion {
			t.Fatal(v)
		}
	}
	checkVersion(q.store.db)
	must(t, q.pause(true))
	r := request("migrate")
	j := submit(t, q, r)
	_, e = q.store.db.Exec("PRAGMA user_version=0")
	must(t, e)
	must(t, q.Close())

	q, e = Open(path, key, &fake{})
	must(t, e)
	defer q.Close()
	checkVersion(q.store.db)
	if !q.paused || submit(t, q, r) != j {
		t.Fatal("legacy job or pause changed")
	}
	must(t, q.pause(false))
	run(t, q)
	state(t, q, j.ID, Success)
}

func TestQueueRejectsFutureSchemaBeforeRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	must(t, os.WriteFile(path, nil, 0600))
	db, e := sql.Open("sqlite", path)
	must(t, e)
	_, e = db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE future(value TEXT); INSERT INTO future VALUES('retain'); PRAGMA user_version=99")
	must(t, e)
	must(t, db.Close())
	before, e := os.ReadFile(path)
	must(t, e)
	q, e := Open(path, vault.Generate(), &fake{})
	if e == nil {
		q.Close()
		t.Fatal("accepted future queue")
	}
	if !strings.Contains(e.Error(), "unsupported queue.db schema 99") {
		t.Fatal(e)
	}
	after, e := os.ReadFile(path)
	must(t, e)
	if !bytes.Equal(before, after) {
		t.Fatal("future queue modified")
	}
}

func TestQueueMigrationFailureIsAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	must(t, os.WriteFile(path, nil, 0600))
	db, e := sql.Open("sqlite", path)
	must(t, e)
	defer db.Close()
	_, e = db.Exec("CREATE TABLE requests(other TEXT)")
	must(t, e)
	if e = prepareQueue(db); e == nil {
		t.Fatal("expected incompatible table to fail migration")
	}
	var v, n int
	must(t, db.QueryRow("PRAGMA user_version").Scan(&v))
	must(t, db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='control'").Scan(&n))
	if v != 0 || n != 0 {
		t.Fatal("partial migration", v, n)
	}
}

func TestQueueUpgradeAndTwoExecutorRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	key := vault.Generate()
	f := &fake{recovered: Result{Review, "interrupted"}}
	q, e := Open(path, key, f)
	must(t, e)
	a := submit(t, q, request("backup"))
	b := submit(t, q, request("migrate"))
	c := submit(t, q, request("backup"))
	_, e = q.store.db.Exec("DROP INDEX executor_by_kind; CREATE UNIQUE INDEX single_executor ON requests((1)) WHERE state IN ('waiting','running'); PRAGMA user_version=1")
	must(t, e)
	must(t, q.Close())
	q, e = Open(path, key, f)
	must(t, e)
	_, e = q.store.db.Exec("UPDATE requests SET state='running' WHERE id IN (?,?)", a.ID, b.ID)
	must(t, e)
	if _, err := q.store.db.Exec("UPDATE requests SET state='running' WHERE id=?", c.ID); err == nil {
		t.Fatal("two capture executors")
	}
	must(t, q.Close())
	q, e = Open(path, key, f)
	must(t, e)
	defer q.Close()
	state(t, q, a.ID, Review)
	state(t, q, b.ID, Review)
	state(t, q, c.ID, "queued")
}
