// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"os"
	"testing"
	"time"
)

func TestClockStepDoesNotExtendThrottle(t *testing.T) {
	l := newAuth(t)
	r := l.credentials()
	r.Password = []byte("incorrect")
	l.check(r, "login")
	l.at = l.at.Add(-24 * time.Hour)
	if l.check(l.credentials(), "throttled").Retry != 30 {
		t.Fatal("unbounded throttle")
	}
	l.at = l.at.Add(29 * time.Second)
	if l.check(l.credentials(), "throttled").Retry != 1 {
		t.Fatal("reset the delay")
	}
	l.at = l.at.Add(time.Second)
	l.check(l.credentials(), "login_ok")
}

func TestDenialBatchAndShutdown(t *testing.T) {
	path := t.TempDir() + "/queue.db"
	q, e := Open(path, make([]byte, 32), &fake{})
	must(t, e)
	b := &q.store.denied
	var total int
	for range 4000 {
		b.add("origin")
	}
	b.add("anonymous")
	deadline := time.Now().Add(4 * time.Second)
	for total < 4001 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		must(t, q.store.db.QueryRow("SELECT coalesce(sum(total),0) FROM denials").Scan(&total))
	}
	if total != 4001 {
		t.Fatal(total)
	}
	b.add("session")
	must(t, q.Close())
	db, e := queueDB(path, false)
	must(t, e)
	defer db.Close()
	must(t, db.QueryRow("SELECT sum(total) FROM denials").Scan(&total))
	if total != 4002 {
		t.Fatal("lost final batch", total)
	}
}

func TestDisableWithoutAccounts(t *testing.T) {
	ctx := t.Context()
	path := t.TempDir() + "/queue.db"
	must(t, DisableAccess(ctx, path))
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("created missing queue")
	}
	db, e := queueDB(path, true)
	must(t, e)
	if DisableAccess(ctx, path) == nil {
		t.Fatal("accepted empty file")
	}
	_, e = db.Exec(schema + "PRAGMA user_version=2;")
	must(t, e)
	must(t, DisableAccess(ctx, path))
	var v int
	must(t, db.QueryRow("PRAGMA user_version").Scan(&v))
	if v != 2 {
		t.Fatal(v)
	}
	must(t, db.Close())
	must(t, os.WriteFile(path, []byte("damaged queue"), 0600))
	if DisableAccess(ctx, path) == nil {
		t.Fatal("accepted damaged queue")
	}
}
