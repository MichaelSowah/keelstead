// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"filippo.io/age"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

func acceptUpgrade(Receipt) error { return nil }

func TestInventoryUpgrade(t *testing.T) {
	ctx := t.Context()
	m, d, key, src := workerSource(t)
	if _, err := m.UpgradeInventory(ctx, "", nil, nil); err == nil || !strings.Contains(err.Error(), "site worker --upgrade") {
		t.Fatal(err)
	}
	must(t, m.UpgradeWorkers(ctx))
	must(t, m.SetProcess(ctx, workerDomain, groupRequest("mail", 3)))
	must(t, m.SetProcess(ctx, workerDomain, schedulerProcess()))
	a, stop := labAgent(t, m)
	job := a.success(agent.Request{Operation: "backup", Domain: workerDomain, ExpectedRevision: src.Revision})
	r, _, _ := openBackup(t, m, key, "")
	before := workerRecords(t, m, workerDomain)
	starts := len(d.starts)
	ask, confirm := 0, 0
	changed, err := m.UpgradeInventory(ctx, "", func() (string, error) { ask++; return r.ID, nil }, func(got Receipt) error {
		confirm++
		if got.ID != r.ID || got.ServerID != src.ServerID || got.Scope != "host" {
			t.Fatal(got)
		}
		// A slow operator must not monopolize the writer.
		g, e := waitLock(scaledWait(ctx), m.host.data)
		if e != nil {
			return e
		}
		return g.Close()
	})
	must(t, err)
	if !changed || ask != 1 || confirm != 1 {
		t.Fatal(changed, ask, confirm)
	}
	checkInventoryVersion(t, m, 26)
	data := read(t, m.host.database())
	changed, err = m.UpgradeInventory(ctx, "", nil, nil)
	must(t, err)
	if changed || !bytes.Equal(data, read(t, m.host.database())) {
		t.Fatal("repeat changed inventory")
	}
	must(t, m.UpgradeWorkers(ctx))
	if !reflect.DeepEqual(before, workerRecords(t, m, workerDomain)) || starts != len(d.starts) {
		t.Fatal("processes changed")
	}
	if got := a.wait(job.ID, agent.Success); got.ID != job.ID {
		t.Fatal(got)
	}
	a.success(agent.Request{Operation: "backup"})
	stop()
	checkInventoryVersion(t, m, 26)
	spec := site.Spec{Type: "node", Domain: "new.test", Port: 8080, Health: "/"}
	first, err := m.Create(spec)
	must(t, err)
	again, err := m.Create(spec)
	must(t, err)
	if first.ID == "" || again.ID != first.ID || again.Spec != spec {
		t.Fatal("Node.js registration was not idempotent")
	}
	spec.Port++
	if _, err = m.Create(spec); !errors.Is(err, site.ErrConflict) {
		t.Fatal("conflicting Node.js registration accepted", err)
	}
	// Snapshot and verify a new host backup through the real inventory reader.
	_, manifest, _ := openBackup(t, m, key, "")
	if manifest.Schema != 26 {
		t.Fatal(manifest.Schema)
	}
}

func TestInventoryUpgradeEmpty(t *testing.T) {
	m, key := backupFixture(t)
	must(t, m.UpgradeWorkers(t.Context()))
	r, _, _ := openBackup(t, m, key, "")
	changed, err := m.UpgradeInventory(t.Context(), r.ID, nil, acceptUpgrade)
	must(t, err)
	if !changed {
		t.Fatal("skipped upgrade")
	}
	checkInventoryVersion(t, m, 26)
}

func TestInventoryUpgradeRefusals(t *testing.T) {
	for _, name := range []string{"stale backup", "job after backup", "legacy receipt", "missing ID", "invalid ID", "unknown ID", "site backup", "foreign backup", "bad checksum", "missing archive", "cancel", "no confirmation", "changed receipt", "changed archive", "changed inventory", "journal", "request", "writer", "capture", "racing capture", "racing writer"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			m, key := backupFixture(t)
			_, err := m.Create(site.Spec{Domain: workerDomain, Type: "docker", Port: 80, Health: "/"})
			must(t, err)
			must(t, m.UpgradeWorkers(ctx))
			domain := ""
			if name == "site backup" {
				domain = workerDomain
			}
			r, _, _ := openBackup(t, m, key, domain)
			path := filepath.Join(m.host.backups(), r.ID)
			archive := filepath.Join(path, backup.Archive)
			changeReceipt := func() {
				r.ServerID = uuid.NewString()
				b, e := json.Marshal(r)
				must(t, e)
				must(t, os.WriteFile(filepath.Join(path, "receipt.json"), b, 0600))
			}
			hold := func() {
				a, e := waitLock(asCaller(ctx, agentWriter), m.host.data)
				must(t, e)
				t.Cleanup(func() { a.Close() })
			}
			var finish func() (Receipt, error)
			defer func() {
				if finish != nil {
					_, e := finish()
					must(t, e)
				}
			}()
			pause := func() { finish = slowCapture(t, m, "", workerDomain) }
			prompted := false
			confirm := func(Receipt) error {
				prompted = true
				switch name {
				case "cancel":
					return errors.New("cancelled")
				case "changed receipt":
					changeReceipt()
				case "changed archive":
					data := read(t, archive)
					data[0] ^= 1
					must(t, os.WriteFile(archive, data, 0600))
				case "changed inventory":
					must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
						return db.BeginRequest(uuid.NewString(), "backup", "host", [32]byte{})
					}))
				case "racing capture":
					pause()
				case "racing writer":
					hold()
				default:
					t.Fatal("unexpected prompt")
				}
				return nil
			}
			switch name {
			case "legacy receipt":
				r.InventorySHA256 = ""
				b, e := json.Marshal(r)
				must(t, e)
				must(t, os.WriteFile(filepath.Join(path, "receipt.json"), b, 0600))
				_, e = m.VerifyBackup(r.ID)
				must(t, e)
			case "stale backup":
				stamp, e := os.Stat(m.host.database())
				must(t, e)
				_, err = m.Create(site.Spec{Domain: "new.test", Type: "static", Health: "/"})
				must(t, err)
				must(t, os.Chtimes(m.host.database(), stamp.ModTime(), stamp.ModTime()))
			case "job after backup":
				a, stop := labAgent(t, m)
				a.success(agent.Request{Operation: "backup", Domain: workerDomain})
				stop()
			case "missing ID":
				r.ID = ""
			case "invalid ID":
				r.ID = "../bad"
			case "unknown ID":
				r.ID = uuid.NewString()
			case "foreign backup":
				changeReceipt()
			case "missing archive":
				must(t, os.Remove(archive))
			case "bad checksum":
				must(t, os.WriteFile(archive, []byte("damaged"), 0600))
			case "no confirmation":
				confirm = nil
			case "journal", "request":
				db, e := sql.Open("sqlite", m.host.database())
				must(t, e)
				q := "INSERT INTO jobs(id,operation,target,step) VALUES('x','site.activate','x','draining')"
				if name == "request" {
					q = "INSERT INTO request_journal(id,operation,target) VALUES('x','backup','host')"
				}
				_, e = db.Exec(q)
				must(t, e)
				must(t, db.Close())
			case "writer":
				hold()
			case "capture":
				pause()
			}
			before := read(t, m.host.database())
			changed, err := m.UpgradeInventory(ctx, r.ID, nil, confirm)
			if changed || err == nil {
				t.Fatal("accepted invalid upgrade")
			}
			if (name == "stale backup" || name == "job after backup" || name == "legacy receipt" || name == "changed inventory") && (!strings.Contains(err.Error(), r.ID) || !strings.Contains(err.Error(), "new full backup")) {
				t.Fatal(err)
			}
			if (name == "cancel" || strings.HasPrefix(name, "changed") || strings.HasPrefix(name, "racing")) != prompted {
				t.Fatal("wrong prompt behavior", err)
			}
			checkInventoryVersion(t, m, 25)
			if name != "changed inventory" && !bytes.Equal(before, read(t, m.host.database())) {
				t.Fatal("changed inventory")
			}
		})
	}
}

func TestInventoryUpgradeConcurrent(t *testing.T) {
	m, key := backupFixture(t)
	must(t, m.UpgradeWorkers(t.Context()))
	r, _, _ := openBackup(t, m, key, "")
	type result struct {
		changed bool
		err     error
	}
	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	done := make(chan result, 2)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for range 2 {
		go func() {
			changed, err := m.UpgradeInventory(ctx, r.ID, nil, func(Receipt) error {
				ready <- struct{}{}
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
			done <- result{changed, err}
		}()
	}
	for range 2 {
		select {
		case <-ready:
		case res := <-done:
			t.Fatal(res.err)
		}
	}
	close(release)
	writes := 0
	for range 2 {
		res := <-done
		if res.err != nil && !strings.Contains(res.err.Error(), "inventory upgrade refused") {
			t.Fatal(res.err)
		}
		if res.changed {
			writes++
		}
	}
	if writes != 1 {
		t.Fatal("upgrades", writes)
	}
	checkInventoryVersion(t, m, 26)
	changed, err := m.UpgradeInventory(ctx, "", nil, nil)
	must(t, err)
	if changed {
		t.Fatal("upgraded twice")
	}
}

// A large table rebuild can spill uncommitted pages to disk. SQLite needs
// a writable connection to replay the rollback journal on the next open.
func TestInventoryUpgradeAfterSpill(t *testing.T) {
	if path := os.Getenv("KS_SPILL_FIXTURE"); path != "" {
		db, err := sql.Open("sqlite", path)
		must(t, err)
		_, err = db.Exec(`PRAGMA cache_size=4;
BEGIN;
PRAGMA user_version=26;
CREATE TABLE sites_next AS SELECT * FROM sites;
DROP TABLE sites;
ALTER TABLE sites_next RENAME TO sites;
CREATE TABLE spill(id INTEGER PRIMARY KEY, data BLOB);
WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<80)
INSERT INTO spill SELECT i,zeroblob(8192) FROM n;`)
		must(t, err)
		t.Fatal(syscall.Kill(os.Getpid(), syscall.SIGKILL))
	}
	m, key := backupFixture(t)
	must(t, m.UpgradeWorkers(t.Context()))
	r, _, _ := openBackup(t, m, key, "")
	path := m.host.database()
	cmd := exec.Command(os.Args[0], "-test.run=^TestInventoryUpgradeAfterSpill$")
	cmd.Env = append(os.Environ(), "KS_SPILL_FIXTURE="+path)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("expected SIGKILL, got %v %s", err, out)
	}
	if _, err = os.Stat(path + "-journal"); err != nil {
		t.Fatal(err)
	}
	declined := errors.New("declined")
	changed, err := m.UpgradeInventory(t.Context(), r.ID, nil, func(Receipt) error { return declined })
	if changed || !errors.Is(err, declined) {
		t.Fatal("recovery bypassed confirmation", err)
	}
	checkInventoryVersion(t, m, 25)
	changed, err = m.UpgradeInventory(t.Context(), r.ID, nil, acceptUpgrade)
	must(t, err)
	if !changed {
		t.Fatal("lost pre-commit state")
	}
	checkInventoryVersion(t, m, 26)
}

func TestInventoryUpgradeQueuedBackup(t *testing.T) {
	m, key := backupFixture(t)
	must(t, m.UpgradeWorkers(t.Context()))
	a, stop := labAgent(t, m)
	j := a.success(agent.Request{Operation: "backup"})
	stop()
	r, err := m.VerifyBackup(j.Result)
	must(t, err)
	// The queued host backup's own terminal journal update is allowed.
	if r.InventorySHA256 == "" {
		t.Fatal("missing queued inventory digest")
	}
	if _, err = backup.Verify(bytes.NewReader(plaintext(t, m, key, r)), r.ID); err != nil {
		t.Fatal(err)
	}
	changed, err := m.UpgradeInventory(t.Context(), r.ID, nil, acceptUpgrade)
	must(t, err)
	if !changed {
		t.Fatal("refused current queued backup")
	}
	checkInventoryVersion(t, m, 26)
}

func TestInventoryUpgradeChangeDuringCapture(t *testing.T) {
	for _, mode := range []string{"scheduled", "queued"} {
		t.Run(mode, func(t *testing.T) {
			m, key := backupFixture(t)
			first, err := m.Create(site.Spec{Domain: "a.test", Type: "docker", Port: 80, Health: "/"})
			must(t, err)
			_, err = m.Create(site.Spec{Domain: "z.test", Type: "static", Health: "/"})
			must(t, err)
			must(t, m.UpgradeWorkers(t.Context()))
			// Once the first site is released it can change even though the
			// backup won't publish until the second site's files have been read.
			edited := false
			ctx := agent.WithProgress(t.Context(), func(step string) {
				if step == "copying z.test" && !edited {
					_, e := m.ChangeSettings(first.Domain, map[string]site.Setting{"X": {Value: "after"}})
					must(t, e)
					edited = true
				}
			})
			var r Receipt
			if mode == "scheduled" {
				r, err = m.ScheduledBackup(ctx, first.ServerID, "host", "test")
				must(t, err)
			} else {
				req := agent.Request{Operation: "backup", ID: uuid.NewString()}
				binding, e := m.Bind(req)
				must(t, e)
				outcome := m.Execute(ctx, agent.Job{Binding: binding, ID: req.ID}, req, func() bool { return true })
				if outcome.State != agent.Success {
					t.Fatal(outcome)
				}
				r, err = m.VerifyBackup(outcome.Info)
				must(t, err)
			}
			if !edited {
				t.Fatal("did not exercise overlapping writes")
			}
			if _, err = backup.Verify(bytes.NewReader(plaintext(t, m, key, r)), r.ID); err != nil {
				t.Fatal(err)
			}
			changed, err := m.UpgradeInventory(t.Context(), r.ID, nil, acceptUpgrade)
			if changed || err == nil || !strings.Contains(err.Error(), "new full backup") {
				t.Fatal("accepted stale backup", err)
			}
			checkInventoryVersion(t, m, 25)
			fresh, _, _ := openBackup(t, m, key, "")
			changed, err = m.UpgradeInventory(t.Context(), fresh.ID, nil, acceptUpgrade)
			must(t, err)
			if !changed {
				t.Fatal("fresh backup didn't allow retry")
			}
		})
	}
}

// A retired site makes the backup publish coverage after its own snapshot.
// That write must not make the recovery point look out of date.
func purgeSchemaFixture(t *testing.T) (SiteManager, age.Identity, site.Site) {
	t.Helper()
	m, key := backupFixture(t)
	var err error
	m.host.data, err = filepath.EvalSymlinks(m.host.data)
	must(t, err)
	upgradeForNode(t, m, key)
	r, _, _ := openBackup(t, m, key, "")
	_, err = m.UpgradeInventoryTo(t.Context(), 27, r.ID, nil, acceptUpgrade)
	must(t, err)
	first, err := m.Create(site.Spec{Domain: "a.test", Type: "docker", Port: 80, Health: "/"})
	must(t, err)
	_, err = m.Create(site.Spec{Domain: "z.test", Type: "static", Health: "/"})
	must(t, err)
	gone, err := m.Create(site.Spec{Domain: "gone.test", Type: "static", Health: "/"})
	must(t, err)
	must(t, m.Delete(t.Context(), gone.Domain, Confirmation(gone)))
	return m, key, first
}

func TestInventoryUpgradeRetiredSite(t *testing.T) {
	for _, mode := range []string{"direct", "scheduled", "queued"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			m, key, first := purgeSchemaFixture(t)
			var r Receipt
			var err error
			switch mode {
			case "direct":
				r, err = m.Backup(ctx, "", "test")
			case "scheduled":
				r, err = m.ScheduledBackup(ctx, first.ServerID, "host", "test")
			case "queued":
				a, stop := labAgent(t, m)
				j := a.success(agent.Request{Operation: "backup"})
				a.call("pause", "", nil)
				stop()
				r.ID = j.Result
			}
			must(t, err)
			saved, err := m.VerifyBackup(r.ID)
			must(t, err)
			if mode != "queued" && !reflect.DeepEqual(saved, r) {
				t.Fatal("returned an outdated receipt", r, saved)
			}
			b, err := backup.Verify(bytes.NewReader(plaintext(t, m, key, saved)), r.ID)
			must(t, err)
			if b.Coverage == nil || len(b.Coverage.Targets) != 1 || b.Coverage.Targets[0].Incomplete {
				t.Fatal("retired site isn't covered", b.Coverage)
			}
			db, err := inventory.Open(m.host.database(), true)
			must(t, err)
			must(t, db.VerifyCoverage(ctx, read(t, m.host.key()), archiveProof(&b, saved, b.Coverage.Targets[0], b.Coverage.Digest())))
			must(t, db.Close())
			changed, err := m.UpgradeInventoryTo(ctx, 28, r.ID, nil, acceptUpgrade)
			must(t, err)
			if !changed {
				t.Fatal("refused current backup")
			}
			checkInventoryVersion(t, m, 28)
		})
	}
}

func TestInventoryUpgradeRetiredSiteStale(t *testing.T) {
	for _, mode := range []string{"during direct", "during scheduled", "during queued", "after"} {
		t.Run(mode, func(t *testing.T) {
			m, _, first := purgeSchemaFixture(t)
			edited := false
			edit := func() {
				_, err := m.ChangeSettings(first.Domain, map[string]site.Setting{"X": {Value: "after"}})
				must(t, err)
				edited = true
			}
			ctx := agent.WithProgress(t.Context(), func(step string) {
				if step == "copying z.test" && !edited && mode != "after" {
					edit()
				}
			})
			var r Receipt
			var err error
			switch mode {
			case "during scheduled":
				r, err = m.ScheduledBackup(ctx, first.ServerID, "host", "test")
			case "during queued":
				req := agent.Request{Operation: "backup", ID: uuid.NewString()}
				binding, e := m.Bind(req)
				must(t, e)
				outcome := m.Execute(ctx, agent.Job{Binding: binding, ID: req.ID}, req, func() bool { return true })
				if outcome.State != agent.Success {
					t.Fatal(outcome)
				}
				r.ID = outcome.Info
			default:
				r, err = m.Backup(ctx, "", "test")
			}
			must(t, err)
			if mode == "after" {
				edit()
			}
			if !edited {
				t.Fatal("inventory didn't change")
			}
			changed, err := m.UpgradeInventoryTo(t.Context(), 28, r.ID, nil, acceptUpgrade)
			if changed || err == nil || !strings.Contains(err.Error(), "new full backup") {
				t.Fatal("accepted stale backup", err)
			}
			checkInventoryVersion(t, m, 27)
			fresh, err := m.Backup(t.Context(), "", "test")
			must(t, err)
			changed, err = m.UpgradeInventoryTo(t.Context(), 28, fresh.ID, nil, acceptUpgrade)
			must(t, err)
			if !changed {
				t.Fatal("fresh backup didn't allow retry")
			}
		})
	}
}
