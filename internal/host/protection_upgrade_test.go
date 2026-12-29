// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProtectionInventoryUpgrade(t *testing.T) {
	ctx := t.Context()
	m, key := upgradeTo(t, 33)
	registerNode(t, m, stageSource)
	r, _, _ := openBackup(t, m, key, "")
	if _, err := m.UpgradeInventoryTo(ctx, 35, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "--to=34") {
		t.Fatal("skipped schema 34", err)
	}
	must(t, upgradeInventory(t, ctx, m, 34, r.ID))
	if changed, e := m.UpgradeInventoryTo(ctx, 35, r.ID, nil, acceptUpgrade); changed || e == nil {
		t.Fatal("accepted a backup from before the last upgrade")
	}
	one, _, alone := openBackup(t, m, key, stageSource)
	r, _, data := openBackup(t, m, key, "")
	changed, err := m.UpgradeInventoryTo(ctx, 35, r.ID, nil, acceptUpgrade)
	must(t, err)
	if !changed {
		t.Fatal("not upgraded")
	}
	checkInventoryVersion(t, m, 35)
	before := read(t, m.host.database())
	if changed, err = m.UpgradeInventoryTo(ctx, 35, "", nil, nil); err != nil || changed || !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal(changed, err)
	}
	if _, err = m.UpgradeInventoryTo(ctx, 33, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatal(err)
	}
	s, err := m.recorded(stageSource)
	must(t, err)
	protect(t, m, s)
	var out bytes.Buffer
	must(t, m.RecoverInventory(ctx, &out))
	if !strings.Contains(out.String(), "Schema 35 unchanged") {
		t.Fatal(out.String())
	}
	if openVisitor(t, m, s) != visitorHash {
		t.Fatal("recovery lost a password")
	}
	for _, scope := range []string{"", stageSource} {
		openBackup(t, m, key, scope)
	}

	// So does a backup of one site from before the upgrade.
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, alone, 0600))
	copied := ImportPlan{}
	for range 2 {
		copied, err = m.RestoreSite(ctx, one.ID, path, "copy.test", copied.Confirmation, bytes.NewReader(read(t, m.host.key())))
		must(t, err)
	}
	if s, err = m.recorded("copy.test"); err != nil || len(siteRows(t, m.host.database(), s.ID)["sftp_accounts"]) != 0 {
		t.Fatal(err)
	}

	// The backup from before the upgrade opens on a new server, which starts with
	// schema 35. It keeps its own schema and takes the upgrade there.
	target, restore := restoreFixture(t, m, r.ID, data)
	checkInventoryVersion(t, target, 35)
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	checkInventoryVersion(t, target, 34)
}
