// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inspect

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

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
		if Snapshot(t.Context(), p, noop) == nil {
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
