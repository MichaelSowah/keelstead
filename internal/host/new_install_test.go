// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"database/sql"
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

//go:embed testdata/inventory-v1.sql
var firstInventory string

// initFirst installs a server the way releases up to v0.3.14 did: the first
// inventory, then the ordinary initialization.
func initFirst(l layout, o Options) (Result, error) {
	if _, err := os.Lstat(l.database()); err == nil {
		return l.initialize(o, testMount)
	}
	if err := l.directories(true); err != nil {
		return Result{}, err
	}
	if err := publish(l.database(), func(path string) error {
		db, err := sql.Open("sqlite", path)
		if err != nil {
			return err
		}
		defer db.Close()
		if _, err = db.Exec(firstInventory); err != nil {
			return err
		}
		id, job := uuid.NewString(), uuid.NewString()
		if _, err = db.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?,'init',?,'planned')", job, id); err != nil {
			return err
		}
		_, err = db.Exec("INSERT INTO server(singleton,id,os,architecture,init_job,recipient,recovery_dir) VALUES(1,?,?,?,?,?,?)",
			id, platform, runtime.GOARCH, job, o.Recipient, o.RecoveryDir)
		return err
	}); err != nil {
		return Result{}, err
	}
	return l.initialize(o, testMount)
}

func TestNewInstallation(t *testing.T) {
	m, key := newServer(t)
	checkInventoryVersion(t, m, inventory.NewestVersion)
	must(t, m.host.inspect())
	events, err := m.recordedPurges(t)
	must(t, err)
	if events != 0 {
		t.Fatal("recorded an upgrade that never happened")
	}
	_, err = m.Create(site.Spec{Type: "node", Domain: "app.test", Port: 8080, Health: "/"})
	must(t, err)
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		ready, e := db.FoldersReady()
		if e == nil && !ready {
			e = errors.New("release folders are locked")
		}
		return e
	}))
	_, manifest, _ := openBackup(t, m, key, "")
	if manifest.Schema != inventory.NewestVersion {
		t.Fatal(manifest.Schema)
	}
}

func (m SiteManager) recordedPurges(t *testing.T) (n int, err error) {
	t.Helper()
	db, err := sql.Open("sqlite", m.host.database())
	if err != nil {
		return 0, err
	}
	defer db.Close()
	err = db.QueryRow("SELECT count(*) FROM purge_audit").Scan(&n)
	return
}

// upgradeTo brings an older installation to one version, as an operator does.
func upgradeTo(t *testing.T, version int) (SiteManager, age.Identity) {
	t.Helper()
	m, key := backupFixture(t)
	if version == 1 {
		return m, key
	}
	must(t, m.UpgradeWorkers(t.Context()))
	for to := inventory.NodeSchemaVersion; to <= version; to++ {
		r, _, _ := openBackup(t, m, key, "")
		_, err := m.UpgradeInventoryTo(t.Context(), to, r.ID, nil, acceptUpgrade)
		must(t, err)
	}
	checkInventoryVersion(t, m, max(version, 25))
	return m, key
}

func TestInitKeepsAnExistingServer(t *testing.T) {
	for _, version := range []int{1, 25, 26, 27, 28, 29, 30, 31} {
		m, _ := upgradeTo(t, version)
		before := read(t, m.host.database())
		result, err := m.host.initialize(Options{}, testMount)
		must(t, err)
		if !result.Existing || !bytes.Equal(before, read(t, m.host.database())) {
			t.Fatal("changed a server at version", version)
		}
	}
}

// A failure while the tables are made leaves no inventory behind.
func TestInstallationStopsWithoutInventory(t *testing.T) {
	l, o, _ := sandbox(t)
	must(t, l.directories(true))
	failed := errors.New("stopped")
	err := publishWith(l.database(), func(path string) error {
		s, e := inventory.Open(path, false)
		if e != nil {
			return e
		}
		defer s.Close()
		return s.Create(platform, o.Recipient, o.RecoveryDir)
	}, func(string, string) error { return failed })
	if !errors.Is(err, failed) {
		t.Fatal(err)
	}
	left, err := os.ReadDir(l.data)
	must(t, err)
	for _, f := range left {
		if strings.HasPrefix(f.Name(), ".init-") || f.Name() == filepath.Base(l.database()) {
			t.Fatal("left", f.Name())
		}
	}
	_, err = l.initialize(o, testMount)
	must(t, err)
}

func TestRestoreTargets(t *testing.T) {
	src, identity := backupFixture(t)
	_, err := src.Create(site.Spec{Type: "static", Domain: "saved.test", Health: "/"})
	must(t, err)
	receipt, _, data := openBackup(t, src, identity, "")
	for name, tc := range map[string]struct {
		target func() (SiteManager, age.Identity)
		change func(SiteManager)
		reason string
	}{
		"new":            {},
		"first version":  {target: func() (SiteManager, age.Identity) { return upgradeTo(t, 1) }},
		"version 25":     {target: func() (SiteManager, age.Identity) { return upgradeTo(t, 25) }, reason: "newly initialized"},
		"version 28":     {target: func() (SiteManager, age.Identity) { return upgradeTo(t, 28) }, reason: "newly initialized"},
		"upgraded to 29": {target: func() (SiteManager, age.Identity) { return upgradeTo(t, 29) }, reason: "newly initialized"},
		"upgraded to 30": {target: func() (SiteManager, age.Identity) { return upgradeTo(t, 30) }, reason: "newly initialized"},
		"upgraded to 31": {target: func() (SiteManager, age.Identity) { return upgradeTo(t, 31) }, reason: "newly initialized"},
		"agent, no jobs": {change: func(m SiteManager) { _, stop := labAgent(t, m); stop() }},
		"site": {change: func(m SiteManager) {
			_, e := m.Create(site.Spec{Type: "static", Domain: "a.test", Health: "/"})
			must(t, e)
		}, reason: "newly initialized"},
		"backup": {change: func(m SiteManager) { _, e := m.Backup(t.Context(), "", "test"); must(t, e) }, reason: "backup"},
		"finished job": {change: func(m SiteManager) {
			a, stop := labAgent(t, m)
			id := uuid.NewString()
			a.call("pause", "", nil)
			a.call("submit", "", &agent.Request{ID: id, Operation: "backup"})
			a.call("cancel", id, nil)
			stop()
		}, reason: "job"},
		"waiting job": {change: func(m SiteManager) {
			a, stop := labAgent(t, m)
			a.call("pause", "", nil)
			a.call("submit", "", &agent.Request{ID: uuid.NewString(), Operation: "backup"})
			stop()
		}, reason: "job"},
	} {
		t.Run(name, func(t *testing.T) {
			var m SiteManager
			if tc.target != nil {
				m, _ = tc.target()
			} else {
				m, _ = newServer(t)
			}
			// The queue reader refuses a link anywhere in the path.
			var err error
			m.host.data, err = filepath.EvalSymlinks(m.host.data)
			must(t, err)
			if tc.change != nil {
				tc.change(m)
			}
			m, restore := m.withRestore(t, src, receipt.ID, data)
			before := read(t, m.host.database())
			plan, err := restore("")
			if tc.reason != "" {
				if err == nil || !strings.Contains(err.Error(), tc.reason) || !bytes.Equal(before, read(t, m.host.database())) {
					t.Fatal(err)
				}
				return
			}
			must(t, err)
			_, err = restore(plan.Confirmation)
			must(t, err)
			must(t, m.host.inspect())
			checkInventoryVersion(t, m, 22) // the oldest version that can hold a recovered site
			if _, err = restore(""); err == nil {
				t.Fatal("restored twice")
			}
		})
	}
}

// The restored server has the version of the backup, not of the new server.
func TestRestoreVersions(t *testing.T) {
	for _, version := range []int{25, 26, 27, 28, 29, 30, 31} {
		src, identity := upgradeTo(t, version)
		_, err := src.Create(site.Spec{Type: "static", Domain: "saved.test", Health: "/"})
		must(t, err)
		receipt, _, data := openBackup(t, src, identity, "")
		target, _ := newServer(t)
		m, restore := target.withRestore(t, src, receipt.ID, data)
		plan, err := restore("")
		must(t, err)
		_, err = restore(plan.Confirmation)
		must(t, err)
		must(t, m.host.inspect())
		checkInventoryVersion(t, m, version)
	}
}
