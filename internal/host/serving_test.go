// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"strings"
	"testing"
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
