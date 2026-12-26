// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func (h *setupHost) laravel(t *testing.T) site.Site {
	t.Helper()
	id := uuid.NewString()
	if _, out := h.run(t, id, "setup", laravelForm()); out.State != agent.Success {
		t.Fatal(out)
	}
	return h.online(t, id)
}

func (h *setupHost) add(t *testing.T, s site.Site, in management.Selection) (management.DeploymentPlan, agent.Job, agent.Result) {
	t.Helper()
	p, _, e := h.ManagementDeployment(t.Context(), s.ID, "database-create", in)
	must(t, e)
	j, r := reviewDeployment(t, h.SiteManager, s, "database-create", in)
	return p, j, h.Execute(t.Context(), j, r, func() bool { return true })
}

func (h *setupHost) values(t *testing.T, s site.Site, config int64) site.Environment {
	t.Helper()
	var env site.Environment
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) (e error) {
		c := s.Active
		c.Config = config
		env, e = h.environment(db, s, c)
		return e
	}))
	return env
}

func furtherNames(prefix string) (out []string) {
	for _, n := range []string{"DATABASE_URL", "DB_URL", "DB_CONNECTION", "DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"} {
		out = append(out, prefix+n)
	}
	return
}

func TestFurtherDatabase(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	if s.Database.Physical() != "store" || s.Database.Role(true) != "store_owner" || s.Database.Role(false) != "store_app" {
		t.Fatal(s.Database)
	}
	before := h.values(t, s, s.Active.Config)
	p, j, out := h.add(t, s, management.Selection{Name: "analytics", Owner: "boss"})
	if p.Database != "analytics" || p.DatabaseOwner != "boss" || p.DatabaseUser != "analytics_app" || !slices.Equal(p.Supplied, furtherNames("ANALYTICS_")) || len(p.LeftAlone) != 0 || len(p.Requires) != 0 {
		t.Fatalf("%+v", p)
	}
	if out != (agent.Result{State: agent.Success, Info: "complete"}) || h.Recover(j) != out {
		t.Fatal(out, h.Recover(j))
	}
	after, e := h.recorded(s.Domain)
	must(t, e)
	if after.Database != s.Database || len(after.Further) != 1 || after.Further[0].State != "complete" || after.Config != s.Config+1 || after.Revision != s.Revision {
		t.Fatalf("%+v", after)
	}
	// The running version keeps what it started with until the next restart.
	if now := h.values(t, after, after.Active.Config); !slices.Equal(now.Values, before.Values) {
		t.Fatal("changed the running version")
	}
	next := h.values(t, after, after.Config)
	for _, v := range before.Values {
		if !slices.Contains(next.Values, v) {
			t.Error("lost a variable of the main database")
		}
	}
	if len(next.Values) != len(before.Values)+8 {
		t.Error("expected eight more variables", len(before.Values), len(next.Values))
	}
	password := envValue(t, next, "ANALYTICS_DB_PASSWORD")
	if envValue(t, next, "ANALYTICS_DB_DATABASE") != "analytics" || envValue(t, next, "ANALYTICS_DB_USERNAME") != "analytics_app" || envValue(t, next, "ANALYTICS_DB_HOST") != site.Socket ||
		password == envValue(t, next, "DB_PASSWORD") || !slices.Contains(next.Mask, password) || !strings.Contains(envValue(t, next, "ANALYTICS_DATABASE_URL"), "/analytics?") {
		t.Error("wrong connection")
	}

	list, e := h.ManagementDatabases(t.Context(), s.ID)
	must(t, e)
	if len(list) != 2 || !list[0].Main || list[0].Name != "store" || list[0].Owner != "store_owner" || !list[0].Applied || list[1].Main || list[1].Name != "analytics" || list[1].Owner != "boss" || list[1].Applied || list[1].Status != "ready" {
		t.Fatalf("%+v", list)
	}
	if !slices.Equal(list[1].Variables, furtherNames("ANALYTICS_")) || !slices.Contains(list[0].Variables, "DB_HOST") || !slices.Contains(list[0].Variables, "PGHOST") {
		t.Error(list[0].Variables, list[1].Variables)
	}
}

// A connection the developer typed wins, for that database only.
func TestDeveloperConnectionWins(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	_, e := h.ChangeSettings(s.Domain, map[string]site.Setting{"ANALYTICS_DB_HOST": {Value: "elsewhere.test"}})
	must(t, e)
	s, e = h.recorded(s.Domain)
	must(t, e)
	p, _, out := h.add(t, s, management.Selection{Name: "analytics"})
	if out.State != agent.Success || len(p.Supplied) != 0 || !slices.Equal(p.LeftAlone, furtherNames("ANALYTICS_")) {
		t.Fatal(out, p.Supplied, p.LeftAlone)
	}
	s, e = h.recorded(s.Domain)
	must(t, e)
	env := h.values(t, s, s.Config)
	if envValue(t, env, "ANALYTICS_DB_HOST") != "elsewhere.test" || envValue(t, env, "DB_DATABASE") != "store" {
		t.Fatal("wrong connection")
	}
	if slices.ContainsFunc(env.Values, func(v string) bool { return strings.HasPrefix(v, "ANALYTICS_DB_PASSWORD=") }) {
		t.Fatal("gave half of a connection")
	}
}

func TestFurtherDatabaseRefusals(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	ask := func(in management.Selection) error {
		_, _, e := h.ManagementDeployment(t.Context(), s.ID, "database-create", in)
		return e
	}
	for in, want := range map[[2]string][2]string{
		{"store", ""}:              {"database_exists", "name"},
		{"postgres", ""}:           {"name_reserved", "name"},
		{"fine", "ks_owner"}:       {"name_reserved", "owner"},
		{"fine", "store_owner"}:    {"name_taken", "owner"},
		{"Fine", ""}:               {"invalid", "name"},
		{"fine", "bad owner"}:      {"invalid", "owner"},
		{"store_owner", "someone"}: {},
	} {
		e := ask(management.Selection{Name: in[0], Owner: in[1]})
		if want[0] == "" && e != nil || want[0] != "" && !errors.Is(e, agent.Refusal(want[0])) || site.RefusedField(e) != want[1] {
			t.Error(in, e, site.RefusedField(e))
		}
	}
	if e := ask(management.Selection{Name: "fine", Engine: "sqlite"}); !errors.Is(e, agent.Refusal("invalid")) {
		t.Error(e)
	}
	// Somebody else's database on the same server.
	h.pg.taken = []string{"theirs"}
	if e := ask(management.Selection{Name: "theirs"}); !errors.Is(e, agent.Refusal("name_taken")) || site.RefusedField(e) != "name" {
		t.Error(e)
	}

	old := setupHostLab(t, 29)
	s, h = old.laravel(t), old
	if s.Database.Real != "" {
		t.Fatal("chosen names before the upgrade")
	}
	if e := ask(management.Selection{Name: "analytics"}); !errors.Is(e, agent.Refusal("database_upgrade")) {
		t.Error(e)
	}
}

// PostgreSQL failed half way. The site keeps running and restarting, and the
// same choice finishes the same database.
func TestInterruptedFurtherDatabase(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	h.pg.fail = func() error { return errors.New("lab failure") }
	choice := management.Selection{Name: "analytics"}
	_, j, out := h.add(t, s, choice)
	if out != (agent.Result{State: agent.Failed, Info: "database_incomplete"}) || h.Recover(j) != out {
		t.Fatal(out, h.Recover(j))
	}
	h.pg.fail = nil
	half, e := h.recorded(s.Domain)
	must(t, e)
	if len(half.Further) != 1 || half.Further[0].State != "provisioning" || half.Config != s.Config {
		t.Fatalf("%+v", half)
	}
	h.values(t, half, half.Config)
	list, e := h.ManagementDatabases(t.Context(), s.ID)
	must(t, e)
	if len(list) != 2 || list[1].Status != "incomplete" || list[0].Status != "ready" {
		t.Fatalf("%+v", list)
	}
	if _, _, e = h.ManagementDeployment(t.Context(), s.ID, "database-create", management.Selection{Name: "other"}); !errors.Is(e, agent.Refusal("database_incomplete")) {
		t.Error("started a second one", e)
	}
	// A saved variable would take the number this database is waiting for.
	if _, e = h.ChangeSettings(s.Domain, map[string]site.Setting{"A": {Value: "b"}}); e == nil {
		t.Error("changed a variable in between")
	}
	p, _, out := h.add(t, half, choice)
	if !p.Continuing || out.State != agent.Success {
		t.Fatal(p.Continuing, out)
	}
	done, e := h.recorded(s.Domain)
	must(t, e)
	if done.Further[0].ID != half.Further[0].ID || done.Further[0].State != "complete" {
		t.Fatalf("%+v", done.Further)
	}
}

// Both addresses begin with store. Nobody typed a name, so the next free one
// is used and shown in the review.
func TestSetupFindsAFreeName(t *testing.T) {
	h := setupHostLab(t, 30)
	h.pg.taken = []string{"store_2"}
	h.laravel(t)
	h.pg.tables = false // The simulated server has one switch for all databases.
	form := laravelForm()
	form.Domain, form.Variables = "store.other.test", nil
	// The simulated Docker keeps the background work of all sites in one list.
	form.Workers, form.Scheduler = 0, false
	id := uuid.NewString()
	p, j, r := h.review(t, id, "setup", form)
	if p.Database != "store_3" {
		t.Fatal(p.Database)
	}
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	s, e := h.recorded(form.Domain)
	must(t, e)
	if s.ID != id || s.Revision != 1 || s.Database.State != "complete" || s.Database.Physical() != "store_3" || s.Database.Role(true) != "store_3_owner" {
		t.Fatalf("%+v", s)
	}
}

func TestDatabaseCommand(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	h.pg.taken = []string{"theirs"}
	ctx := context.Background()
	if _, e := h.CreateDatabase(ctx, s.Domain, site.DatabaseChoice{Name: "theirs"}); !errors.Is(e, site.ErrNameTaken) {
		t.Error(e)
	}
	d, e := h.CreateDatabase(ctx, s.Domain, site.DatabaseChoice{Name: "analytics", Owner: "boss"})
	must(t, e)
	if d.Physical() != "analytics" || d.Role(true) != "boss" || d.State != "complete" {
		t.Fatal(d)
	}
	again, e := h.CreateDatabase(ctx, s.Domain, site.DatabaseChoice{Name: "analytics", Owner: "boss"})
	must(t, e)
	if again != d {
		t.Fatal(again)
	}
	for _, name := range []string{"store", "analytics"} {
		if d, e = h.Database(ctx, s.Domain, name); e != nil || d.Name != name {
			t.Error(name, d, e)
		}
	}
	if _, e = h.Database(ctx, s.Domain, "none"); e == nil {
		t.Error("found a database that does not exist")
	}
}

// keelstead site create --database=postgresql stops halfway. The same command
// finishes the same database, also when its name is not the first choice.
func TestSiteCreateFinishesItsDatabase(t *testing.T) {
	h := setupHostLab(t, 30)
	h.pg.taken = []string{"shop"}
	spec := site.Spec{Domain: "shop.test", Type: "php", Port: 8080, Health: "/"}
	ctx := t.Context()
	_, e := h.Create(spec)
	must(t, e)
	h.pg.fail = func() error { return errors.New("interrupted") }
	if _, e = h.SiteDatabase(ctx, spec.Domain, site.PostgreSQL); e == nil {
		t.Fatal("not interrupted")
	}
	half, e := h.recorded(spec.Domain)
	must(t, e)
	if half.Database.Physical() != "shop_2" || half.Database.State != "provisioning" {
		t.Fatalf("%+v", half.Database)
	}
	h.pg.fail = nil
	_, e = h.Create(spec)
	must(t, e)
	d, e := h.SiteDatabase(ctx, spec.Domain, site.PostgreSQL)
	must(t, e)
	done, e := h.recorded(spec.Domain)
	must(t, e)
	if d != done.Database || d.ID != half.Database.ID || d.State != "complete" || len(done.Further) != 0 {
		t.Fatalf("%+v", done)
	}
}

// Without an answer from the server, nobody knows whether a name is free.
func TestDatabaseServerDoesNotAnswer(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	h.pg.down = errors.New("no answer from /private/socket")
	_, _, e := h.ManagementDeployment(t.Context(), s.ID, "database-create", management.Selection{Name: "analytics"})
	var code agent.Refusal
	if !errors.As(e, &code) || code != "unavailable" {
		t.Fatal(e)
	}
	if _, e = h.CreateDatabase(t.Context(), s.Domain, site.DatabaseChoice{Name: "analytics"}); e == nil {
		t.Fatal("created without a check")
	}
	after, e := h.recorded(s.Domain)
	must(t, e)
	if !after.Equal(s) {
		t.Fatalf("%+v", after)
	}
}

// While a database is only half there, whatever needs a whole one says so with
// the same word. The page then points to the database, not to a stale review.
func TestUnfinishedDatabaseRefusals(t *testing.T) {
	stop := errors.New("lab failure")
	for state, begin := range map[string]func(*testing.T, *setupHost, site.Site){
		"setup": func(t *testing.T, h *setupHost, s site.Site) {
			h.pg.fail = func() error { return stop }
			if _, _, out := h.add(t, s, management.Selection{Name: "analytics"}); out.Info != "database_incomplete" {
				t.Fatal(out)
			}
		},
		"removal": func(t *testing.T, h *setupHost, s site.Site) {
			if _, _, out := h.add(t, s, management.Selection{Name: "analytics"}); out.State != agent.Success {
				t.Fatal(out)
			}
			h.pg.fail = func() error { return stop }
			if _, e := h.RemoveDatabase(t.Context(), s.Domain, "analytics", "test", agreeRemoval); e == nil {
				t.Fatal("removed")
			}
		},
	} {
		h := setupHostLab(t, 30)
		s := h.laravel(t)
		begin(t, h, s)
		h.pg.fail = nil
		s, e := h.recorded(s.Domain)
		must(t, e)
		value := "b"
		variable := management.Selection{Name: "A", Kind: "setting", Mode: "add", Value: &value}
		_, digest, _ := strings.Cut(s.Active.Image, "@")
		for _, c := range []struct {
			op string
			in management.Selection
		}{
			{"database-create", management.Selection{Name: "other"}},
			{"env-set", variable},
			{"uploads-enable", management.Selection{}},
			{"retire", management.Selection{}},
			{"stage-prepare", management.Selection{StageDomain: "stage.test"}},
			{"site-backup-offsite", management.Selection{}},
			{"host-backup", management.Selection{Mode: "local"}},
			{"update", management.Selection{Digest: digest, Backup: true}},
			{"update", management.Selection{Digest: digest, Migrate: true}},
		} {
			id := s.ID
			if management.ServerAction(c.op) {
				id = ""
			}
			if _, _, e := h.ManagementDeployment(t.Context(), id, c.op, c.in); !errors.Is(e, agent.Refusal("database_incomplete")) {
				t.Error(state, c.op, e)
			}
		}
		if _, _, e := h.ManagementBackup(t.Context(), s.ID, s.Revision); !errors.Is(e, agent.Refusal("database_incomplete")) {
			t.Error(state, "backup", e)
		}
		// What leaves the databases alone still works.
		for op, in := range map[string]management.Selection{"restart": {}, "update": {Digest: digest}} {
			if _, _, e := h.ManagementDeployment(t.Context(), s.ID, op, in); e != nil {
				t.Error(state, op, e)
			}
		}
		list, e := h.ManagementDatabases(t.Context(), s.ID)
		must(t, e)
		half := list[1]
		if half.Status != "incomplete" || half.Removing != (state == "removal") || half.Applied || half.Access != "" || list[0].Status != "ready" {
			t.Errorf("%s: %+v", state, list)
		}
		// Its logins wait for the database. They have no change of their own.
		for _, u := range half.Users {
			if u.PendingAction != "" || u.Status != "incomplete" {
				t.Errorf("%s: %+v", state, u)
			}
		}
	}
}

// The name for a connection over SSH is the one the database server knows.
func TestConnectionDatabase(t *testing.T) {
	for schema, want := range map[int]string{29: "", 30: "store"} {
		h := setupHostLab(t, schema)
		s := h.laravel(t)
		if want == "" {
			want = "ks_" + strings.ReplaceAll(s.Database.ID, "-", "")
		}
		list, e := h.ManagementDatabases(t.Context(), s.ID)
		must(t, e)
		if len(list) != 1 || list[0].ConnectionDatabase != want {
			t.Errorf("%d: %+v", schema, list)
		}
	}
}
