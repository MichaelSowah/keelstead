// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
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
	"github.com/keelstead/keelstead/internal/testutil"
)

func TestPurgeMigration(t *testing.T) {
	s, path, old := retiredFixture(t, 26)
	_, err := s.Register(old.ServerID, site.Spec{Type: "node", Domain: "node.test", Health: "/", Port: 8080})
	workerCheck(t, err)
	before := inventoryRows(t, s.db)
	archive := uuid.NewString()
	workerCheck(t, s.UpgradePurgeSchema(t.Context(), archive))
	checkNodeVersion(t, s.db, 27)
	after := inventoryRows(t, s.db)
	for name, rows := range before.tables {
		if !reflect.DeepEqual(rows, after.tables[name]) {
			t.Fatal(name)
		}
	}
	for key, ddl := range before.objects {
		if after.objects[key] != ddl {
			t.Fatal(key)
		}
	}
	if len(after.tables) != len(before.tables)+5 || len(after.tables["purge_audit"]) != 1 {
		t.Fatal("missing migration or audit")
	}
	workerCheck(t, s.UpgradePurgeSchema(t.Context(), ""))
	if !reflect.DeepEqual(after, inventoryRows(t, s.db)) {
		t.Fatal("repeat changed inventory")
	}
	workerCheck(t, s.Close())
	db, err := Open(path, true)
	workerCheck(t, err)
	defer db.Close()
	_, err = retirementSchema(t.Context(), inspect.Queries(db.db), 27)
	workerCheck(t, err)
	t.Run("preview and audit", func(t *testing.T) {
		testutil.RequireInspector(t)
		if _, err := PreviewRetired(t.Context(), path, old.ID); err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		workerCheck(t, ExportPurgeAudit(t.Context(), path, &b))
		if !strings.Contains(b.String(), archive) || !strings.Contains(b.String(), "schema27") {
			t.Fatal(b.String())
		}
	})
}

func TestPurgeRefusesExperimentalLayout(t *testing.T) {
	s, path, _ := retiredFixture(t, 26)
	// The discarded lab layout lacked the abandoned phase.
	_, err := s.db.Exec(strings.Replace(purgeSchema, ",'abandoned'", "", 1))
	workerCheck(t, err)
	workerCheck(t, s.Close())
	before, err := os.ReadFile(path)
	workerCheck(t, err)
	for _, readOnly := range []bool{true, false} {
		db, err := Open(path, readOnly)
		if db != nil {
			db.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "unrecognized inventory schema 27 layout") {
			t.Fatalf("readOnly=%t: %v", readOnly, err)
		}
	}
	after, err := os.ReadFile(path)
	workerCheck(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("opening a discarded layout changed it")
	}
}

func TestPurgeMigrationFailure(t *testing.T) {
	for _, mode := range []string{"wrong layout", "foreign keys", "audit", "newer", "old", "unfinished"} {
		t.Run(mode, func(t *testing.T) {
			s, _, _ := retiredFixture(t, 26)
			q := map[string]string{"wrong layout": "ALTER TABLE worker_groups ADD COLUMN experimental TEXT", "foreign keys": "PRAGMA foreign_keys=OFF", "newer": "PRAGMA user_version=30", "old": "PRAGMA user_version=25", "unfinished": "UPDATE jobs SET finished_at=NULL"}[mode]
			if q != "" {
				_, err := s.db.Exec(q)
				workerCheck(t, err)
			}
			before := inventoryRows(t, s.db)
			err := s.upgradeAdditive(t.Context(), PurgeSchemaVersion, uuid.NewString(), func(tx *sql.Tx, phase string) error {
				if mode == "audit" && phase == "schema" {
					_, err := tx.Exec("CREATE TEMP TRIGGER audit_failure BEFORE INSERT ON purge_audit BEGIN SELECT RAISE(ABORT,'audit unavailable'); END")
					return err
				}
				return nil
			})
			if mode == "audit" && (err == nil || !strings.Contains(err.Error(), "audit unavailable")) {
				t.Fatal(err)
			}
			if err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
				t.Fatal(err)
			}
		})
	}
}

func TestPurgeMigrationCrash(t *testing.T) {
	if path := os.Getenv("KS_TEST_PURGE_MIGRATION"); path != "" {
		db, err := Open(path, false)
		workerCheck(t, err)
		workerCheck(t, db.upgradeAdditive(t.Context(), PurgeSchemaVersion, uuid.NewString(), func(tx *sql.Tx, phase string) error {
			if phase == os.Getenv("KS_TEST_PURGE_PHASE") {
				return syscall.Kill(os.Getpid(), syscall.SIGKILL)
			}
			return nil
		}))
		t.Fatal("missed kill")
	}
	for _, point := range []string{"schema", "before commit", "after commit"} {
		t.Run(point, func(t *testing.T) {
			s, path, _ := retiredFixture(t, 26)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestPurgeMigrationCrash$")
			cmd.Env = append(os.Environ(), "KS_TEST_PURGE_MIGRATION="+path, "KS_TEST_PURGE_PHASE="+point)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			db, err := Open(path, false)
			workerCheck(t, err)
			defer db.Close()
			if point == "after commit" {
				checkNodeVersion(t, db.db, 27)
				if len(inventoryRows(t, db.db).tables["purge_audit"]) != 1 {
					t.Fatal("missing upgrade audit")
				}
			} else {
				checkNodeVersion(t, db.db, 26)
				if !reflect.DeepEqual(before, inventoryRows(t, db.db)) {
					t.Fatal("incomplete rollback")
				}
			}
		})
	}
}

func TestPurgeRecords(t *testing.T) {
	testutil.RequireInspector(t)
	s, path, old := retiredFixture(t, 26)
	workerCheck(t, s.UpgradePurgeSchema(t.Context(), uuid.NewString()))
	p, err := PreviewRetired(t.Context(), path, old.ID)
	workerCheck(t, err)
	id := uuid.NewString()
	digest := strings.Repeat("e", 64)
	resources := []resourceRecord{{"uploads", digest}, {"inventory", digest}}
	begin := func(tx *sql.Tx) (purgeRecord, error) {
		return recordIntent(tx, id, old.ID, p.Job, digest, "", true, resources)
	}
	tx, err := s.db.Begin()
	workerCheck(t, err)
	_, err = tx.Exec("CREATE TEMP TRIGGER audit_failure BEFORE INSERT ON purge_audit BEGIN SELECT RAISE(ABORT,'no audit'); END")
	workerCheck(t, err)
	if _, err = begin(tx); err == nil || !strings.Contains(err.Error(), "no audit") {
		t.Fatal(err)
	}
	workerCheck(t, tx.Rollback())
	workerCheck(t, s.BackupReady(""))
	tx, err = s.db.Begin()
	workerCheck(t, err)
	r, err := begin(tx)
	workerCheck(t, err)
	if r.progress(tx, 1, "started") == nil || r.progress(tx, 0, "verified") == nil || r.completion(tx) == nil {
		t.Fatal("invalid transition")
	}
	for i := range resources {
		for _, step := range []string{"started", "verified"} {
			workerCheck(t, r.progress(tx, i, step))
			if r.progress(tx, i, step) == nil {
				t.Fatal("accepted replay")
			}
		}
	}
	if r.completion(tx) == nil {
		t.Fatal("target still present")
	}
	workerCheck(t, tx.Commit())
	if s.BackupReady("") == nil || s.BackupReady(old.ID) == nil || s.CheckSnapshot() == nil {
		t.Fatal("pending work ignored")
	}
	workerCheck(t, s.BackupReady(uuid.NewString()))
	p, err = PreviewRetired(t.Context(), path, old.ID)
	workerCheck(t, err)
	if !strings.Contains(strings.Join(p.Blockers, " "), id) {
		t.Fatal(p.Blockers)
	}
	var log bytes.Buffer
	workerCheck(t, ExportPurgeAudit(t.Context(), path, &log))
	if strings.Count(log.String(), "\n") != 6 || strings.Contains(log.String(), digest) {
		t.Fatal(log.String())
	}
	// Fixture-only history for an absent identity. No site is modified.
	tx, err = s.db.Begin()
	workerCheck(t, err)
	r.id, r.environment = uuid.NewString(), uuid.NewString()
	_, err = tx.Exec("INSERT INTO purge_intents VALUES(?,?,?,?,?,?,NULL,1)", r.id, r.server, r.lineage, r.environment, uuid.NewString(), strings.Repeat("b", 64))
	workerCheck(t, err)
	_, err = tx.Exec("INSERT INTO purge_resources VALUES(?,0,'inventory',?,'verified')", r.id, digest)
	workerCheck(t, err)
	workerCheck(t, r.completion(tx))
	if r.completion(tx) == nil {
		t.Fatal("duplicate completion")
	}
	workerCheck(t, tx.Commit())
}

func TestPurgeAuditFailureRollsBackPayload(t *testing.T) {
	ctx := t.Context()
	s, path, old := retiredFixture(t, 26)
	workerCheck(t, s.UpgradePurgeSchema(ctx, uuid.NewString()))
	p, e := s.PurgeStatus(ctx, old.ID)
	workerCheck(t, e)
	hash, e := s.PurgeDigest(ctx, old.ID)
	workerCheck(t, e)
	p.Waived = true
	p.ID = uuid.NewString()
	p.Steps = []PurgeStep{{"inventory", hash}}
	p.Count = 1
	workerCheck(t, s.StartPurge(ctx, &p, strings.Repeat("f", 64)))
	workerCheck(t, s.PurgeProgress(ctx, &p, "started"))
	_, e = s.db.Exec("CREATE TEMP TRIGGER audit_failure BEFORE INSERT ON purge_audit WHEN NEW.phase='completed' BEGIN SELECT RAISE(ABORT,'audit full'); END")
	workerCheck(t, e)
	if e = s.PurgeProgress(ctx, &p, "verified"); e == nil || !strings.Contains(e.Error(), "audit full") {
		t.Fatal(e)
	}
	got, e := s.PurgeDigest(ctx, old.ID)
	workerCheck(t, e)
	st, e := s.PurgeStatus(ctx, old.ID)
	workerCheck(t, e)
	if got != hash || !st.Started || st.Sequence != p.Sequence || st.Finished != "" {
		t.Fatal("committed despite missing audit")
	}
	_, e = s.db.Exec("DROP TRIGGER audit_failure")
	workerCheck(t, e)
	workerCheck(t, s.PurgeProgress(ctx, &p, "verified"))
	t.Run("retired list", func(t *testing.T) {
		testutil.RequireInspector(t)
		rows, e := ListRetired(ctx, path)
		workerCheck(t, e)
		if len(rows) != 0 {
			t.Fatal(rows)
		}
	})
	workerCheck(t, s.CheckSnapshot())
}

func TestPurgePreflightAndAbandon(t *testing.T) {
	ctx := t.Context()
	s, path, old := retiredFixture(t, 26)
	workerCheck(t, s.UpgradePurgeSchema(ctx, uuid.NewString()))
	p, err := s.PurgeStatus(ctx, old.ID)
	workerCheck(t, err)
	digest, err := s.PurgeDigest(ctx, old.ID)
	workerCheck(t, err)
	p.ID, p.Waived = uuid.NewString(), true
	p.Steps = []PurgeStep{{"uploads", strings.Repeat("c", 64)}, {"inventory", digest}}
	p.Count = len(p.Steps)
	plan := strings.Repeat("b", 64)
	_, err = s.db.Exec("CREATE TEMP TRIGGER fail_delete BEFORE DELETE ON sites BEGIN SELECT RAISE(ABORT,'test delete failed'); END")
	workerCheck(t, err)
	if err = s.StartPurge(ctx, &p, plan); err == nil || !strings.Contains(err.Error(), "test delete failed") {
		t.Fatal(err)
	}
	if id, _, e := s.PendingPurge(); e != nil || id != "" {
		t.Fatal(id, e)
	}
	_, err = s.db.Exec("DROP TRIGGER fail_delete")
	workerCheck(t, err)
	workerCheck(t, s.StartPurge(ctx, &p, plan))
	if got, e := s.PurgeDigest(ctx, old.ID); e != nil || got != digest {
		t.Fatal("preflight changed payload", e)
	}
	prior := inventoryRows(t, s.db)
	if err = s.AbandonPurge(ctx, p, func() error { return os.ErrPermission }); err == nil {
		t.Fatal("ignored failed cleanup")
	}
	if !reflect.DeepEqual(prior, inventoryRows(t, s.db)) {
		t.Fatal("failed abandonment committed")
	}
	ok := func() error { return nil }
	workerCheck(t, s.AbandonPurge(ctx, p, ok))
	if !reflect.DeepEqual(prior.objects, inventoryRows(t, s.db).objects) {
		t.Fatal("abandonment changed the schema")
	}
	t.Run("audit export", func(t *testing.T) {
		testutil.RequireInspector(t)
		var events bytes.Buffer
		workerCheck(t, ExportPurgeAudit(ctx, path, &events))
		if !strings.Contains(events.String(), `"Phase":"intent"`) || !strings.Contains(events.String(), `"Phase":"abandoned"`) {
			t.Fatal(events.String())
		}
	})
	p.Sequence = 0
	if err = s.StartPurge(ctx, &p, plan); err == nil {
		t.Fatal("replayed abandoned approval")
	}
	p.ID = uuid.NewString()
	workerCheck(t, s.StartPurge(ctx, &p, plan))
	for _, phase := range []string{"started", "verified"} {
		workerCheck(t, s.PurgeProgress(ctx, &p, phase))
		// Even with the current audit sequence and stale caller flags,
		// the SQL resource state controls eligibility.
		stale := p
		stale.Started, stale.Next = false, 0
		if err = s.AbandonPurge(ctx, stale, ok); err == nil {
			t.Fatal("abandoned after", phase)
		}
	}
}
