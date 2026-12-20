// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/testutil"
	"github.com/keelstead/keelstead/internal/vault"
)

// A future writer uses the stable environment envelope. Its private payload
// is never a valid input for this build.
func syntheticAction(t *testing.T, s *store, op string) actionRow {
	t.Helper()
	ctx := t.Context()
	r := request(op)
	b := Binding{Server: uuid.NewString(), Inventory: uuid.NewString(), Environment: uuid.NewString()}
	actor := uuid.NewString()
	data := []byte("opaque input for a future writer")
	a := actionRow{Actor: actor, Job: r.ID, Generation: 1, KeyHash: vault.Generate(), Inputs: vault.Generate(), Operation: op, Server: b.Server, Inventory: b.Inventory, Environment: &b.Environment, Domain: r.Domain, Revision: r.ExpectedRevision, Accepted: 123, State: "queued", Fingerprint: s.fingerprint(actor, b.Environment, data)}
	b.Action = a.stamp(s)
	tx, e := s.db.Begin()
	must(t, e)
	defer tx.Rollback()
	must(t, a.insert(ctx, tx))
	must(t, s.insert(ctx, tx, actor, r, b, data))
	must(t, tx.Commit())
	return a
}
func TestQueueSixHistory(t *testing.T) {
	testutil.RequireInspector(t)
	dir, e := filepath.EvalSymlinks(t.TempDir())
	must(t, e)
	must(t, os.Chmod(dir, 0700))
	path := dir + "/queue.db"
	key := vault.Generate()
	s, e := open(path, key)
	must(t, e)
	defer s.db.Close()
	_, e = s.db.Exec("UPDATE control SET paused=1")
	must(t, e)
	a := syntheticAction(t, s, "future-verb")
	if q, err := Open(path, key, &fake{}); err == nil {
		q.Close()
		t.Fatal("dispatched unknown")
	}
	ctx := t.Context()
	if _, _, e := InspectRetirement(ctx, path, *a.Environment); e == nil {
		t.Fatal("accepted unknown pending action")
	}
	must(t, s.finish(a.Job, Result{Review, "private future result"}))
	q, e := Open(path, key, &fake{})
	must(t, e)
	defer q.Close()
	if _, e = q.acknowledge(a.Job, false); e == nil {
		t.Fatal("acknowledged unknown")
	}
	out := dir + "/export"
	must(t, os.Mkdir(out, 0700))
	export := func() error { return ExportFive(ctx, path, out, "server", "inventory", key) }
	if export() == nil {
		t.Fatal("open hold exported")
	}
	_, e = s.db.Exec("INSERT INTO acknowledgements VALUES(?,?)", a.Job, now())
	must(t, e)
	h := &readHost{fake: &fake{}, wrong: true}
	j, e := q.managementJob(ctx, h, a.Job)
	must(t, e)
	raw, _ := json.Marshal(j)
	if j.Operation != "other" || bytes.Contains(raw, []byte("private future")) {
		t.Fatal(j)
	}
	if n, wait, e := InspectRetirement(ctx, path, *a.Environment); e != nil || n != 1 || len(wait) != 0 {
		t.Fatal(n, wait, e)
	}
	must(t, export())
	copy := out + "/queue.db"
	db, e := queueDB(copy, false)
	must(t, e)
	defer db.Close()
	assertCount(t, db, 0, "api_actions")
	before, e := os.ReadFile(copy)
	must(t, e)
	for _, mutation := range []string{"UPDATE control SET paused=0", "CREATE TABLE unexpected(i)", "UPDATE requests SET payload=x'01'", "UPDATE requests SET finished=''", "UPDATE requests SET state='incompatible'", "DELETE FROM acknowledgements", "INSERT INTO dispatch_block VALUES(1,'job','hold')", "UPDATE requests SET binding='{}'", "UPDATE requests SET domain='new.test'", "UPDATE requests SET binding=replace(binding,'environment','newscope')", "UPDATE requests SET fingerprint=zeroblob(32)"} {
		bad := filepath.Join(dir, uuid.NewString())
		must(t, os.WriteFile(bad, before, 0600))
		b, e := queueDB(bad, false)
		must(t, e)
		_, e = b.Exec(mutation)
		must(t, e)
		if prepareQueue(b, key) == nil {
			t.Fatal("upgraded", mutation)
		}
		assertCount(t, b, 1, "pragma_user_version WHERE user_version=5")
		must(t, b.Close())
	}
	must(t, prepareQueue(db, key))
	assertCount(t, db, 1, "api_actions WHERE job=? AND outcome='private future result'", a.Job)
	auth := &authenticator{s: &store{db: db, key: key}}
	replay, e := auth.retryAction(ctx, db, a)
	must(t, e)
	if replay.Code != "replayed" || replay.Submission.JobID != a.Job {
		t.Fatal(replay.Code)
	}
	a.Inputs = vault.Generate()
	other, e := auth.retryAction(ctx, db, a)
	must(t, e)
	if other.Code != "conflict" {
		t.Fatal(other.Code)
	}
}

func TestFiveCrash(t *testing.T) {
	if path := os.Getenv("KS_SIX_KILL"); path != "" {
		db, e := queueDB(path, false)
		must(t, e)
		tx, e := db.Begin()
		must(t, e)
		must(t, upgradeQueue(tx, 5))
		if os.Getenv("KS_SIX_COMMIT") == "yes" {
			must(t, tx.Commit())
		}
		must(t, syscall.Kill(os.Getpid(), syscall.SIGKILL))
		return
	}
	path := filepath.Join(t.TempDir(), "queue.db")
	db, e := queueDB(path, true)
	must(t, e)
	_, e = db.Exec(schema + accountSchema + apiBackupSchema + fiveSchema + "PRAGMA user_version=5;UPDATE control SET paused=1;INSERT INTO sessions VALUES(zeroblob(32),1,2)")
	must(t, e)
	must(t, db.Close())
	for _, v := range []string{"no", "yes"} {
		c := exec.Command(os.Args[0], "-test.run=^TestFiveCrash$")
		c.Env = append(os.Environ(), "KS_SIX_KILL="+path, "KS_SIX_COMMIT="+v)
		if out, e := c.CombinedOutput(); e == nil || c.ProcessState.ExitCode() != -1 {
			t.Fatal(e, string(out))
		}
		db, e = queueDB(path, false)
		must(t, e)
		want, n := fiveHash, 1
		if v == "yes" {
			want, n = currentHash, 0
		}
		must(t, checkedLayout(t.Context(), inspect.Queries(db), want))
		assertCount(t, db, n, "sessions")
		assertCount(t, db, 1, "control WHERE paused=1")
		must(t, db.Close())
	}
}
