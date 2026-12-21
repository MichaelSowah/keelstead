// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/testutil"
	"github.com/keelstead/keelstead/internal/vault"
)

func TestActionLayout(t *testing.T) {
	q := testQueue(t, &fake{})
	h, e := inspect.LayoutHash(t.Context(), inspect.Queries(q.store.db))
	must(t, e)
	if h != currentHash {
		t.Fatal(h)
	}
}

func TestActionExportAndReturn(t *testing.T) {
	testutil.RequireInspector(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.Chmod(dir, 0700))
	path := filepath.Join(dir, "queue.db")
	key := vault.Generate()
	s, e := open(path, key)
	must(t, e)
	defer s.db.Close()
	ctx := t.Context()
	out := filepath.Join(dir, "out")
	must(t, os.Mkdir(out, 0700))
	export := func() error { return ExportFive(ctx, path, out, "server", "inventory", key) }
	if export() == nil {
		t.Fatal("unpaused export")
	}
	_, e = s.db.Exec("UPDATE control SET paused=1; INSERT INTO audit(actor,event,outcome) VALUES('a','b','c'); DELETE FROM audit; INSERT INTO sessions VALUES(zeroblob(32),1,2)")
	must(t, e)
	env := uuid.NewString()
	actor := uuid.NewString()
	for _, op := range []string{"register", "rollback"} {
		r := Request{Operation: op, Domain: "test.example", ID: uuid.NewString()}
		b := Binding{Server: uuid.NewString(), Inventory: uuid.NewString()}
		a := actionRow{Actor: actor, Job: r.ID, KeyHash: vault.Generate(), Generation: 1, Operation: op, Server: b.Server, Inventory: b.Inventory, Domain: r.Domain, State: "queued", Inputs: vault.Generate()}
		if op == "rollback" {
			a.Environment = &env
			b.Environment = env
			r.ExpectedRevision = 2
			a.Revision = 2
		}
		data, _ := json.Marshal(r)
		a.Fingerprint = s.fingerprint(actor, b.Environment, data)
		b.Action = a.stamp(s)
		tx, e := s.db.Begin()
		must(t, e)
		must(t, a.insert(ctx, tx))
		must(t, s.insert(ctx, tx, actor, r, b, data))
		must(t, tx.Commit())
		if export() == nil {
			t.Fatal("unsettled export")
		}
		if n, wait, e := InspectRetirement(ctx, path, env); e != nil || len(wait) != 1 || op == "register" && n != 0 {
			t.Fatal(n, wait, e)
		}
		must(t, s.finish(r.ID, Result{Success, env}))
	}
	if n, wait, e := InspectRetirement(ctx, path, env); e != nil || len(wait) != 0 || n != 2 {
		t.Fatal(n, wait, e)
	}
	// Keep an older dashboard backup and a gap in the audit sequence.
	old := Request{Operation: "backup", Domain: "archive.test", ID: uuid.NewString()}
	binding := Binding{Server: uuid.NewString(), Inventory: uuid.NewString(), Environment: uuid.NewString()}
	raw, e := json.Marshal(old)
	must(t, e)
	_, e = s.db.Exec("INSERT INTO api_backups VALUES(?,?,?,1,?,?,?,?,0,?,1,'queued')", actor, vault.Generate(), old.ID, binding.Server, binding.Inventory, binding.Environment, old.Domain, s.fingerprint(actor, binding.Environment, raw))
	must(t, e)
	must(t, s.insert(ctx, s.db, actor, old, binding, raw))
	must(t, s.finish(old.ID, Result{Success, uuid.NewString()}))
	_, e = s.db.Exec("UPDATE sqlite_sequence SET seq=199 WHERE name='audit'")
	must(t, e)
	before, e := os.ReadFile(path)
	must(t, e)
	must(t, export())
	after, e := os.ReadFile(path)
	must(t, e)
	if !bytes.Equal(before, after) {
		t.Fatal("export edited source")
	}
	copyPath := filepath.Join(out, "queue.db")
	db, e := queueDB(copyPath, false)
	must(t, e)
	assertCount(t, db, 0, "sessions")
	assertCount(t, db, 1, "api_backups WHERE job=? AND state='succeeded'", old.ID)
	assertCount(t, db, 1, "sqlite_sequence WHERE name='audit' AND seq=199")
	assertCount(t, db, 1, "pragma_user_version WHERE user_version=5")
	_, e = db.Exec("UPDATE requests SET state='queued' WHERE operation='rollback'")
	must(t, e)
	if prepareQueue(db, key) == nil {
		t.Fatal("upgraded pending requests")
	}
	_, e = db.Exec("UPDATE requests SET state='succeeded' WHERE operation='rollback'")
	must(t, e)
	if prepareQueue(db, vault.Generate()) == nil {
		t.Fatal("accepted wrong key")
	}
	assertCount(t, db, 1, "pragma_user_version WHERE user_version=5")
	must(t, db.Close())
	q, e := Open(copyPath, key, &fake{})
	must(t, e)
	defer q.Close()
	assertCount(t, q.store.db, 2, "api_actions WHERE environment=? AND state='succeeded'", env)
	// The two state edits on the v5 copy also fire its audit trigger.
	assertCount(t, q.store.db, 8, "audit")
	_, e = q.store.db.Exec("UPDATE api_actions SET accepted=accepted+1")
	must(t, e)
	if _, _, e = InspectRetirement(ctx, copyPath, env); e == nil {
		t.Fatal("accepted inconsistent stamp")
	}
	_, e = q.store.db.Exec("UPDATE api_actions SET accepted=accepted-1,domain='other.test'")
	must(t, e)
	if _, _, e = InspectRetirement(ctx, copyPath, env); e == nil {
		t.Fatal("accepted inconsistent history")
	}
}

func TestUpgradeFourRequiresSettledHistory(t *testing.T) {
	for name, mutation := range map[string]string{
		"incompatible":    "UPDATE requests SET state='incompatible'",
		"pending":         "UPDATE requests SET state='waiting'",
		"review":          "UPDATE requests SET state='review'",
		"switched":        "UPDATE requests SET state='switched'",
		"blocked":         "INSERT INTO dispatch_block VALUES(1,'x','check')",
		"incomplete":      "UPDATE requests SET finished=''",
		"pending payload": "UPDATE requests SET payload=x'00'",
		"backup":          "INSERT INTO api_backups VALUES('op',x'00','x',1,'s','i','e','d',1,x'00',1,'running')",
	} {
		t.Run(name, func(t *testing.T) {
			db, e := queueDB(filepath.Join(t.TempDir(), "queue.db"), true)
			must(t, e)
			defer db.Close()
			_, e = db.Exec(schema + accountSchema + apiBackupSchema + `
 PRAGMA user_version=4;
 INSERT INTO requests(id,operation,actor,domain,version,revision,binding,priority,state,step,submitted,finished,fingerprint)
 VALUES('x','backup','local-root','one.test','old',0,'{}',0,'succeeded','done','then','now',x'00');` + mutation)
			must(t, e)
			if e = prepareQueue(db); e == nil || !strings.Contains(e.Error(), "drain the schema 4") {
				t.Fatalf("upgrade: %v", e)
			}
			assertCount(t, db, 1, "pragma_user_version WHERE user_version=4")
			assertCount(t, db, 0, "sqlite_schema WHERE name='api_actions'")
			_, e = db.Exec("UPDATE requests SET state='switched',finished='now',payload=NULL; INSERT INTO acknowledgements VALUES('x','now'); DELETE FROM dispatch_block; UPDATE api_backups SET state='succeeded'")
			must(t, e)
			must(t, prepareQueue(db))
			assertCount(t, db, 1, "pragma_user_version WHERE user_version=6")
			assertCount(t, db, 1, "acknowledgements")
		})
	}
}
