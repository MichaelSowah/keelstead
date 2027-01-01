// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

// Schema 40 only adds tables. No site may change by it, and a set from before it
// comes back on this build with its old schema.
func TestServerInventoryUpgrade(t *testing.T) {
	ctx := t.Context()
	m, key := upgradeTo(t, 39)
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
	must(t, upgradeInventory(t, ctx, m, 40, r.ID))
	checkInventoryVersion(t, m, 40)
	if sites(m) != old {
		t.Fatal("a site changed")
	}
	before := read(t, m.host.database())
	if changed, err := m.UpgradeInventoryTo(ctx, 40, "", nil, nil); err != nil || changed || !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal(changed, err)
	}
	if _, err := m.UpgradeInventoryTo(ctx, 39, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatal(err)
	}
	var out bytes.Buffer
	must(t, m.RecoverInventory(ctx, &out))
	if !strings.Contains(out.String(), "Schema 40 unchanged") {
		t.Fatal(out.String())
	}
	later, _, after := openBackup(t, m, key, "")
	for version, set := range map[int]struct {
		id   string
		data []byte
	}{39: {r.ID, data}, 40: {later.ID, after}} {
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
func TestServerRecoveryEvidence(t *testing.T) {
	m, _, _ := deploymentLabKey(t, 40)
	s := liveSite(t, m, "shop.test")
	site, id := "'"+s.ID+"'", "'"+uuid.NewString()+"'"
	for _, row := range []string{
		"restored_from VALUES(" + site + "," + id + ")", "site_checks VALUES(" + site + ",15)", "disk_limits VALUES(" + site + ",5)",
		"server_details VALUES(1,'a','b','UTC')", "destinations(id,name,kind,settings) VALUES(" + id + ",'Vault','s3','{}')",
		"backup_schedules(id,site_id,kind) VALUES(" + id + "," + site + ",'daily')", "schedule_destinations VALUES(" + id + "," + id + ")",
		"remote_copies(destination_id,backup_id,size,state) VALUES(" + id + ",'one',5,'kept')", "message_services(kind,service,settings) VALUES('email','brevo','{}')",
		"muted_events VALUES('site_down')", "panel_address(singleton,domain) VALUES(1,'panel.example.com')",
	} {
		labSQL(t, m, "INSERT INTO "+row)
	}
	f := recoveryFile{path: m.host.database(), check: inventory.CheckRecoveryLayout}
	for _, stmt := range []string{
		"UPDATE restored_from SET original='" + uuid.NewString() + "'", "UPDATE site_checks SET minutes=0", "UPDATE disk_limits SET bytes=6", "UPDATE server_details SET region='c'",
		"UPDATE destinations SET keep_days=7", "DELETE FROM schedule_destinations", "UPDATE remote_copies SET state='leaving'", "UPDATE message_services SET service='resend'",
		"DELETE FROM muted_events", "UPDATE metric_alerts SET threshold=90", "UPDATE panel_address SET username='team'",
	} {
		func() {
			release, err := f.reserve(t.Context())
			must(t, err)
			defer release()
			q := inspect.Queries(f.tx)
			before, err := f.recoveryState(t.Context(), q, 40)
			must(t, err)
			_, err = f.tx.ExecContext(t.Context(), stmt)
			must(t, err)
			if after, err := f.recoveryState(t.Context(), q, 40); err != nil || before.records == after.records {
				t.Error("missed", stmt, err)
			}
		}()
	}
}

// A server restored from a backup keeps its destinations and message services
// with their secrets, and the list of copies. Its public address stays behind,
// because the name still leads to the old server.
func TestServerSettingsRestore(t *testing.T) {
	m, _, key := deploymentLabKey(t, 40)
	liveSite(t, m, "shop.test")
	id, schedule := uuid.NewString(), uuid.NewString()
	labSQL(t, m, `INSERT INTO destinations(id,name,kind,settings,keep_days) VALUES('`+id+`','Vault','s3','{"bucket":"b"}',30);
INSERT INTO backup_schedules(id,kind) VALUES('`+schedule+`','daily');
INSERT INTO schedule_destinations VALUES('`+schedule+`','`+id+`');
INSERT INTO remote_copies(destination_id,backup_id,schedule_id,size,state) VALUES('`+id+`','one','`+schedule+`',5,'kept'),('`+id+`','two','`+schedule+`',5,'sending'),('`+id+`','three','`+schedule+`',5,'leaving');
INSERT INTO message_services(kind,service,settings) VALUES('email','brevo','{}'),('slack','webhook','{}');
INSERT INTO panel_address(singleton,domain,username) VALUES(1,'panel.example.com','team')`)
	scopes := []vault.Scope{inventory.DestinationScope(id), inventory.MessageScope("email"), inventory.MessageScope("slack"), inventory.PanelScope()}
	secrets := func(m SiteManager) map[vault.Scope]string {
		t.Helper()
		db, err := sql.Open("sqlite", m.host.database())
		must(t, err)
		defer db.Close()
		found := map[vault.Scope]string{}
		for _, at := range scopes {
			r := vault.Record{}
			err = db.QueryRow("SELECT key_version,nonce,ciphertext FROM secrets WHERE site=? AND environment=? AND name=?", at.Site, at.Environment, at.Name).Scan(&r.Version, &r.Nonce, &r.Ciphertext)
			if err == sql.ErrNoRows {
				continue
			}
			must(t, err)
			value, err := vault.Open(read(t, m.host.key()), at, r)
			must(t, err)
			found[at] = string(value)
		}
		return found
	}
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	for _, at := range scopes {
		r, err := vault.Seal(read(t, m.host.key()), at, []byte("secret of "+at.Name+at.Environment))
		must(t, err)
		_, err = db.Exec("INSERT INTO secrets(site,environment,name,key_version,nonce,ciphertext) VALUES(?,?,?,?,?,?)", at.Site, at.Environment, at.Name, r.Version, r.Nonce, r.Ciphertext)
		must(t, err)
	}
	must(t, db.Close())
	want := secrets(m)
	if len(want) != 4 {
		t.Fatal(want)
	}
	delete(want, inventory.PanelScope())
	r, _, data := openBackup(t, m, key, "")
	target, run := restoreFixture(t, m, r.ID, data)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	if got := secrets(target); !reflect.DeepEqual(got, want) {
		t.Error(len(got), "secrets came back, want", len(want))
	}
	db, err = sql.Open("sqlite", target.host.database())
	must(t, err)
	defer db.Close()
	for name, n := range map[string]int{"destinations": 1, "remote_copies": 1, "message_services": 2, "metric_alerts": 1, "panel_address": 0, "schedule_destinations": 0, "backup_schedules": 0} {
		var got int
		must(t, db.QueryRow("SELECT count(*) FROM "+name).Scan(&got))
		if got != n {
			t.Errorf("%s: %d rows, want %d", name, got, n)
		}
	}
}

// A restored site belongs to its original by its own record, also when the
// receipt of the backup is gone. On another server the ID of the original means
// nothing.
func TestRestoredFrom(t *testing.T) {
	m, _, key := deploymentLabKey(t, 40)
	original := liveSite(t, m, "shop.test")
	r, _, data := openBackup(t, m, key, original.Domain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	away, _, _ := deploymentLabKey(t, 40)
	away.connect = m.connect
	for server, want := range map[*SiteManager]string{&m: original.ID, &away: ""} {
		var plan ImportPlan
		var err error
		for range 2 {
			plan, err = server.RestoreSite(t.Context(), r.ID, path, "copy.test", plan.Confirmation, bytes.NewReader(read(t, m.host.key())))
			must(t, err)
		}
		copied, err := server.recorded("copy.test")
		must(t, err)
		if want == "" {
			want = copied.ID
		}
		must(t, os.RemoveAll(filepath.Join(server.host.backups(), r.ID)))
		owners, err := server.ManagementOwners(t.Context())
		must(t, err)
		if owners[copied.ID] != want {
			t.Errorf("the copy belongs to %q, want %q", owners[copied.ID], want)
		}
	}
}
