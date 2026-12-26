// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"testing"

	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

func TestPurgeCoveragePostgres(t *testing.T) {
	requireBackupLab(t)
	m, key := backupFixture(t)
	ctx := t.Context()
	upgradeForNode(t, m, key)
	r, _, _ := openBackup(t, m, key, "")
	_, err := m.UpgradeInventoryTo(ctx, 27, r.ID, nil, acceptUpgrade)
	must(t, err)
	s, err := m.Create(site.Spec{Domain: "db.test", Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	must(t, m.EnableUploads(s.Domain))
	d, err := m.CreateDatabase(ctx, s.Domain, site.DatabaseChoice{Name: "orders"})
	must(t, err)
	s, err = m.recorded(s.Domain)
	must(t, err)
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	hba := read(t, postgres.HBAPath)
	if postgres.RetiredBlock(hba, d) == "" || postgres.RetiredBlock(append(hba, hba...), d) != "" {
		t.Fatal("wrong HBA binding")
	}
	_, b, _ := openBackup(t, m, key, "")
	a := b.Coverage.Targets[0]
	if a.Environment != s.ID || !a.Uploads || !a.Incomplete || a.DatabaseID != d.ID || a.DatabaseOID == 0 || a.AppOID == 0 || a.DDLOID == 0 || a.DatabaseSnapshot == "" || a.Major != 16 || !bytes.Equal(hba, read(t, postgres.HBAPath)) {
		t.Fatalf("wrong retired database or HBA changed: %+v", a)
	}
}
