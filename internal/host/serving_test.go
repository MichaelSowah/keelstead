// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
)

func TestServingInventoryUpgrade(t *testing.T) {
	ctx := t.Context()
	m, _, key := setupLab(t, "docker", "")
	upgradeSetups(t, m, key)
	r, _, _ := openBackup(t, m, key, "")
	if _, err := m.UpgradeInventoryTo(ctx, 31, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "--to=30") {
		t.Fatal("skipped schema 30", err)
	}
	_, err := m.UpgradeInventoryTo(ctx, 30, r.ID, nil, acceptUpgrade)
	must(t, err)
	if changed, e := m.UpgradeInventoryTo(ctx, 31, r.ID, nil, acceptUpgrade); changed || e == nil {
		t.Fatal("accepted a backup from before the last upgrade")
	}
	r, _, _ = openBackup(t, m, key, stageSource)
	if changed, e := m.UpgradeInventoryTo(ctx, 31, r.ID, nil, acceptUpgrade); changed || e == nil {
		t.Fatal("accepted a backup of one site")
	}
	r, _, _ = openBackup(t, m, key, "")
	changed, err := m.UpgradeInventoryTo(ctx, 31, r.ID, nil, acceptUpgrade)
	must(t, err)
	if !changed {
		t.Fatal("not upgraded")
	}
	checkInventoryVersion(t, m, 31)
	before := read(t, m.host.database())
	if changed, err = m.UpgradeInventoryTo(ctx, 31, "", nil, nil); err != nil || changed || !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal(changed, err)
	}
	if _, err = m.UpgradeInventoryTo(ctx, 30, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatal(err)
	}
	var out bytes.Buffer
	must(t, m.RecoverInventory(ctx, &out))
	if !strings.Contains(out.String(), "Schema 31 unchanged") {
		t.Fatal(out.String())
	}
	for _, scope := range []string{"", stageSource} {
		openBackup(t, m, key, scope)
	}
}

// The queue follows at the next start of the agent, never before the
// inventory. An agent that keeps running stays on the earlier version.
func TestQueueFollowsUpgrade(t *testing.T) {
	ctx := t.Context()
	m, _, key := setupLab(t, "docker", "")
	upgradeSetups(t, m, key)
	r, _, _ := openBackup(t, m, key, "")
	_, err := m.UpgradeInventoryTo(ctx, 30, r.ID, nil, acceptUpgrade)
	must(t, err)
	queue := func(want int) {
		t.Helper()
		db, err := sql.Open("sqlite", filepath.Join(m.host.data, "queue.db"))
		must(t, err)
		defer db.Close()
		var v int
		must(t, db.QueryRow("PRAGMA user_version").Scan(&v))
		if v != want {
			t.Fatalf("queue %d, expected %d", v, want)
		}
	}
	a, stop := labAgent(t, m)
	queue(6)
	a.call("pause", "", nil)
	r, _, _ = openBackup(t, m, key, "")
	_, err = m.UpgradeInventoryTo(ctx, 31, r.ID, nil, acceptUpgrade)
	must(t, err)
	queue(6)
	if v, e := m.InventorySchema(ctx); e != nil || v != 31 {
		t.Fatal(v, e)
	}
	stop()
	var out bytes.Buffer
	must(t, m.RecoverInventory(ctx, &out))
	// The agent asks the real inventory before it turns two-factor login off.
	names := func(want ...string) {
		t.Helper()
		if got, e := m.CredentialNames(ctx); e != nil || !slices.Equal(got, want) {
			t.Fatal(got, e)
		}
	}
	names()
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	_, err = db.Exec("INSERT INTO credentials(id,registry,path,username,created_at,changed_at) VALUES(?,'ghcr.io','team','robot','2027-01-01T00:00:00Z','2027-01-01T00:00:00Z')", uuid.NewString())
	must(t, err)
	names("ghcr.io/team")
	_, err = db.Exec("DELETE FROM credentials")
	must(t, err)
	must(t, db.Close())
	a, stop = labAgent(t, m)
	queue(7)
	a.call("resume", "", nil)
	a.success(agent.Request{Operation: "backup"})
	stop()
	out.Reset()
	must(t, m.RecoverInventory(ctx, &out))
	if !strings.Contains(out.String(), "Schema 31 unchanged") || !strings.Contains(out.String(), "Schema 7 unchanged") {
		t.Fatal(out.String())
	}
}
