// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// Schema 39 only adds tables. No site may change by it, and a set from before it
// comes back on this build with its old schema.
func TestAppsInventoryUpgrade(t *testing.T) {
	ctx := t.Context()
	m, key := upgradeTo(t, 38)
	registerNode(t, m, stageSource)
	for _, spec := range []site.Spec{{Domain: "docker.test", Type: "docker", Health: "/", Port: 8080}, {Domain: "proxy.test", Type: "proxy", Health: "/"}} {
		_, err := m.Create(spec)
		must(t, err)
	}
	r, _, data := openBackup(t, m, key, "")
	sites := func(m SiteManager) string {
		t.Helper()
		var list []site.Site
		must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) (err error) { list, err = db.Sites(); return }))
		// A restored server has its own ID and marks each site as a restored one.
		for i := range list {
			list[i].ServerID, list[i].Recovery = "", false
		}
		b, err := json.Marshal(list)
		must(t, err)
		return string(b)
	}
	old := sites(m)
	must(t, upgradeInventory(t, ctx, m, 39, r.ID))
	checkInventoryVersion(t, m, 39)
	if sites(m) != old {
		t.Fatal("a site changed")
	}
	before := read(t, m.host.database())
	if changed, err := m.UpgradeInventoryTo(ctx, 39, "", nil, nil); err != nil || changed || !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal(changed, err)
	}
	if _, err := m.UpgradeInventoryTo(ctx, 38, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatal(err)
	}
	var out bytes.Buffer
	must(t, m.RecoverInventory(ctx, &out))
	if !strings.Contains(out.String(), "Schema 39 unchanged") {
		t.Fatal(out.String())
	}
	later, _, after := openBackup(t, m, key, "")
	for version, set := range map[int]struct {
		id   string
		data []byte
	}{38: {r.ID, data}, 39: {later.ID, after}} {
		target, run := restoreFixture(t, m, set.id, set.data)
		plan, err := run("")
		must(t, err)
		_, err = run(plan.Confirmation)
		must(t, err)
		checkInventoryVersion(t, target, version)
		if sites(target) != old {
			t.Fatal(version, "a restored site differs")
		}
	}
}

// A repair has to notice every change in the new tables.
func TestAppsRecoveryEvidence(t *testing.T) {
	m, _, _ := deploymentLabKey(t, 39)
	s := liveSite(t, m, "shop.test")
	site, job := "'"+s.ID+"'", "'"+s.Active.ID+"'"
	for _, row := range []string{
		"wordpress VALUES(" + site + ",'standard',0,1,'')", "release_wordpress VALUES(" + job + ",'7.2','standard','[]')",
		"image_sites VALUES(" + site + ",0,1)", "release_image(job_id,folders) VALUES(" + job + ",'[]')",
		"proxy_sites VALUES(" + site + ")", "release_proxy VALUES(" + job + ",0)", "site_news(site_id,found) VALUES(" + site + ",'{}')",
	} {
		labSQL(t, m, "INSERT INTO "+row)
	}
	f := recoveryFile{path: m.host.database(), check: inventory.CheckRecoveryLayout}
	for _, stmt := range []string{
		"UPDATE wordpress SET mode='managed'", "UPDATE release_wordpress SET version='7.3'", "UPDATE image_sites SET overlap=1",
		"UPDATE release_image SET folders='[1]'", "DELETE FROM proxy_sites", "UPDATE release_proxy SET keep_host=1", "UPDATE site_news SET found='[]'",
	} {
		func() {
			release, err := f.reserve(t.Context())
			must(t, err)
			defer release()
			q := inspect.Queries(f.tx)
			before, err := f.recoveryState(t.Context(), q, 39)
			must(t, err)
			_, err = f.tx.ExecContext(t.Context(), stmt)
			must(t, err)
			if after, err := f.recoveryState(t.Context(), q, 39); err != nil || before.records == after.records {
				t.Error("missed", stmt, err)
			}
		}()
	}
}
