// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build standin33

package host

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
)

// upgradeInventory takes one step, as an operator does. The step to 33 is only
// the stand-in for what v0.4.5 brings.
func upgradeInventory(t *testing.T, ctx context.Context, m SiteManager, to int, backup string) error {
	t.Helper()
	if to != 33 {
		_, err := m.UpgradeInventoryTo(ctx, to, backup, nil, acceptUpgrade)
		return err
	}
	return m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error { return db.UpgradeStandIn(ctx, backup) })
}

func TestCIInventoryUpgrade(t *testing.T) {
	ctx := t.Context()
	m, key := upgradeTo(t, 32)
	registerNode(t, m, stageSource)
	r, _, _ := openBackup(t, m, key, "")
	if _, err := m.UpgradeInventoryTo(ctx, 34, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "--to=33") {
		t.Fatal("skipped schema 33", err)
	}
	must(t, upgradeInventory(t, ctx, m, 33, r.ID))
	if changed, e := m.UpgradeInventoryTo(ctx, 34, r.ID, nil, acceptUpgrade); changed || e == nil {
		t.Fatal("accepted a backup from before the last upgrade")
	}
	r, _, _ = openBackup(t, m, key, "")
	changed, err := m.UpgradeInventoryTo(ctx, 34, r.ID, nil, acceptUpgrade)
	must(t, err)
	if !changed {
		t.Fatal("not upgraded")
	}
	checkInventoryVersion(t, m, 34)
	before := read(t, m.host.database())
	if changed, err = m.UpgradeInventoryTo(ctx, 34, "", nil, nil); err != nil || changed || !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal(changed, err)
	}
	if _, err = m.UpgradeInventoryTo(ctx, 32, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatal(err)
	}
	var out bytes.Buffer
	must(t, m.RecoverInventory(ctx, &out))
	if !strings.Contains(out.String(), "Schema 34 unchanged") {
		t.Fatal(out.String())
	}
	for _, scope := range []string{"", stageSource} {
		openBackup(t, m, key, scope)
	}
}
