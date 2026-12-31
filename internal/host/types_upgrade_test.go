// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// The upgrade replaces the table of the sites. No site may change by it, and a
// set from before it comes back on a newer build.
func TestTypesInventoryUpgrade(t *testing.T) {
	ctx := t.Context()
	m, key := upgradeTo(t, 37)
	registerNode(t, m, stageSource)
	python := site.Spec{Domain: "python.test", Type: "python", Health: "/", Port: 8000}
	if _, err := m.Create(python); !errors.Is(err, site.PythonUpgrade) || !strings.Contains(err.Error(), "--to=38 first") {
		t.Fatal(err)
	}
	r, _, data := openBackup(t, m, key, "")
	sites := func(m SiteManager) string {
		t.Helper()
		var list []site.Site
		must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) (err error) { list, err = db.Sites(); return }))
		b, err := json.Marshal(list)
		must(t, err)
		return string(b)
	}
	old := sites(m)
	must(t, upgradeInventory(t, ctx, m, 38, r.ID))
	checkInventoryVersion(t, m, 38)
	if sites(m) != old {
		t.Fatal("a site changed")
	}
	before := read(t, m.host.database())
	if changed, err := m.UpgradeInventoryTo(ctx, 38, "", nil, nil); err != nil || changed || !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal(changed, err)
	}
	if _, err := m.UpgradeInventoryTo(ctx, 37, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatal(err)
	}
	var out bytes.Buffer
	must(t, m.RecoverInventory(ctx, &out))
	if !strings.Contains(out.String(), "Schema 38 unchanged") {
		t.Fatal(out.String())
	}
	_, err := m.Create(python)
	must(t, err)
	later, _, after := openBackup(t, m, key, "")
	for version, set := range map[int]struct {
		id   string
		data []byte
	}{37: {r.ID, data}, 38: {later.ID, after}} {
		target, run := restoreFixture(t, m, set.id, set.data)
		plan, err := run("")
		must(t, err)
		_, err = run(plan.Confirmation)
		must(t, err)
		checkInventoryVersion(t, target, version)
		if _, err = target.recorded(python.Domain); (err == nil) != (version == 38) {
			t.Fatal(version, err)
		}
	}
}

// A repair has to notice every change in the new tables.
func TestTypesRecoveryEvidence(t *testing.T) {
	m, _, _ := deploymentLabKey(t, 38)
	s := liveSite(t, m, "shop.test")
	labSQL(t, m, "INSERT INTO go_clients(site_id) VALUES('"+s.ID+"')")
	labSQL(t, m, "INSERT INTO package_groups(site_id,names) VALUES('"+s.ID+"','[]')")
	f := recoveryFile{path: m.host.database(), check: inventory.CheckRecoveryLayout}
	for _, stmt := range []string{`UPDATE package_groups SET names='["web"]'`, "DELETE FROM package_groups", "DELETE FROM go_clients"} {
		func() {
			release, err := f.reserve(t.Context())
			must(t, err)
			defer release()
			q := inspect.Queries(f.tx)
			before, err := f.recoveryState(t.Context(), q, 38)
			must(t, err)
			_, err = f.tx.ExecContext(t.Context(), stmt)
			must(t, err)
			if after, err := f.recoveryState(t.Context(), q, 38); err != nil || before.records == after.records {
				t.Error("missed", stmt, err)
			}
		}()
	}
}
