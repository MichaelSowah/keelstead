// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inspect

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/testutil"
)

func TestSnapshotReadOnly(t *testing.T) {
	testutil.RequireInspector(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "db")
	before := func() []byte {
		b, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	noop := func(Reader, int) error { return nil }
	if Snapshot(t.Context(), p, noop) == nil {
		t.Fatal("created missing database")
	}
	db, e := sql.Open("sqlite", p)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("CREATE TABLE t(v); PRAGMA user_version=1"); e != nil {
		t.Fatal(e)
	}
	db.Close()
	if e = os.Chmod(p, 0600); e != nil {
		t.Fatal(e)
	}
	b := before()
	e = Snapshot(t.Context(), p, func(r Reader, v int) error {
		if v != 1 {
			t.Fatal(v)
		}
		for _, q := range []string{"PRAGMA query_only=OFF", "PRAGMA journal_mode(WAL)", "SELECT 1; PRAGMA query_only=0", "WITH data AS (SELECT 1) DELETE FROM t RETURNING v", "ATTACH ':memory:' AS other", "CREATE TEMP TABLE temp1(x)"} {
			if _, err := r.QueryContext(t.Context(), q); err == nil {
				t.Fatal(q)
			}
			if err := r.QueryRowContext(t.Context(), q).Scan(new(int)); err != (refusal{}) {
				t.Fatal(q, err)
			}
		}
		for _, q := range []string{"PRAGMA query_only", "WITH data AS (SELECT 1) SELECT * FROM data"} {
			var n int
			if err := r.QueryRowContext(t.Context(), q).Scan(&n); err != nil || n != 1 {
				t.Fatal(q, n, err)
			}
		}
		// Independent file-level check using private test access.
		tx := r.source.(*sql.Tx)
		for _, q := range []string{"INSERT INTO t VALUES(1)", "CREATE TEMP TABLE surprise(v)"} {
			if _, e = tx.Exec(q); e == nil {
				t.Fatal(q)
			}
		}
		if _, e = tx.Exec("PRAGMA query_only=OFF"); e != nil {
			t.Fatal(e)
		}
		if _, e = tx.Exec("INSERT INTO t VALUES(2)"); e == nil {
			t.Fatal("not mode=ro")
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(b, before()) {
		t.Fatal("database changed")
	}
	for _, ext := range []string{"-journal", "-wal", "-shm"} {
		if e = os.WriteFile(p+ext, []byte("preserve"), 0600); e != nil {
			t.Fatal(e)
		}
		if Snapshot(AtOnce(t.Context()), p, noop) == nil {
			t.Fatal(ext)
		}
		if x, _ := os.ReadFile(p + ext); string(x) != "preserve" {
			t.Fatal("changed sidecar")
		}
		os.Remove(p + ext)
	}
	if e = Snapshot(t.Context(), p, func(Reader, int) error {
		if err := os.Rename(p, p+".original"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0600); err != nil {
			t.Fatal(err)
		}
		return nil
	}); e == nil {
		t.Fatal("accepted replacement database")
	}
	if e = os.Rename(p+".original", p); e != nil {
		t.Fatal(e)
	}
	b[18] = 2
	b[19] = 2
	if e = os.WriteFile(p, b, 0600); e != nil {
		t.Fatal(e)
	}
	if Snapshot(t.Context(), p, noop) == nil {
		t.Fatal("WAL")
	}
	files, e := os.ReadDir(dir)
	if e != nil || len(files) != 1 {
		t.Fatal(files, e)
	}
}

// The agent may write to its queue while a reader holds it. SQLite keeps that
// writer waiting until the reader is done, so its journal is still there then.
func TestSnapshotWriterBehind(t *testing.T) {
	testutil.RequireInspector(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "db")
	db, err := sql.Open("sqlite", p+"?_pragma=busy_timeout(3000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE t(v)"); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(p, 0600); err != nil {
		t.Fatal(err)
	}
	wrote := make(chan error, 1)
	err = Snapshot(t.Context(), p, func(r Reader, _ int) error {
		go func() { _, e := db.Exec("INSERT INTO t VALUES(1)"); wrote <- e }()
		for range 1000 {
			if _, e := os.Lstat(p + "-journal"); e == nil {
				return nil
			}
			time.Sleep(time.Millisecond)
		}
		return errors.New("no write began")
	})
	if e := <-wrote; err != nil || e != nil {
		t.Fatal(err, e)
	}

	// The journal of a killed writer stays, and the reader says so.
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	err = Snapshot(ctx, p, func(Reader, int) error { return os.WriteFile(p+"-journal", nil, 0600) })
	if err == nil || err.Error() != "database sidecar present; retry after work settles" {
		t.Fatal(err)
	}
	if err = os.Remove(p + "-journal"); err != nil {
		t.Fatal(err)
	}
}

// A write that is just ending when a reader comes is no reason to refuse. A
// journal that stays is, after a while.
func TestSnapshotWriterAhead(t *testing.T) {
	testutil.RequireInspector(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE t(v)"); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(p, 0600); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("INSERT INTO t VALUES(1)"); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(p + "-journal"); err != nil {
		t.Fatal(err)
	}
	noop := func(Reader, int) error { return nil }
	begun := time.Now()
	if err = Snapshot(AtOnce(t.Context()), p, noop); !errors.Is(err, errSidecar) || time.Since(begun) > time.Second {
		t.Fatal(err, time.Since(begun))
	}
	wrote := make(chan error, 1)
	go func() { time.Sleep(200 * time.Millisecond); wrote <- tx.Commit() }()
	rows := 0
	err = Snapshot(t.Context(), p, func(r Reader, _ int) error {
		return r.QueryRowContext(t.Context(), "SELECT count(*) FROM t").Scan(&rows)
	})
	if e := <-wrote; err != nil || e != nil || rows != 1 {
		t.Fatal(err, e, rows)
	}

	const want = "db: database sidecar present; retry after work settles"
	if err = os.WriteFile(p+"-journal", nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	begun = time.Now()
	if err = Snapshot(ctx, p, noop); err == nil || err.Error() != want || time.Since(begun) > 2*time.Second {
		t.Fatal(err, time.Since(begun))
	}
	begun = time.Now()
	if err = Snapshot(t.Context(), p, noop); err == nil || err.Error() != want || time.Since(begun) < settleTime || time.Since(begun) > 2*settleTime {
		t.Fatal(err, time.Since(begun))
	}
	// Nothing else gets better with time.
	if err = os.Remove(p + "-journal"); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(p, 0644); err != nil {
		t.Fatal(err)
	}
	begun = time.Now()
	if err = Snapshot(t.Context(), p, noop); err == nil || errors.Is(err, errSidecar) || time.Since(begun) > time.Second {
		t.Fatal(err, time.Since(begun))
	}
}
