// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"database/sql"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func agreeRemoval(DatabaseRemoval) error { return nil }

func (h *setupHost) archives(t *testing.T) int {
	t.Helper()
	list, e := os.ReadDir(h.host.backups())
	must(t, e)
	return len(list)
}

func TestRemoveDatabase(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	_, _, _ = h.add(t, s, management.Selection{Name: "analytics"})
	_, e := h.AddDatabaseUser(t.Context(), s.Domain, "analytics", site.DatabaseUser{Name: "anna", Role: site.UserRead})
	must(t, e)
	s, e = h.recorded(s.Domain)
	must(t, e)
	backups := h.archives(t)

	// Nothing changes before the name is typed and a backup is verified.
	same := func(when string) {
		t.Helper()
		now, e := h.recorded(s.Domain)
		must(t, e)
		if !now.Equal(s) || len(h.pg.removed) != 0 {
			t.Fatal(when, "changed the site")
		}
	}
	for _, name := range []string{"store", "missing"} {
		if _, e = h.RemoveDatabase(t.Context(), s.Domain, name, "test", agreeRemoval); e == nil {
			t.Error("removed", name)
		}
	}
	var plan DatabaseRemoval
	no := errors.New("no")
	if _, e = h.RemoveDatabase(t.Context(), s.Domain, "analytics", "test", func(p DatabaseRemoval) error { plan = p; return no }); !errors.Is(e, no) {
		t.Fatal(e)
	}
	if plan.Domain != s.Domain || plan.Database.Physical() != "analytics" || !slices.Equal(plan.Users, []string{"anna"}) || !slices.Equal(plan.Variables, furtherNames("ANALYTICS_")) || plan.Continuing {
		t.Errorf("%+v", plan)
	}
	same("a refusal")
	if h.archives(t) != backups {
		t.Error("made a backup before the answer")
	}
	h.pg.dump = func() error { return errors.New("disk full") }
	if _, e = h.RemoveDatabase(t.Context(), s.Domain, "analytics", "test", agreeRemoval); e == nil {
		t.Fatal("removed without a backup")
	}
	h.pg.dump = nil
	same("a failed backup")

	// The database server stops halfway.
	h.pg.fail = func() error { return errors.New("stopped") }
	if _, e = h.RemoveDatabase(t.Context(), s.Domain, "analytics", "test", agreeRemoval); e == nil || !strings.Contains(e.Error(), "database remove") {
		t.Fatal(e)
	}
	h.pg.fail = nil
	half, e := h.recorded(s.Domain)
	must(t, e)
	if half.Further[0].State != "removing" || !half.Provisioning() {
		t.Fatal(half.Further[0].State)
	}
	backups = h.archives(t)
	if _, e = h.Backup(t.Context(), s.Domain, "test"); e == nil {
		t.Error("backed up half a database")
	}
	if _, e = h.CreateDatabase(t.Context(), s.Domain, site.DatabaseChoice{Name: "analytics"}); e == nil || !strings.Contains(e.Error(), "database remove") {
		t.Error("created over a removal", e)
	}
	// The dashboard shows it for what it is, and offers no way to create it.
	list, e := h.ManagementDatabases(t.Context(), s.ID)
	must(t, e)
	if len(list) != 2 || list[0].Removing || !list[1].Removing || list[1].Status != "incomplete" {
		t.Errorf("%+v", list)
	}
	for op, in := range map[string]management.Selection{
		"database-create": {Name: "analytics"}, "database-user-add": {Database: "analytics", Name: "ben", Permission: site.UserRead},
		management.ApplicationPassword: {Database: "analytics"}, "restart": {},
	} {
		_, _, e = h.ManagementDeployment(t.Context(), s.ID, op, in)
		if want := op != "restart"; want != errors.Is(e, agent.Refusal("database_incomplete")) {
			t.Error(op, e)
		}
	}
	if e = h.Delete(t.Context(), s.Domain, Confirmation(half)); e == nil {
		t.Error("retired during a removal")
	}
	done, e := h.RemoveDatabase(t.Context(), s.Domain, "analytics", "test", func(p DatabaseRemoval) error { plan = p; return nil })
	must(t, e)
	if !plan.Continuing || done.Backup != "" || h.archives(t) != backups || !slices.Equal(h.pg.removed, []string{"analytics"}) {
		t.Errorf("%+v %v", plan, h.pg.removed)
	}
	after, e := h.recorded(s.Domain)
	must(t, e)
	// The next start of the site no longer gets the variables.
	if len(after.Further) != 0 || after.Database != s.Database || after.Config != s.Config+1 || after.Revision != s.Revision {
		t.Fatalf("%+v", after)
	}
	for _, v := range h.values(t, after, after.Config).Values {
		if strings.HasPrefix(v, "ANALYTICS_") {
			t.Error("kept a variable")
		}
	}
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		return db.BackupReady("")
	}))
	_, e = h.Backup(t.Context(), s.Domain, "test")
	must(t, e)
	// The names are free again, also that of the added user.
	_, e = h.CreateDatabase(t.Context(), s.Domain, site.DatabaseChoice{Name: "analytics", Owner: "anna"})
	must(t, e)
}

// The backup that comes first holds the database.
func TestRemovedDatabaseIsInBackup(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	h.add(t, s, management.Selection{Name: "analytics"})
	p, e := h.RemoveDatabase(t.Context(), s.Domain, "analytics", "test", agreeRemoval)
	must(t, e)
	r, e := h.VerifyBackup(p.Backup)
	must(t, e)
	if r.Scope != s.ID {
		t.Fatal(r.Scope)
	}
}

// Nothing about a removed database stays in the inventory but its history.
func TestRemovedDatabaseLeavesNoSecret(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	secrets := func() (names []string) {
		db, e := sql.Open("sqlite", h.host.database())
		must(t, e)
		defer db.Close()
		rows, e := db.Query("SELECT name FROM secrets ORDER BY name")
		must(t, e)
		defer rows.Close()
		for rows.Next() {
			var n string
			must(t, rows.Scan(&n))
			names = append(names, n)
		}
		return
	}
	before := secrets()
	h.add(t, s, management.Selection{Name: "analytics"})
	_, e := h.AddDatabaseUser(t.Context(), s.Domain, "analytics", site.DatabaseUser{Name: "anna", Role: site.UserRead})
	must(t, e)
	if len(secrets()) != len(before)+3 {
		t.Fatal(secrets())
	}
	_, e = h.RemoveDatabase(t.Context(), s.Domain, "analytics", "test", agreeRemoval)
	must(t, e)
	if got := secrets(); !slices.Equal(got, before) {
		t.Error(got)
	}
}

// The answer counts for the database that was shown, not for a later one with
// the same name.
func TestRemoveDatabaseChangedMeanwhile(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	h.add(t, s, management.Selection{Name: "analytics"})
	_, e := h.RemoveDatabase(t.Context(), s.Domain, "analytics", "test", func(DatabaseRemoval) error {
		_, e := h.RemoveDatabase(t.Context(), s.Domain, "analytics", "test", agreeRemoval)
		must(t, e)
		_, e = h.CreateDatabase(t.Context(), s.Domain, site.DatabaseChoice{Name: "analytics"})
		return e
	})
	if !errors.Is(e, errRemovalChanged) || len(h.pg.removed) != 1 {
		t.Fatal(e, h.pg.removed)
	}
}
