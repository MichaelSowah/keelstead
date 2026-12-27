// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"os"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

// The requests of the dashboard and the terminal on a real server.
func TestDatabaseUsersOnPostgreSQL(t *testing.T) {
	requireBackupLab(t)
	m, _, _ := deploymentLabKey(t, 30)
	ctx := t.Context()
	s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	_, e = m.CreateDatabase(ctx, s.Domain, site.DatabaseChoice{Name: "shop"})
	must(t, e)
	s, e = m.recorded(s.Domain)
	must(t, e)
	d := s.Database
	run := func(op string, in management.Selection, password string) agent.Job {
		t.Helper()
		j, r := reviewDeployment(t, m, s, op, in)
		r.Selection.Password = password
		if out := m.Execute(ctx, j, r, func() bool { return true }); out != labDone || m.Recover(j) != out {
			t.Fatal(op, out)
		}
		return j
	}
	healthy := func() {
		t.Helper()
		// Opens the database with both stored passwords.
		_, e := m.Database(ctx, s.Domain, "shop")
		must(t, e)
	}
	anna := site.DatabaseUser{Name: "anna", Role: site.UserMigration}
	run("database-user-add", management.Selection{Database: "shop", Name: "anna", Permission: anna.Role}, labPassword)
	must(t, postgres.CheckUser(ctx, d, anna, labPassword))
	const second = "ABCDEFabcdefghijklmnopqrstuvwxyz"
	run("database-user-password", management.Selection{Database: "shop", Name: "anna"}, second)
	must(t, postgres.CheckUser(ctx, d, anna, second))
	run("database-user-password", management.Selection{Database: "shop", Name: "shop_owner"}, second)
	healthy()

	// The agent died after it recorded the change.
	in := management.Selection{Database: "shop", Name: "otto", Permission: site.UserRead}
	j, _ := reviewDeployment(t, m, s, "database-user-add", in)
	key, e := os.ReadFile(m.host.key())
	must(t, e)
	otto := site.DatabaseUser{Name: "otto", Role: site.UserRead}
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		must(t, db.BeginRequest(j.ID, j.Operation, s.ID, j.Fingerprint))
		_, e := beginLogin(db, key, s, d, otto, j.Operation, labPassword)
		return e
	}))
	if out := m.Recover(j); out != labDone {
		t.Fatal(out)
	}
	must(t, postgres.CheckUser(ctx, d, otto, labPassword))

	run("database-user-remove", management.Selection{Database: "shop", Name: "anna"}, "")
	healthy()
	pw, e := m.ChangeDatabasePassword(ctx, s.Domain, "shop", "otto")
	must(t, e)
	must(t, postgres.CheckUser(ctx, d, otto, pw))
	must(t, m.RemoveDatabaseUser(ctx, s.Domain, "shop", "otto"))
	users, e := postgres.Users(ctx, d)
	must(t, e)
	if len(users) != 0 {
		t.Fatal(users)
	}
	healthy()
	must(t, postgres.InspectManaged(ctx, d, true))

	must(t, m.Authorize(s.Domain, stageRepo))
	c, e := m.Launch(ctx, s.Domain, sourceImage, 0)
	must(t, e)
	must(t, m.Activate(ctx, s.Domain, c.ID, "local", 0))
	s, e = m.recorded(s.Domain)
	must(t, e)
	app := func() (pw string) {
		must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) (e error) {
			pw, e = db.Password(key, s, false)
			return e
		}))
		return
	}
	old := app()
	run(appPassword, management.Selection{Database: "shop"}, "")
	if app() == old {
		t.Fatal("the application's password did not change")
	}
	healthy()
	users, e = postgres.Users(ctx, d)
	must(t, e)
	if len(users) != 0 {
		t.Fatal(users)
	}
	must(t, postgres.InspectManaged(ctx, d, true))
}
