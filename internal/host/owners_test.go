// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// Rights are given for production sites. So everything that belongs to one has to
// name it, and nothing else may.
func TestManagementOwners(t *testing.T) {
	m, _, _ := stagingFixture(t, "go", "go1.26.12")
	must(t, m.UpgradeWorkers(t.Context()))
	prod, err := m.Status(stageSource)
	must(t, err)
	stage, err := m.Status(stageTarget)
	must(t, err)
	create := func(domain string) site.Site {
		t.Helper()
		s, err := m.Create(site.Spec{Domain: domain, Type: "static", Health: "/"})
		must(t, err)
		return s
	}
	other, gone := create("other.test"), create("gone.test")
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		p, err := db.BeginRetirement(gone)
		if err != nil {
			return err
		}
		return db.Archive(p)
	}))
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	defer db.Close()
	restored := map[string]site.Site{}
	restore := func(name, scope, receiptServer, server string, receipt bool) {
		t.Helper()
		s := create(name + ".test")
		restored[name] = s
		id := uuid.NewString()
		if receipt {
			saveReceipt(t, m.host, Receipt{ID: id, Scope: scope, ServerID: receiptServer, Completed: time.Unix(100, 0)}, nil)
		}
		_, err := db.Exec("INSERT INTO restored_sites(site_id,original_domain,source_server,backup_id) VALUES(?,?,?,?)", s.ID, prod.Domain, server, id)
		must(t, err)
	}
	here, away := prod.ServerID, uuid.NewString()
	restore("beside", prod.ID, here, here, true)
	restore("again", restored["beside"].ID, here, here, true)
	restore("of-stage", stage.ID, here, here, true)
	restore("no-receipt", prod.ID, here, here, false)
	restore("other-server", prod.ID, away, away, true)
	restore("wrong-receipt", prod.ID, away, here, true)
	restore("of-gone", gone.ID, here, here, true)
	restore("of-server", "host", here, here, true)
	want := map[string]string{prod.ID: prod.ID, stage.ID: prod.ID, other.ID: other.ID}
	for name, s := range restored {
		want[s.ID] = s.ID
		switch name {
		case "beside", "again", "of-stage":
			want[s.ID] = prod.ID
		}
	}
	check := func() {
		t.Helper()
		got, err := m.ManagementOwners(t.Context())
		must(t, err)
		for id, owner := range want {
			if got[id] != owner {
				t.Errorf("%s belongs to %q, want %s", id, got[id], owner)
			}
		}
		if len(got) != len(want) {
			t.Errorf("%d sites, want %d", len(got), len(want))
		}
	}
	check()
	// The history of a copy stays with its site when the copy is gone.
	_, err = db.Exec("UPDATE environments SET retired=1 WHERE id=?", stage.ID)
	must(t, err)
	check()
	// Two that name each other end somewhere, and nobody gets the site by it.
	var backup string
	must(t, db.QueryRow("SELECT backup_id FROM restored_sites WHERE site_id=?", restored["no-receipt"].ID).Scan(&backup))
	saveReceipt(t, m.host, Receipt{ID: backup, Scope: restored["of-server"].ID, ServerID: here, Completed: time.Unix(100, 0)}, nil)
	must(t, db.QueryRow("SELECT backup_id FROM restored_sites WHERE site_id=?", restored["of-server"].ID).Scan(&backup))
	saveReceipt(t, m.host, Receipt{ID: backup, Scope: restored["no-receipt"].ID, ServerID: here, Completed: time.Unix(100, 0)}, nil)
	got, err := m.ManagementOwners(t.Context())
	must(t, err)
	for _, name := range []string{"no-receipt", "of-server"} {
		if owner := got[restored[name].ID]; owner != restored["no-receipt"].ID && owner != restored["of-server"].ID {
			t.Errorf("%s belongs to %s", name, owner)
		}
	}
}

// The newest releases of a few sites are found even when others have newer ones.
func TestManagementOwnReleases(t *testing.T) {
	m, _, _ := stagingFixture(t, "go", "go1.26.12")
	prod, err := m.Status(stageSource)
	must(t, err)
	all, err := m.ManagementRecentReleases(t.Context(), 25)
	must(t, err)
	if len(all) == 0 {
		t.Fatal("no release to look for")
	}
	got, err := m.ManagementOwnReleases(t.Context(), []string{prod.ID, uuid.NewString()}, 25)
	must(t, err)
	if len(got) == 0 {
		t.Fatal("lost the releases")
	}
	for _, r := range got {
		if r.EnvironmentID != prod.ID {
			t.Fatal(r)
		}
	}
	for _, own := range [][]string{nil, {}, {uuid.NewString()}, {"' OR 1=1 --"}} {
		got, err = m.ManagementOwnReleases(t.Context(), own, 25)
		must(t, err)
		if got == nil || len(got) != 0 {
			t.Fatal(own, got)
		}
	}
}
