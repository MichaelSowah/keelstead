// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/vault"
)

func TestDrainedQueueCrash(t *testing.T) {
	if path := os.Getenv("KS_MIGRATION_FIXTURE"); path != "" {
		db, e := queueDB(path, false)
		must(t, e)
		tx, e := db.Begin()
		must(t, e)
		_, e = tx.Exec("UPDATE control SET paused=paused")
		must(t, e)
		must(t, upgradeQueue(tx, 2))
		if os.Getenv("KS_COMMITTED") == "1" {
			must(t, tx.Commit())
		}
		os.Exit(78)
	}
	path := filepath.Join(t.TempDir(), "queue.db")
	db, e := queueDB(path, true)
	must(t, e)
	_, e = db.Exec(schema + "PRAGMA user_version=2; UPDATE control SET paused=1")
	must(t, e)
	must(t, db.Close())
	for _, which := range []string{"0", "1"} {
		c := exec.Command(os.Args[0], "-test.run=^TestDrainedQueueCrash$")
		c.Env = append(os.Environ(), "KS_MIGRATION_FIXTURE="+path, "KS_COMMITTED="+which)
		out, err := c.CombinedOutput()
		if err == nil || c.ProcessState.ExitCode() != 78 {
			t.Fatal(string(out), err)
		}
		db, e = queueDB(path, false)
		must(t, e)
		var v, n, p int
		must(t, db.QueryRow("PRAGMA user_version").Scan(&v))
		must(t, db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name IN ('audit','operator','sessions','denials')").Scan(&n))
		must(t, db.QueryRow("SELECT paused FROM control").Scan(&p))
		if p != 1 || which == "0" && (v != 2 || n != 0) || which == "1" && (v != queueSchemaVersion || n != 4) {
			t.Fatal(v, n, p)
		}
		t.Logf("commit=%s schema=%d new tables=%d paused=%d", which, v, n, p)
		must(t, db.Close())
	}
}

func TestAuditFloodAndFailure(t *testing.T) {
	ctx := t.Context()
	q := testQueue(t, &fake{})
	db := q.store.db
	admin := &Admin{db}
	hash := func(context.Context, []byte, []byte) ([]byte, error) { return vault.Generate(), nil }
	password := []byte("private password fixture")
	if admin.password(ctx, false, []byte("too short"), hash) == nil {
		t.Fatal("short password")
	}
	must(t, admin.password(ctx, false, password, hash))
	must(t, admin.Control(ctx, "api.enable"))
	must(t, admin.Revoke(ctx, ""))
	job := submit(t, q, request("backup"))
	run(t, q)
	state(t, q, job.ID, Success)
	tx, e := db.Begin()
	must(t, e)
	for i := range 10001 {
		must(t, denialAt(ctx, tx, []string{"origin", "private password fixture", "csrf", "login", "throttled"}[i%5], time.Now()))
	}
	must(t, tx.Commit())
	var out bytes.Buffer
	must(t, admin.Export(ctx, &out))
	rows := strings.Split(strings.TrimSpace(out.String()), "\n")
	var rejected int
	for _, line := range rows {
		var row auditRow
		must(t, json.Unmarshal([]byte(line), &row))
		rejected += row.Count
	}
	if len(rows) > 20 || rejected != 10001 || bytes.Contains(out.Bytes(), password) {
		t.Fatal("unbounded or unredacted audit", len(rows), rejected)
	}
	for _, s := range []string{"operator.create", "api.enable", "sessions.revoke", "backup.accepted", "backup.transition", job.ID, Success} {
		if !strings.Contains(out.String(), s) {
			t.Fatal(s)
		}
	}
	_, e = db.Exec("CREATE TRIGGER full BEFORE INSERT ON audit BEGIN SELECT RAISE(ABORT,'disk full'); END;")
	must(t, e)
	r := request("backup")
	if _, e = q.Submit(r); e == nil {
		t.Fatal("accepted unaudited backup")
	}
	if _, e = q.lookup(r.ID); e != sql.ErrNoRows {
		t.Fatal(e)
	}
	if e = admin.password(ctx, true, password, hash); e == nil {
		t.Fatal("unaudited reset")
	}
	_, e = db.Exec("DROP TRIGGER full; UPDATE audit SET at=unixepoch()-7776001")
	must(t, e)
	must(t, admin.Control(ctx, "api.disable"))
	var n int
	must(t, db.QueryRow("SELECT count(*) FROM audit").Scan(&n))
	if n != 2 {
		t.Fatal(n)
	}
}

// The activity list names each backup that a schedule deleted.
func TestAuditDeletedBackup(t *testing.T) {
	ctx := t.Context()
	q := testQueue(t, &fake{})
	admin := &Admin{q.store.db}
	target, gone := uuid.NewString(), uuid.NewString()
	must(t, admin.Event(ctx, management.BackupDeleted, target, gone))
	list, err := q.store.auditEvents(ctx, everything, auditFilter{}, auditPage)
	must(t, err)
	if len(list) != 1 || list[0].Backup != gone || list[0].Target != target || list[0].Job != "" || list[0].Outcome != "success" {
		t.Errorf("%+v", list)
	}
	for about, want := range map[string]bool{gone: true, uuid.NewString(): false} {
		if found, err := admin.HasEvent(ctx, management.BackupDeleted, about); err != nil || found != want {
			t.Error(about, found, err)
		}
	}
}
