// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const labPassword = "abcdefghijklmnopqrstuvwxyzABCDEF"

func (h *setupHost) user(t *testing.T, s site.Site, op string, in management.Selection) (agent.Job, agent.Result) {
	t.Helper()
	j, r := reviewDeployment(t, h.SiteManager, s, op, in)
	// The agent adds it when it accepts the request.
	if management.MakesPassword(op) {
		r.Selection.Password = in.Password
		if in.Password == "" {
			r.Selection.Password = labPassword
		}
	}
	return j, h.Execute(t.Context(), j, r, func() bool { return true })
}

func (h *setupHost) logins(t *testing.T, s site.Site) (out []string) {
	t.Helper()
	list, e := h.ManagementDatabases(t.Context(), s.ID)
	must(t, e)
	for _, u := range list[0].Users {
		v := strings.TrimSpace(u.Name + " " + u.Permission + " " + u.Status + " " + u.PendingAction)
		if u.System {
			v += " system"
		}
		out = append(out, v)
	}
	return
}

func (h *setupHost) password(t *testing.T, s site.Site, migration bool) (pw string) {
	t.Helper()
	key, e := os.ReadFile(h.host.key())
	must(t, e)
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) (e error) {
		pw, e = db.Password(key, s, migration)
		return e
	}))
	return
}

var labDone = agent.Result{State: agent.Success, Info: "complete"}

func TestDatabaseUserActions(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	system := []string{"store_owner owner ready system", "store_app application ready system"}
	if got := h.logins(t, s); !slices.Equal(got, system) {
		t.Fatal(got)
	}
	add := management.Selection{Database: "store", Name: "anna", Permission: site.UserRead}
	p, _, e := h.ManagementDeployment(t.Context(), s.ID, "database-user-add", add)
	must(t, e)
	if p.Database != "store" || p.DatabaseUser != "anna" || p.Permission != "read" || p.Continuing {
		t.Fatalf("%+v", p)
	}
	j, out := h.user(t, s, "database-user-add", add)
	if out != labDone || h.Recover(j) != out {
		t.Fatal(out, h.Recover(j))
	}
	first := h.pg.logins["anna"]
	if !strings.HasPrefix(first, "SCRAM-SHA-256$") || strings.Contains(first, labPassword) {
		t.Fatal("the server got something else than a verifier")
	}
	if got := h.logins(t, s); !slices.Equal(got, append(slices.Clone(system), "anna read ready")) {
		t.Fatal(got)
	}
	after, e := h.recorded(s.Domain)
	must(t, e)
	if after.Config != s.Config || after.Revision != s.Revision {
		t.Fatal("a user of the database changed the site")
	}

	change := management.Selection{Database: "store", Name: "anna"}
	if _, out = h.user(t, s, "database-user-password", change); out != labDone || h.pg.logins["anna"] == first {
		t.Fatal(out)
	}
	if _, out = h.user(t, s, "database-user-remove", change); out != labDone || h.pg.logins["anna"] != "" {
		t.Fatal(out)
	}
	if got := h.logins(t, s); !slices.Equal(got, system) {
		t.Fatal(got)
	}

	// The owner runs the site's own migrations, so Keelstead keeps this one.
	owner := h.password(t, s, true)
	if _, out = h.user(t, s, "database-user-password", management.Selection{Database: "store", Name: "store_owner"}); out != labDone {
		t.Fatal(out)
	}
	if owner == labPassword || h.password(t, s, true) != labPassword || h.pg.logins["store_owner"] != labPassword {
		t.Fatal("the owner's password differs from the stored one")
	}
	if got := h.logins(t, s); !slices.Equal(got, system) {
		t.Fatal(got)
	}
}

func TestDatabaseUserRefusals(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	h.pg.taken = []string{"theirs"}
	if _, out := h.user(t, s, "database-user-add", management.Selection{Database: "store", Name: "anna", Permission: "read"}); out != labDone {
		t.Fatal(out)
	}
	// Somebody made the same login after the review. Nothing is left behind.
	h.pg.fail = func() error { return site.ErrNameTaken }
	if _, out := h.user(t, s, "database-user-add", management.Selection{Database: "store", Name: "late", Permission: "read"}); out != (agent.Result{State: agent.Failed, Info: "name_taken"}) {
		t.Fatal(out)
	}
	h.pg.fail = nil
	if got := h.logins(t, s); len(got) != 3 {
		t.Fatal(got)
	}
	for _, tc := range []struct{ op, database, name, permission, want string }{
		{"add", "store", "anna", "read", "name_taken"},
		{"add", "store", "anna", "write", "name_taken"},
		{"add", "store", "store_app", "read", "name_taken"},
		{"add", "store", "theirs", "read", "name_taken"},
		{"add", "store", "postgres", "read", "name_reserved"},
		{"add", "store", "ks_somebody", "read", "name_reserved"},
		{"add", "none", "otto", "read", "not_found"},
		{"password", "store", "otto", "", "not_found"},
		// Its password has its own action, which keeps the site online.
		{"password", "store", "store_app", "", "not_found"},
		{"password", "none", "anna", "", "not_found"},
		{"remove", "store", "otto", "", "not_found"},
		{"remove", "store", "store_owner", "", "not_found"},
		{"remove", "store", "store_app", "", "not_found"},
	} {
		_, _, e := h.ManagementDeployment(t.Context(), s.ID, "database-user-"+tc.op, management.Selection{Database: tc.database, Name: tc.name, Permission: tc.permission})
		if !errors.Is(e, agent.Refusal(tc.want)) {
			t.Error(tc, e)
		}
	}

	old := setupHostLab(t, 29)
	s = old.laravel(t)
	if _, _, e := old.ManagementDeployment(t.Context(), s.ID, "database-user-add", management.Selection{Database: s.Database.Name, Name: "anna", Permission: "read"}); !errors.Is(e, agent.Refusal("database_upgrade")) {
		t.Error(e)
	}
	// Changing the owner's password needs no new storage.
	if _, out := old.user(t, s, "database-user-password", management.Selection{Database: s.Database.Name, Name: s.Database.Role(true)}); out != labDone || old.password(t, s, true) != labPassword {
		t.Error(out)
	}
}

// PostgreSQL fails half way. The site keeps running and backups go on. The
// same request finishes the change, or a removal ends it.
func TestInterruptedDatabaseUser(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	add := management.Selection{Database: "store", Name: "anna", Permission: site.UserMigration}
	failed := agent.Result{State: agent.Failed, Info: "user_incomplete"}
	broken := func() error { return errors.New("lab failure") }
	h.pg.fail = broken
	j, out := h.user(t, s, "database-user-add", add)
	if out != failed || h.Recover(j) != out {
		t.Fatal(out, h.Recover(j))
	}
	if got := h.logins(t, s); got[2] != "anna migration incomplete adding" {
		t.Fatal(got)
	}
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error { return db.BackupReady("") }))
	h.pg.fail = nil
	p, _, e := h.ManagementDeployment(t.Context(), s.ID, "database-user-add", add)
	must(t, e)
	if !p.Continuing {
		t.Fatal("did not say that it continues")
	}
	if _, out = h.user(t, s, "database-user-add", add); out != labDone {
		t.Fatal(out)
	}

	h.pg.fail = broken
	if _, out = h.user(t, s, "database-user-password", management.Selection{Database: "store", Name: "store_owner"}); out != failed {
		t.Fatal(out)
	}
	if got := h.logins(t, s); got[0] != "store_owner owner incomplete password system" {
		t.Fatal(got)
	}
	remove := management.Selection{Database: "store", Name: "anna"}
	if _, out = h.user(t, s, "database-user-password", remove); out != failed {
		t.Fatal(out)
	}
	if got := h.logins(t, s); got[2] != "anna migration incomplete password" {
		t.Fatal(got)
	}
	if _, out = h.user(t, s, "database-user-remove", remove); out != failed {
		t.Fatal(out)
	}
	if got := h.logins(t, s); got[2] != "anna migration incomplete removing" {
		t.Fatal(got)
	}
	h.pg.fail = nil
	// A migration user could change the owner's password, so its removal sets
	// that one again. It also finishes the change from before.
	if _, out = h.user(t, s, "database-user-remove", remove); out != labDone {
		t.Fatal(out)
	}
	if got := h.logins(t, s); len(got) != 2 || got[0] != "store_owner owner ready system" || h.pg.logins["store_owner"] != labPassword || h.password(t, s, true) != labPassword {
		t.Fatal(got)
	}
}

// The agent died while it worked. After the restart it finishes the change
// from its own records, so the password that was shown is the right one.
func TestDatabaseUserAfterACrash(t *testing.T) {
	for _, name := range []string{"anna", "store_owner"} {
		h := setupHostLab(t, 30)
		s := h.laravel(t)
		op, in := "database-user-add", management.Selection{Database: "store", Name: name, Permission: site.UserRead}
		if name == "store_owner" {
			op, in.Permission = "database-user-password", ""
		}
		j, r := reviewDeployment(t, h.SiteManager, s, op, in)
		r.Selection.Password = labPassword
		h.pg.fail = func() error { panic("the agent died") }
		func() {
			defer func() { _ = recover() }()
			h.Execute(t.Context(), j, r, func() bool { return true })
		}()
		h.pg.fail = nil
		if out := h.Recover(j); out != labDone || h.Recover(j) != out {
			t.Fatal(name, out)
		}
		if h.pg.logins[name] == "" || name == "store_owner" && h.password(t, s, true) != labPassword {
			t.Fatal(name, "not finished")
		}
		for _, v := range h.logins(t, s) {
			if !strings.Contains(v, " ready") {
				t.Error(v)
			}
		}
	}

	// It died before it recorded anything, or the server still does not answer.
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	in := management.Selection{Database: "store", Name: "anna", Permission: site.UserRead}
	j, _ := reviewDeployment(t, h.SiteManager, s, "database-user-add", in)
	j.ID = uuid.NewString()
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		return db.BeginRequest(j.ID, j.Operation, s.ID, j.Fingerprint)
	}))
	if out := h.Recover(j); out != (agent.Result{State: agent.Failed, Info: "user_incomplete"}) || h.Recover(j) != out {
		t.Fatal(out)
	}
}

func TestDatabaseUserCommands(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	ctx := t.Context()
	u := site.DatabaseUser{Name: "anna", Role: site.UserWrite}
	pw, e := h.AddDatabaseUser(ctx, s.Domain, "store", u)
	must(t, e)
	if len(pw) != 32 || h.pg.users["anna"] != u {
		t.Fatal(h.pg.users)
	}
	if _, e = h.AddDatabaseUser(ctx, s.Domain, "store", u); !errors.Is(e, site.ErrNameTaken) {
		t.Error(e)
	}
	next, e := h.ChangeDatabasePassword(ctx, s.Domain, "store", "anna")
	must(t, e)
	if next == pw || len(next) != 32 {
		t.Error("not a new password")
	}
	if pw, e = h.ChangeDatabasePassword(ctx, s.Domain, "store", "store_owner"); e != nil || h.password(t, s, true) != pw {
		t.Error(e)
	}
	must(t, h.RemoveDatabaseUser(ctx, s.Domain, "store", "anna"))
	if len(h.pg.users) != 0 || h.RemoveDatabaseUser(ctx, s.Domain, "store", "anna") == nil || h.RemoveDatabaseUser(ctx, s.Domain, "store", "store_owner") == nil {
		t.Error(h.pg.users)
	}
}

// Another person's user can take the same name between review and confirmation.
func TestUserReviewNeedsTheSameUser(t *testing.T) {
	add := management.Selection{Database: "store", Name: "anna", Permission: site.UserRead}
	who := management.Selection{Database: "store", Name: "anna"}
	for _, op := range []string{"database-user-password", "database-user-remove"} {
		for name, meanwhile := range map[string]func(*testing.T, *setupHost, site.Site){
			"made again": func(t *testing.T, h *setupHost, s site.Site) {
				if _, out := h.user(t, s, "database-user-remove", who); out != labDone {
					t.Fatal(out)
				}
				if _, out := h.user(t, s, "database-user-add", add); out != labDone {
					t.Fatal(out)
				}
			},
			"another password": func(t *testing.T, h *setupHost, s site.Site) {
				if _, out := h.user(t, s, "database-user-password", who); out != labDone {
					t.Fatal(out)
				}
			},
		} {
			t.Run(op+" "+name, func(t *testing.T) {
				h := setupHostLab(t, 30)
				s := h.laravel(t)
				if _, out := h.user(t, s, "database-user-add", add); out != labDone {
					t.Fatal(out)
				}
				j, r := reviewDeployment(t, h.SiteManager, s, op, who)
				r.Selection.Password = strings.ToUpper(labPassword)
				if op == "database-user-remove" {
					r.Selection.Password = ""
				}
				meanwhile(t, h, s)
				now := h.pg.logins["anna"]
				if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.Info != "stale_plan" || now == "" || h.pg.logins["anna"] != now {
					t.Fatal(out)
				}
				// A new review works.
				if _, out := h.user(t, s, op, who); out != labDone {
					t.Fatal(out)
				}
			})
		}
	}
	owner := func(s site.Site) management.Selection {
		return management.Selection{Database: "store", Name: s.Database.Role(true)}
	}
	unfinished := func(t *testing.T, h *setupHost, s site.Site) {
		t.Helper()
		h.pg.fail = func() error { return errors.New("PostgreSQL does not answer") }
		if _, out := h.user(t, s, "database-user-password", owner(s)); out.Info != "user_incomplete" {
			t.Fatal(out)
		}
		h.pg.fail = nil
	}
	changed := func(t *testing.T, h *setupHost, s site.Site) {
		t.Helper()
		if _, out := h.user(t, s, "database-user-password", owner(s)); out != labDone {
			t.Fatal(out)
		}
	}
	nothing := func(*testing.T, *setupHost, site.Site) {}
	for _, c := range []struct {
		name              string
		schema            int
		before, meanwhile func(*testing.T, *setupHost, site.Site)
	}{
		{"another password", 30, nothing, changed},
		{"another password before schema 30", 29, nothing, changed},
		{"another unfinished password", 30, unfinished, unfinished},
		{"an unfinished password finished and begun again", 30, unfinished, func(t *testing.T, h *setupHost, s site.Site) {
			changed(t, h, s)
			unfinished(t, h, s)
		}},
	} {
		t.Run("owner "+c.name, func(t *testing.T) {
			h := setupHostLab(t, c.schema)
			s := h.laravel(t)
			c.before(t, h, s)
			j, r := reviewDeployment(t, h.SiteManager, s, "database-user-password", owner(s))
			r.Selection.Password = strings.ToUpper(labPassword)
			c.meanwhile(t, h, s)
			now, login := h.password(t, s, true), h.pg.logins[owner(s).Name]
			if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.Info != "stale_plan" || h.password(t, s, true) != now || h.pg.logins[owner(s).Name] != login {
				t.Fatal(out)
			}
			// A new review works.
			changed(t, h, s)
			if h.password(t, s, true) != labPassword {
				t.Fatal("not the new password")
			}
		})
	}
	t.Run("owner, other users changed", func(t *testing.T) {
		h := setupHostLab(t, 30)
		s := h.laravel(t)
		j, r := reviewDeployment(t, h.SiteManager, s, "database-user-password", owner(s))
		r.Selection.Password = strings.ToUpper(labPassword)
		// Removing a migration user sets the owner's present password again.
		ben := management.Selection{Database: "store", Name: "ben", Permission: site.UserMigration}
		for _, c := range []struct {
			op string
			in management.Selection
		}{
			{"database-user-add", add}, {"database-user-password", who}, {"database-user-remove", who},
			{"database-user-add", ben}, {"database-user-remove", management.Selection{Database: "store", Name: "ben"}},
		} {
			if _, out := h.user(t, s, c.op, c.in); out != labDone {
				t.Fatal(c.op, out)
			}
		}
		if out := h.Execute(t.Context(), j, r, func() bool { return true }); out != labDone || h.password(t, s, true) != r.Selection.Password {
			t.Fatal(out)
		}
	})
	t.Run("other users changed", func(t *testing.T) {
		h := setupHostLab(t, 30)
		s := h.laravel(t)
		if _, out := h.user(t, s, "database-user-add", add); out != labDone {
			t.Fatal(out)
		}
		j, r := reviewDeployment(t, h.SiteManager, s, "database-user-remove", who)
		if _, out := h.user(t, s, "database-user-add", management.Selection{Database: "store", Name: "ben", Permission: site.UserWrite}); out != labDone {
			t.Fatal(out)
		}
		if out := h.Execute(t.Context(), j, r, func() bool { return true }); out != labDone {
			t.Fatal(out)
		}
	})
}
