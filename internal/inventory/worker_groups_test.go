// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

func workerCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Build actual older schemas, including inventories that never dispatched a job.
func workerInventory(t *testing.T, version int) (*Store, site.Site) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "inventory.db")
	workerCheck(t, os.WriteFile(path, nil, 0600))
	s, err := Open(path, false)
	workerCheck(t, err)
	t.Cleanup(func() { s.Close() })
	workerCheck(t, createFirst(s, "ubuntu-24.04", "recipient", ""))
	if version == 1 {
		return s, site.Site{}
	}
	h, err := s.Server()
	workerCheck(t, err)
	item, err := s.Register(h.ID, site.Spec{Domain: "example.test", Type: "docker", Port: 8080, Health: "/"})
	workerCheck(t, err)
	v, err := s.schemaVersion()
	workerCheck(t, err)
	tx, err := s.db.Begin()
	workerCheck(t, err)
	defer tx.Rollback()
	workerCheck(t, upgrade(tx, v))
	for i, ddl := range []string{cloneSchema, stagingSchema, promotionSchema, processSchema, schedulerSchema, restoreSchema, requestSchema} {
		if i+17 > version {
			break
		}
		_, err = tx.Exec(ddl)
		workerCheck(t, err)
	}
	if version == 24 {
		workerCheck(t, upgradeRequests(tx, 23))
	}
	if version >= 20 {
		_, err = tx.Exec(`INSERT INTO processes VALUES(?,'worker',?,'["work","a b"]',57,?,?)`, item.ID, uuid.NewString(), version != 22, version == 22 || version == 23)
		workerCheck(t, err)
	}
	if version >= 21 {
		_, err = tx.Exec(`INSERT INTO processes VALUES(?,'scheduler',?,'["schedule"]',30,1,0)`, item.ID, uuid.NewString())
		workerCheck(t, err)
	}
	if version >= 22 {
		_, err = tx.Exec("INSERT INTO suspended_processes SELECT * FROM processes")
		workerCheck(t, err)
	}
	if version >= 23 {
		_, err = tx.Exec("INSERT INTO request_journal(id,operation,target,state) VALUES('old','backup','host','succeeded')")
		workerCheck(t, err)
	}
	workerCheck(t, tx.Commit())
	// Processes only reads records for deployed production environments.
	item.EnvironmentName = "production"
	item.ApplicationID = item.ID
	item.Revision = 1
	item.Active.ID = "active"
	return s, item
}

func TestWorkerInventoryUpgrade(t *testing.T) {
	for _, version := range []int{1, 19, 20, 21, 22, 23, 24} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			s, item := workerInventory(t, version)
			original, err := s.Processes(item)
			workerCheck(t, err)
			v, err := s.BackupSchema()
			workerCheck(t, err)
			if v != version {
				t.Fatal(v)
			}
			workerCheck(t, s.UpgradeWorkers())
			workerCheck(t, s.UpgradeWorkers())
			v, err = s.BackupSchema()
			workerCheck(t, err)
			if v != 25 {
				t.Fatal(v)
			}
			got, err := s.Processes(item)
			workerCheck(t, err)
			if len(got) != len(original) {
				t.Fatal(got, original)
			}
			for i, p := range original {
				if p.Role == "worker" {
					p.GroupID, p.Group, p.Slot, p.Legacy, p.Replicas = p.Generation, "default", 1, true, 1
					p.Peers = got[i].Peers
				}
				if !reflect.DeepEqual(p, got[i]) {
					t.Fatal(p, got[i])
				}
			}
			if version >= 23 {
				old, err := s.PriorRequest("old")
				workerCheck(t, err)
				if old.State != "succeeded" {
					t.Fatal(old)
				}
			}
			workerCheck(t, s.BeginRequest(uuid.NewString(), "backup", "host", [32]byte{1}))
			workerCheck(t, s.FinishRequest("succeeded", "receipt"))
			var n int
			workerCheck(t, s.db.QueryRow("SELECT count(*) FROM pragma_foreign_key_check").Scan(&n))
			if n != 0 {
				t.Fatal(n)
			}
			if version < 20 {
				return
			}
			tx, err := s.db.Begin()
			workerCheck(t, err)
			defer tx.Rollback()
			workerCheck(t, suspendProcesses(tx, 25))
			workerCheck(t, tx.Commit())
			// The fixture saved the same generation before the upgrade.
			// Re-suspending it must not duplicate that definition.
			want := 1
			workerCheck(t, s.db.QueryRow(`SELECT count(*) FROM suspended_processes WHERE role='worker' AND group_name='default' AND replicas=1 AND group_id=generation AND grace_seconds=57`).Scan(&n))
			if n != want {
				t.Fatal(n, want)
			}
			workerCheck(t, s.db.QueryRow("SELECT (SELECT count(*) FROM processes)+(SELECT count(*) FROM worker_replicas)").Scan(&n))
			if n != 0 {
				t.Fatal("active records survived suspension")
			}
		})
	}
}

func TestWorkerUpgradeFailureRollsBackPrerequisites(t *testing.T) {
	s, item := workerInventory(t, 20)
	_, err := s.db.Exec("CREATE TABLE worker_replicas(conflict INTEGER)")
	workerCheck(t, err)
	if s.UpgradeWorkers() == nil {
		t.Fatal("expected DDL failure")
	}
	v, err := s.BackupSchema()
	workerCheck(t, err)
	ps, err := s.Processes(item)
	workerCheck(t, err)
	if v != 20 || len(ps) != 1 || ps[0].GroupID != "" {
		t.Fatal(v, ps)
	}
	_, err = s.db.Exec("DROP TABLE worker_replicas")
	workerCheck(t, err)
	workerCheck(t, s.UpgradeWorkers())
}

func TestWorkerSchemaConstraints(t *testing.T) {
	s, _ := workerInventory(t, 24)
	workerCheck(t, s.UpgradeWorkers())
	for _, q := range []string{
		"UPDATE worker_groups SET name='Bad'",
		"UPDATE worker_groups SET name='-bad'",
		"UPDATE worker_groups SET name='bad-'",
		"UPDATE worker_groups SET name='123456789012345678901234567890123'",
		"UPDATE worker_groups SET replicas=0",
		"UPDATE worker_groups SET replicas=33",
		"INSERT INTO schedulers SELECT environment_id,'different',argv,1,1,0 FROM schedulers",
		"INSERT INTO worker_replicas SELECT * FROM worker_replicas",
	} {
		if _, err := s.db.Exec(q); err == nil {
			t.Fatal(q)
		}
	}
	if _, err := s.db.Exec(fmt.Sprintf("PRAGMA user_version=%d", NewestVersion+1)); err != nil {
		t.Fatal(err)
	}
	if s.UpgradeWorkers() == nil {
		t.Fatal("accepted a future inventory")
	}
}

func TestWorkerUpgradeCrash(t *testing.T) {
	if path := os.Getenv("KS_WORKER_UPGRADE_FIXTURE"); path != "" {
		s, err := Open(path, false)
		workerCheck(t, err)
		tx, err := s.db.Begin()
		workerCheck(t, err)
		workerCheck(t, upgradeWorkerTables(tx, 21))
		// Exit after all DDL and data copies, before commit or any cleanup.
		os.Exit(43)
	}
	src, item := workerInventory(t, 21)
	path := filepath.Join(t.TempDir(), "copy.db")
	workerCheck(t, src.Snapshot(t.Context(), path))
	cmd := exec.Command(os.Args[0], "-test.run=^TestWorkerUpgradeCrash$")
	cmd.Env = append(os.Environ(), "KS_WORKER_UPGRADE_FIXTURE="+path)
	out, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState.ExitCode() != 43 {
		t.Fatalf("%v: %s", err, out)
	}
	s, err := Open(path, false)
	workerCheck(t, err)
	defer s.Close()
	v, err := s.BackupSchema()
	workerCheck(t, err)
	got, err := s.Processes(item)
	workerCheck(t, err)
	want, err := src.Processes(item)
	workerCheck(t, err)
	if v != 21 || !reflect.DeepEqual(got, want) {
		t.Fatal("partial upgrade", v, got)
	}
	workerCheck(t, s.UpgradeWorkers())
}

func TestWorkerDefinitionFingerprint(t *testing.T) {
	s, item := workerInventory(t, 21)
	workerCheck(t, s.UpgradeWorkers())
	ps, err := s.Processes(item)
	workerCheck(t, err)
	workerCheck(t, s.ResizeWorker(item, ps[1], 4))
	fingerprint := func() [32]byte {
		rows, e := s.BackupRecords(t.Context(), item)
		workerCheck(t, e)
		b, e := json.Marshal(rows)
		workerCheck(t, e)
		return sha256.Sum256(b)
	}
	initial := fingerprint()
	rows, err := s.BackupRecords(t.Context(), item)
	workerCheck(t, err)
	defs := rows["processes"]
	if len(defs) != 2 || defs[0]["role"] != "scheduler" || defs[1]["group_name"] != "default" || defs[1]["replicas"] != int64(4) {
		t.Fatal(defs)
	}
	exec := func(query string) {
		_, e := s.db.Exec(query)
		workerCheck(t, e)
	}
	exec("UPDATE worker_replicas SET legacy=0,draining=1 WHERE slot=1; UPDATE schedulers SET draining=1")
	if fingerprint() != initial {
		t.Fatal("drain changed definition")
	}
	exec("UPDATE worker_replicas SET draining=0; UPDATE schedulers SET draining=0")
	for _, q := range []string{
		"UPDATE worker_groups SET name='mail'",
		"UPDATE worker_groups SET argv='[\"changed\"]'",
		"UPDATE worker_groups SET grace_seconds=58",
		"UPDATE worker_groups SET replicas=2",
		"UPDATE schedulers SET grace_seconds=12",
	} {
		before := fingerprint()
		exec(q)
		if fingerprint() == before {
			t.Fatal("unchanged definition", q)
		}
	}
	before := fingerprint()
	exec("DELETE FROM worker_replicas WHERE slot>2")
	if fingerprint() != before {
		t.Fatal("retiring surplus slots changed definition")
	}
	for range 2 {
		tx, e := s.db.Begin()
		workerCheck(t, e)
		workerCheck(t, suspendProcesses(tx, 25))
		workerCheck(t, tx.Commit())
	}
	rows, err = s.BackupRecords(t.Context(), item)
	workerCheck(t, err)
	defs = rows["suspended_processes"]
	if len(rows["processes"]) != 0 || len(defs) != 2 || defs[1]["group_name"] != "mail" || defs[1]["replicas"] != int64(2) {
		t.Fatal(rows)
	}
}
