// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

// createFirst builds the inventory that releases up to v0.3.14 started with.
func createFirst(s *Store, osName, recipient, dir string) error {
	id, job := uuid.NewString(), uuid.NewString()
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	if _, err := s.db.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?,'init',?,'planned')", job, id); err != nil {
		return err
	}
	_, err := s.db.Exec("INSERT INTO server(singleton,id,os,architecture,init_job,recipient,recovery_dir) VALUES(1,?,?,?,?,?,?)", id, osName, runtime.GOARCH, job, recipient, dir)
	return err
}

func emptyFile(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "new.db")
	workerCheck(t, os.WriteFile(path, nil, 0600))
	s, err := Open(path, false)
	workerCheck(t, err)
	t.Cleanup(func() { s.Close() })
	return s, path
}

func initialized(t *testing.T, s *Store) Server {
	t.Helper()
	h, err := s.Server()
	workerCheck(t, err)
	proof, err := vault.SealVersion(vault.Generate(), Proof(h.ID), []byte(h.ID), 1)
	workerCheck(t, err)
	workerCheck(t, s.Stage(h, proof, []byte("export")))
	h, err = s.Server()
	workerCheck(t, err)
	workerCheck(t, s.Complete(h))
	return h
}

// Both ways to the current version must give the same tables.
func TestCreateCurrent(t *testing.T) {
	s, path := emptyFile(t)
	workerCheck(t, s.Create("ubuntu-24.04", "recipient", ""))
	checkNodeVersion(t, s.db, NewestVersion)
	got := inventoryRows(t, s.db)
	upgraded, _, _ := setupFixture(t, NewestVersion)
	if want := inventoryRows(t, upgraded.db); !reflect.DeepEqual(got.objects, want.objects) {
		t.Fatal("a new inventory differs from an upgraded one")
	}
	for name, rows := range got.tables {
		if want := map[string]int{"jobs": 1, "server": 1, "metric_alerts": 1}[name]; len(rows) != want {
			t.Fatalf("%s: %d rows, expected %d", name, len(rows), want)
		}
	}
	h := initialized(t, s)
	before := inventoryRows(t, s.db)
	workerCheck(t, s.upgradeAdditive(t.Context(), NewestVersion, "", nil))
	if !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("an upgrade to the same version wrote something")
	}
	if err := s.Create("ubuntu-24.04", "recipient", ""); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("created twice", err)
	}
	workerCheck(t, s.Close())
	db, err := Open(path, false)
	workerCheck(t, err)
	defer db.Close()
	_, err = db.Register(h.ID, site.Spec{Type: "node", Domain: "app.test", Port: 8080, Health: "/"})
	workerCheck(t, err)
}

// Only a server that never held anything can receive a whole-host restore.
func TestCheckNew(t *testing.T) {
	first, _ := emptyFile(t)
	workerCheck(t, createFirst(first, "ubuntu-24.04", "recipient", ""))
	workerCheck(t, first.CheckNew(t.Context()))
	for _, version := range []int{26, 27, 28} {
		s, _, _ := folderFixture(t, min(version, 28))
		if s.CheckNew(t.Context()) == nil {
			t.Fatal("accepted an upgraded server", version)
		}
	}
	for name, sql := range map[string]string{
		"":              "",
		"another job":   "INSERT INTO jobs(id,operation,target,step,finished_at) VALUES('j','key.rotate','t','complete',CURRENT_TIMESTAMP)",
		"unfinished":    "UPDATE jobs SET finished_at=NULL",
		"secret":        "INSERT INTO secrets SELECT 'site','env','name',key_version,nonce,ciphertext FROM secrets",
		"no proof":      "UPDATE secrets SET site='site'",
		"site":          "INSERT INTO sites(id,server_id,domain,health,type,port) SELECT 's',id,'a.test','/','docker',80 FROM server",
		"removal audit": "INSERT INTO purge_audit(at_utc,actor_uid,server_id,inventory_id,operation_id,phase,waived,reason) VALUES('t',0,'s','i','o','upgrade',0,'schema27')",
		"request":       "INSERT INTO request_journal(id,operation,target,state) VALUES('r','backup','t','done')",
		"layout":        "CREATE TABLE extra(v)",
		"alert":         "UPDATE metric_alerts SET threshold=90",
		"muted event":   "INSERT INTO muted_events VALUES('site_down')",
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := emptyFile(t)
			workerCheck(t, s.Create("ubuntu-24.04", "recipient", ""))
			if s.CheckNew(t.Context()) == nil {
				t.Fatal("accepted before initialization ended")
			}
			initialized(t, s)
			_, err := s.db.Exec(sql)
			workerCheck(t, err)
			if err = s.CheckNew(t.Context()); (err == nil) != (name == "") {
				t.Fatal(err)
			}
		})
	}
}
