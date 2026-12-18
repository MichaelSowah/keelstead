// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// Exercise the same inventory snapshot format as whole-host backup.
func nodeFixture(t *testing.T, version int) (*Store, string) {
	t.Helper()
	s, prod := workerInventory(t, min(version, 24))
	_, err := s.db.Exec("UPDATE jobs SET step='complete',finished_at=CURRENT_TIMESTAMP WHERE operation='init'")
	workerCheck(t, err)
	if version >= 22 {
		for _, kind := range []string{"php", "go", "static", "proxy"} {
			spec := site.Spec{Type: kind, Domain: kind + ".test", Health: "/"}
			if !spec.Direct() {
				spec.Port = 8080
			}
			_, err := s.Register(prod.ServerID, spec)
			workerCheck(t, err)
		}
		_, err := s.RegisterStaging(prod, "stage.test")
		workerCheck(t, err)
		old, err := s.Register(prod.ServerID, site.Spec{Type: "static", Domain: "old.test", Health: "/"})
		workerCheck(t, err)
		r, err := s.BeginRetirement(old)
		workerCheck(t, err)
		workerCheck(t, s.Archive(r))
	}
	if version == 25 {
		workerCheck(t, s.UpgradeWorkers())
		ps, err := s.Processes(prod)
		workerCheck(t, err)
		for _, p := range ps {
			if p.Role == "worker" {
				workerCheck(t, s.ResizeWorker(prod, p, 4))
				p.Replicas = 4
				workerCheck(t, s.ResizeWorker(prod, p, 3)) // slot four still draining
			}
		}
		// Include objects owned by sites and other objects referring to
		// it. A DROP with enforcement on would delete these child rows.
		_, err = s.db.Exec(`
CREATE TABLE site_notes(id TEXT REFERENCES sites(id) ON DELETE CASCADE) STRICT;
INSERT INTO site_notes SELECT id FROM sites;
CREATE VIEW site_names AS SELECT domain FROM sites;
CREATE INDEX live_domain ON sites(domain) WHERE domain NOT LIKE '@%';
CREATE TRIGGER prevent_rename BEFORE UPDATE OF domain ON sites BEGIN SELECT RAISE(ABORT,'rename'); END;
UPDATE sites SET rowid=rowid+100 WHERE domain='stage.test';`)
		workerCheck(t, err)
	}
	path := filepath.Join(t.TempDir(), "inventory.db")
	workerCheck(t, s.Snapshot(t.Context(), path))
	copy, err := Open(path, false)
	workerCheck(t, err)
	t.Cleanup(func() { copy.Close() })
	checkNodeVersion(t, copy.db, version)
	return copy, path
}

func checkNodeVersion(t *testing.T, db *sql.DB, want int) {
	t.Helper()
	var version, foreign, legacy, violations int
	var integrity string
	for q, dest := range map[string]any{
		"PRAGMA user_version":                           &version,
		"PRAGMA foreign_keys":                           &foreign,
		"PRAGMA legacy_alter_table":                     &legacy,
		"PRAGMA integrity_check":                        &integrity,
		"SELECT count(*) FROM pragma_foreign_key_check": &violations,
	} {
		workerCheck(t, db.QueryRow(q).Scan(dest))
	}
	if version != want || foreign != 1 || legacy != 0 || integrity != "ok" || violations != 0 {
		t.Fatalf("schema %d (want %d), foreign_keys %d, legacy %d, integrity %q, violations %d", version, want, foreign, legacy, integrity, violations)
	}
}

type inventoryContents struct {
	objects map[string]string
	tables  map[string][][]any
}

// Compare SQLite values with their original types, including BLOBs, NULLs
// and rowids. Ignore only physical page allocation and schema row order.
func inventoryRows(t *testing.T, db *sql.DB) inventoryContents {
	t.Helper()
	c := inventoryContents{map[string]string{}, map[string][][]any{}}
	rows, err := db.Query("SELECT type,name,tbl_name,coalesce(sql,'') FROM sqlite_schema")
	workerCheck(t, err)
	for rows.Next() {
		var kind, name, owner, ddl string
		workerCheck(t, rows.Scan(&kind, &name, &owner, &ddl))
		c.objects[kind+"/"+owner+"/"+name] = ddl
		if kind == "table" {
			c.tables[name] = nil
		}
	}
	workerCheck(t, rows.Err())
	workerCheck(t, rows.Close())
	for name := range c.tables {
		rows, err := db.Query(`SELECT rowid,* FROM "` + strings.ReplaceAll(name, `"`, `""`) + `" ORDER BY rowid`)
		workerCheck(t, err)
		names, err := rows.Columns()
		workerCheck(t, err)
		for rows.Next() {
			values := make([]any, len(names))
			ptr := make([]any, len(values))
			for i := range values {
				ptr[i] = &values[i]
			}
			workerCheck(t, rows.Scan(ptr...))
			c.tables[name] = append(c.tables[name], values)
		}
		workerCheck(t, rows.Err())
		workerCheck(t, rows.Close())
	}
	return c
}

func TestNodeSchema(t *testing.T) {
	for _, v := range []int{1, 22, 24, 25} {
		t.Run(fmt.Sprint(v), func(t *testing.T) {
			s, path := nodeFixture(t, v)
			// Establish the baseline using the released prerequisite
			// migrations on a separate copy of the exact same input.
			controlPath := filepath.Join(t.TempDir(), "control.db")
			body, err := os.ReadFile(path)
			workerCheck(t, err)
			workerCheck(t, os.WriteFile(controlPath, body, 0600))
			control, err := Open(controlPath, false)
			workerCheck(t, err)
			defer control.Close()
			workerCheck(t, control.UpgradeWorkers())
			want := inventoryRows(t, control.db)
			const table = "table/sites/sites"
			// SQLite quotes the destination identifier on RENAME. Require
			// exact SQL everywhere else, including every child reference.
			want.objects[table] = strings.Replace(want.objects[table], "CREATE TABLE sites (", `CREATE TABLE "sites" (`, 1)
			want.objects[table] = strings.Replace(want.objects[table], "'static','proxy'))", "'static','proxy','node'))", 1)
			if v < 25 {
				before := inventoryRows(t, s.db)
				if err := s.UpgradeNodeSchema(t.Context()); err == nil {
					t.Fatal("silently upgraded worker tables")
				}
				checkNodeVersion(t, s.db, v)
				if !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
					t.Fatal("changed old schema")
				}
				workerCheck(t, s.UpgradeWorkers())
			}
			workerCheck(t, s.UpgradeNodeSchema(t.Context()))
			workerCheck(t, s.UpgradeWorkers())
			workerCheck(t, s.UpgradeNodeSchema(t.Context()))
			checkNodeVersion(t, s.db, 26)
			got := inventoryRows(t, s.db)
			if !reflect.DeepEqual(want.tables, got.tables) {
				t.Fatal("inventory rows changed")
			}
			if !reflect.DeepEqual(want.objects, got.objects) {
				for k, ddl := range want.objects {
					if got.objects[k] != ddl {
						t.Errorf("%s: want %q, got %q", k, ddl, got.objects[k])
					}
				}
				t.Fatal("schema objects differ")
			}
			if v == 25 {
				var n int
				workerCheck(t, s.db.QueryRow("SELECT count(*) FROM site_names WHERE domain LIKE '@%'").Scan(&n))
				if n != 1 || len(got.tables["worker_replicas"]) != 4 || len(got.tables["suspended_processes"]) != 2 {
					t.Fatal("incomplete fixture")
				}
				workerCheck(t, s.db.QueryRow("SELECT count(*) FROM worker_replicas WHERE slot=4 AND draining=1").Scan(&n))
				if n != 1 {
					t.Fatal("lost draining slot")
				}
			}
			const add = `INSERT INTO sites(id,server_id,domain,health,type,port) SELECT 'new',id,'new.test','/',?,8080 FROM server`
			if _, err := s.db.Exec(add, "other"); err == nil || !strings.Contains(err.Error(), "CHECK") {
				t.Fatal("unknown type", err)
			}
			_, err = s.db.Exec(add, "node")
			workerCheck(t, err)
			workerCheck(t, s.Close())
			for _, ro := range []bool{true, false} {
				db, err := Open(path, ro)
				workerCheck(t, err)
				checkNodeVersion(t, db.db, 26)
				workerCheck(t, db.Close())
			}
		})
	}
}

func TestNodeSchemaRollback(t *testing.T) {
	s, _ := nodeFixture(t, 25)
	before := inventoryRows(t, s.db)
	refused := errors.New("interrupted before commit")
	err := prepareNodeSchema(t.Context(), s.db, func() error { return refused })
	if !errors.Is(err, refused) {
		t.Fatal(err)
	}
	checkNodeVersion(t, s.db, 25)
	if !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("partial migration")
	}
	if _, err = s.db.Exec("INSERT INTO site_notes VALUES('missing')"); err == nil {
		t.Fatal("foreign keys disabled")
	}
	_, err = s.db.Exec("CREATE TABLE sites_next(id TEXT)")
	workerCheck(t, err)
	if prepareNodeSchema(t.Context(), s.db, nil) == nil {
		t.Fatal("ignored DDL failure")
	}
	checkNodeVersion(t, s.db, 25)
}

func TestNodeSchemaRejectsBrokenReference(t *testing.T) {
	s, _ := nodeFixture(t, 25)
	// Simulate an orphan inherited from an older snapshot.
	_, err := s.db.Exec("PRAGMA foreign_keys=OFF; INSERT INTO site_notes VALUES('missing'); PRAGMA foreign_keys=ON")
	workerCheck(t, err)
	before := inventoryRows(t, s.db)
	err = prepareNodeSchema(t.Context(), s.db, nil)
	if err == nil || !strings.Contains(err.Error(), "foreign_key_check") {
		t.Fatal("expected a foreign key check failure", err)
	}
	if !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("changed an invalid source inventory")
	}
	_, err = s.db.Exec("DELETE FROM site_notes WHERE id='missing'")
	workerCheck(t, err)
	checkNodeVersion(t, s.db, 25)
}

func TestNodeSchemaCrash(t *testing.T) {
	if path := os.Getenv("KEELSTEAD_TEST_NODE_DB"); path != "" {
		s, err := Open(path, false)
		workerCheck(t, err)
		kill := func() error { return syscall.Kill(os.Getpid(), syscall.SIGKILL) }
		if os.Getenv("KEELSTEAD_TEST_KILL") == "before" {
			t.Fatal(prepareNodeSchema(t.Context(), s.db, kill))
		}
		workerCheck(t, s.UpgradeNodeSchema(t.Context()))
		t.Fatal(kill())
	}
	for _, point := range []string{"before", "after"} {
		t.Run(point, func(t *testing.T) {
			s, path := nodeFixture(t, 25)
			before := inventoryRows(t, s.db)
			workerCheck(t, s.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestNodeSchemaCrash$")
			cmd.Env = append(os.Environ(), "KEELSTEAD_TEST_NODE_DB="+path, "KEELSTEAD_TEST_KILL="+point)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("expected SIGKILL, got %v %s", err, out)
			}
			reopened, err := Open(path, false)
			workerCheck(t, err)
			defer reopened.Close()
			want := 25
			if point == "after" {
				want = 26
			}
			checkNodeVersion(t, reopened.db, want)
			if !reflect.DeepEqual(before.tables, inventoryRows(t, reopened.db).tables) {
				t.Fatal("data changed after SIGKILL")
			}
			workerCheck(t, reopened.UpgradeNodeSchema(t.Context()))
			checkNodeVersion(t, reopened.db, 26)
		})
	}
}

func TestNodeSchemaRejectsWrongLayout(t *testing.T) {
	for _, sql := range []string{"PRAGMA user_version=26", "DROP VIEW processes", "ALTER TABLE sites ADD COLUMN extra TEXT"} {
		s, path := nodeFixture(t, 25)
		_, err := s.db.Exec(sql)
		workerCheck(t, err)
		before := inventoryRows(t, s.db)
		if _, err = s.NodeUpgradeState(); err == nil {
			t.Fatal("accepted", sql)
		}
		if err = s.UpgradeNodeSchema(t.Context()); err == nil {
			t.Fatal("upgraded", sql)
		}
		if !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
			t.Fatal("changed incompatible inventory")
		}
		if sql == "PRAGMA user_version=26" {
			workerCheck(t, s.Close())
			for _, ro := range []bool{true, false} {
				if db, e := Open(path, ro); e == nil {
					db.Close()
					t.Fatal("accepted relabelled database")
				}
			}
		}
	}
}
