// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
)

// Kill a real SQLite writer after creating a journal. With cache spilling
// disabled the header stays zero. A tiny cache instead forces hot pages.
func TestInventoryRecoveryCrash(t *testing.T) {
	const fixture = "KEELSTEAD_RECOVERY_CRASH"
	if path := os.Getenv(fixture); path != "" {
		if !strings.Contains(path, t.Name()) {
			t.Fatal("expected disposable fixture")
		}
		u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw"}
		db, err := sql.Open("sqlite", u.String())
		must(t, err)
		defer db.Close()
		db.SetMaxOpenConns(1)
		pragma := "PRAGMA cache_spill=OFF"
		if os.Getenv(fixture+"_HOT") == "true" {
			pragma = "PRAGMA cache_size=2"
		}
		dirty := "UPDATE control SET paused=1-paused"
		if filepath.Base(path) == "keelstead.db" {
			dirty = "DELETE FROM purge_audit"
		}
		_, err = db.Exec(pragma + "; BEGIN IMMEDIATE; " + dirty + "; CREATE TABLE interrupted(value BLOB); INSERT INTO interrupted VALUES(zeroblob(65536))")
		must(t, err)
		killCrashChild()
	}
	crashChild(t, os.Geteuid())
	ctx := t.Context()
	x, key := purgeLab(t)
	m := x.manager
	s := retiredStatic(t, x)
	archive, _, _ := openBackup(t, m, key, "")
	p, err := x.check(ctx, s.ID, archive.ID)
	must(t, err)
	killAt(t, x, s.ID, p, "after:isolate")
	before := purgeStatusAfterKill(t, m, s.ID)
	if !before.Started || before.ID != p.State.ID || before.Finished != "" {
		t.Fatal(before)
	}
	queue := filepath.Join(m.host.data, "queue.db")
	for _, kind := range []string{coldDB, hotDB} {
		var journals []string
		for _, path := range []string{queue, m.host.database()} {
			cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
			cmd.Env = append(os.Environ(), fixture+"="+path, fixture+"_HOT="+strconv.FormatBool(kind == hotDB))
			b, e := cmd.CombinedOutput()
			if e == nil || cmd.ProcessState == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("child %v %s", e, b)
			}
			j := read(t, path+"-journal")
			if len(j) == 0 || (j[0] == 0) != (kind == coldDB) {
				t.Fatalf("%s expected %s", path, kind)
			}
			journals = append(journals, string(j))
			begun := time.Now()
			if _, e = x.check(ctx, s.ID, archive.ID); e == nil || !strings.Contains(e.Error(), filepath.Base(path)+": database sidecar present") || time.Since(begun) > 4*time.Second {
				t.Fatal(e, time.Since(begun))
			}
			begun = time.Now()
			if _, e = x.confirm(ctx, s.ID, p.Token, func(PurgeCheck) error { return nil }); e == nil || !strings.Contains(e.Error(), "sidecar") || time.Since(begun) > 4*time.Second {
				t.Fatal(e, time.Since(begun))
			}
		}
		begun := time.Now()
		if _, err = m.PurgeStatus(ctx, s.ID); err == nil || !strings.Contains(err.Error(), "sidecar") || time.Since(begun) > 4*time.Second {
			t.Fatal(err, time.Since(begun)) // It must not wait for a journal.
		}
		for i, path := range []string{queue, m.host.database()} {
			if string(read(t, path+"-journal")) != journals[i] {
				t.Fatal("inspection changed journal")
			}
		}
		var report bytes.Buffer
		must(t, m.RecoverInventory(ctx, &report))
		if strings.Count(report.String(), kind) != 2 {
			t.Fatal(report.String())
		}
		after, e := m.PurgeStatus(ctx, s.ID)
		must(t, e)
		if !reflect.DeepEqual(before, after) {
			t.Fatal("purge advanced during recovery")
		}
		resume, e := x.check(ctx, s.ID, archive.ID)
		must(t, e)
		if resume.Token == "" || !reflect.DeepEqual(after, resume.State) {
			t.Fatal("wrong resume checkpoint")
		}
		db, e := sql.Open("sqlite", queue)
		must(t, e)
		var paused int
		must(t, db.QueryRow("SELECT paused FROM control").Scan(&paused))
		must(t, db.Close())
		if paused != 0 {
			t.Fatal("queue change survived crash")
		}
	}
}

// After the recovery SQLite has cleared every journal, so a new one is refused
// without a wait.
func TestInventoryRecoveryFinish(t *testing.T) {
	x, _ := purgeLab(t)
	path := x.manager.host.database()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "other"))
	must(t, err)
	defer db.Close()
	tx, err := db.Begin()
	must(t, err)
	must(t, os.WriteFile(path+"-journal", nil, 0600))
	time.AfterFunc(500*time.Millisecond, func() { os.Remove(path + "-journal") })
	r := recoveryFile{path: path, kind: cleanDB, tx: tx}
	if err = r.finish(t.Context()); err == nil || !strings.Contains(err.Error(), "sidecar") {
		t.Fatal(err)
	}
}

func TestInventoryRecoveryGuard(t *testing.T) {
	x, _ := purgeLab(t)
	m := x.manager
	path := m.host.database()
	q := filepath.Join(m.host.data, "queue.db")
	ctx := t.Context()
	must(t, os.WriteFile(path+"-journal", nil, 0600))
	must(t, m.RecoverInventory(ctx, io.Discard))
	before, queue := read(t, path), read(t, q)
	must(t, m.RecoverInventory(ctx, io.Discard))
	if !bytes.Equal(before, read(t, path)) || !bytes.Equal(queue, read(t, q)) {
		t.Fatal("clean recovery wrote to database")
	}
	for _, suffix := range []string{"-wal", "-shm", "-unexpected", "-journal", "link", "hardlink", "unsafe", "layout", "version", "inventory-version", "foreign-key", "header", "restore"} {
		t.Run(suffix, func(t *testing.T) {
			x, _ := purgeLab(t)
			m := x.manager
			path, q := m.host.database(), filepath.Join(m.host.data, "queue.db")
			j := q + "-journal"
			switch suffix {
			case "link":
				must(t, os.Symlink(path, j))
			case "hardlink":
				must(t, os.Link(path, j))
			case "unsafe":
				must(t, os.WriteFile(j, nil, 0644))
				must(t, os.Chmod(j, 0644))
			case "header":
				b := read(t, q)
				b[18] = 2
				must(t, os.WriteFile(q, b, 0600))
			case "restore":
				must(t, os.WriteFile(m.host.restoreMarker(), nil, 0600))
			case "layout", "version", "inventory-version", "foreign-key":
				target, change := q, "CREATE TABLE unexpected(x)"
				if suffix == "version" {
					change = "PRAGMA user_version=3"
				}
				if suffix == "inventory-version" {
					target, change = path, fmt.Sprintf("PRAGMA user_version=%d", inventory.NewestVersion+1)
				}
				if suffix == "foreign-key" {
					target = path
					change = "INSERT INTO purge_resources VALUES('missing',0,'inventory',printf('%064d',0),'planned')"
				}
				db, err := sql.Open("sqlite", target)
				must(t, err)
				_, err = db.Exec(change)
				must(t, err)
				must(t, db.Close())
			default:
				must(t, os.WriteFile(q+suffix, []byte("unexpected"), 0600))
			}
			journal := []byte{0, 1, 2}
			must(t, os.WriteFile(path+"-journal", journal, 0600))
			before := read(t, path)
			if err := m.RecoverInventory(t.Context(), io.Discard); err == nil {
				t.Fatal("accepted invalid state")
			} else if suffix == "inventory-version" && !strings.Contains(err.Error(), fmt.Sprintf("unsupported inventory schema %d for recovery", inventory.NewestVersion+1)) {
				t.Fatal(err)
			}
			if !bytes.Equal(before, read(t, path)) || !bytes.Equal(journal, read(t, path+"-journal")) {
				t.Fatal("modified inventory on refusal")
			}
		})
	}
}

func TestInventoryRecoveryBusyQueue(t *testing.T) {
	x, _ := purgeLab(t)
	m := x.manager
	q := filepath.Join(m.host.data, "queue.db")
	db, err := sql.Open("sqlite", q)
	must(t, err)
	defer db.Close()
	tx, err := db.Begin()
	must(t, err)
	defer tx.Rollback()
	_, err = tx.Exec("UPDATE control SET paused=1-paused")
	must(t, err)
	pending := m.host.database() + "-journal"
	must(t, os.WriteFile(pending, nil, 0600))
	if err = m.RecoverInventory(t.Context(), io.Discard); err == nil || !strings.Contains(err.Error(), "queue.db: reserve SQLite writer") {
		t.Fatal(err)
	}
	if _, err = os.Stat(pending); err != nil {
		t.Fatal("cleared journal despite active queue writer", err)
	}
	must(t, tx.Rollback())
	must(t, m.RecoverInventory(t.Context(), io.Discard))
}

func TestInventoryRecoveryEvidence(t *testing.T) {
	ctx := t.Context()
	x, key := purgeLab(t)
	s := retiredStatic(t, x)
	a, _, _ := openBackup(t, x.manager, key, "")
	p, err := x.check(ctx, s.ID, a.ID)
	must(t, err)
	_, err = x.confirm(ctx, s.ID, p.Token, approvePurge)
	must(t, err)
	r := recoveryFile{path: x.manager.host.database(), check: inventory.CheckRecoveryLayout}
	for _, stmt := range []string{"UPDATE purge_completions SET resource_count=resource_count+1", "UPDATE purge_coverage SET archive_size=archive_size+1"} {
		release, err := r.reserve(ctx)
		must(t, err)
		q := inspect.Queries(r.tx)
		before, err := r.recoveryState(ctx, q, inventory.PurgeSchemaVersion)
		must(t, err)
		_, err = r.tx.ExecContext(ctx, stmt)
		must(t, err)
		after, err := r.recoveryState(ctx, q, inventory.PurgeSchemaVersion)
		release()
		must(t, err)
		if before.records == after.records {
			t.Fatalf("digest missed %s", stmt)
		}
	}
}

// The digest covers what the commands that create files did, without what they
// printed.
func TestInventoryRecoveryFileRuns(t *testing.T) {
	h := newFilesLab(t)
	r := commitOf(t, h.SiteManager, "one")
	r.Tree.Commands = cacheCommands
	h.deploy(r)
	f := recoveryFile{path: h.host.database(), check: inventory.CheckRecoveryLayout}
	for stmt, seen := range map[string]bool{
		"UPDATE file_command_runs SET exit_code=1 WHERE number=1":         true,
		"UPDATE file_command_runs SET command='php two' WHERE number=1":   true,
		"DELETE FROM file_command_runs WHERE number=2":                    true,
		"UPDATE file_command_runs SET output='text',cut=1 WHERE number=1": false,
	} {
		release, err := f.reserve(t.Context())
		must(t, err)
		q := inspect.Queries(f.tx)
		before, err := f.recoveryState(t.Context(), q, inventory.FilesSchemaVersion)
		must(t, err)
		done, err := f.tx.ExecContext(t.Context(), stmt)
		must(t, err)
		if n, _ := done.RowsAffected(); n != 1 {
			t.Fatal(stmt, n)
		}
		after, err := f.recoveryState(t.Context(), q, inventory.FilesSchemaVersion)
		release()
		must(t, err)
		if (before.records != after.records) != seen {
			t.Error(stmt)
		}
	}
}
