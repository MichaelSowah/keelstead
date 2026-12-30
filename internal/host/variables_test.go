// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func variable(name, kind, mode, value string) management.NewVariable {
	return management.NewVariable{Name: name, Kind: kind, Mode: mode, Value: &value}
}

func linked(name, from string) management.NewVariable {
	return management.NewVariable{Name: name, Kind: "secret", Mode: "add", Link: from}
}

func several(restart bool, list ...management.NewVariable) management.Selection {
	return management.Selection{Variables: list, Count: len(list), Draft: "test", Restart: restart}
}

func TestSeveralVariables(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	in := several(true, variable("APP_DEBUG", "setting", "add", "false"), variable("MAIL_PASSWORD", "secret", "replace", "new-mail"), variable("EMPTY", "secret", "add", ""),
		linked("DB_PGSQL_HOST", "DB_HOST"), linked("DB_PGSQL_USERNAME", "DB_USERNAME"), linked("DB_PGSQL_PASSWORD", "DB_PASSWORD"), linked("DB_PGSQL_DATABASE", "DB_DATABASE"))
	after := applyDeployment(t, h.SiteManager, s, "env-set", in)
	if after.Revision != s.Revision+1 || after.Config != s.Config+1 || after.Active.Config != after.Config {
		t.Fatalf("%+v", after)
	}
	check := func(role string) {
		t.Helper()
		for name, values := range h.docker.running {
			env := site.Environment{Values: values}
			got := func(n string) string { return envValue(t, env, n) }
			if got("APP_DEBUG") != "false" || got("MAIL_PASSWORD") != "new-mail" || got("EMPTY") != "" || got("DB_PGSQL_HOST") != site.Socket || got("DB_PGSQL_DATABASE") != "store" ||
				got("DB_PGSQL_USERNAME") != role || got("DB_PGSQL_PASSWORD") != got("DB_PASSWORD") || !opens(h.pg.logins[role], got("DB_PGSQL_PASSWORD")) {
				t.Errorf("%s: %v", name, values)
			}
		}
	}
	check("store_app")
	// It follows a new password, and a migration gets the login of the owner.
	if _, out := h.user(t, after, appPassword, management.Selection{Database: "store"}); out != labDone {
		t.Fatal(out)
	}
	check("store_app")
	after, e := h.recorded(s.Domain)
	must(t, e)
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		env, e := h.commandEnvironment(db, after, after.Active, true)
		if e != nil {
			return e
		}
		if u, p := envValue(t, env, "DB_PGSQL_USERNAME"), envValue(t, env, "DB_PGSQL_PASSWORD"); u != "store_owner" || p == "" || p != envValue(t, env, "PGPASSWORD") || !slices.Contains(env.Mask, p) {
			t.Fatal(u)
		}
		return nil
	}))
	list, e := h.ManagementSettings(t.Context(), s.ID)
	must(t, e)
	from := ""
	for _, v := range list.Variables {
		if v.From != "" {
			from += v.Name + "=" + v.From + " "
			if !v.Secret || v.Value != nil {
				t.Fatalf("%+v", v)
			}
		}
	}
	if from != "DB_PGSQL_DATABASE=DB_DATABASE DB_PGSQL_HOST=DB_HOST DB_PGSQL_PASSWORD=DB_PASSWORD DB_PGSQL_USERNAME=DB_USERNAME " {
		t.Fatal(from)
	}
	// A plain value takes the place of a link, and a link can be removed.
	after = applyDeployment(t, h.SiteManager, after, "env-set", several(false, variable("DB_PGSQL_HOST", "secret", "replace", "db.example.com")))
	after = applyDeployment(t, h.SiteManager, after, "env-unset", management.Selection{Name: "DB_PGSQL_USERNAME"})
	env := h.values(t, after, after.Config)
	if envValue(t, env, "DB_PGSQL_HOST") != "db.example.com" || slices.ContainsFunc(env.Values, func(v string) bool { return strings.HasPrefix(v, "DB_PGSQL_USERNAME=") }) {
		t.Fatal(env.Values)
	}
}

func TestSeveralVariablesRefused(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	other, e := h.Create(site.Spec{Domain: "other.test", Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	many := []management.NewVariable{}
	for i := range 508 {
		many = append(many, variable(fmt.Sprintf("V%d", i), "secret", "add", ""))
	}
	for name, tc := range map[string]struct {
		site  site.Site
		list  []management.NewVariable
		code  agent.Refusal
		field string
	}{
		"supplied":          {s, []management.NewVariable{variable("A", "secret", "add", ""), variable("PGHOST", "secret", "add", "x")}, "managed_setting", "PGHOST"},
		"exists":            {s, []management.NewVariable{variable("A", "secret", "add", ""), variable("APP_ENV", "setting", "add", "x")}, "setting_conflict", "APP_ENV"},
		"is missing":        {s, []management.NewVariable{variable("A", "secret", "replace", "")}, "setting_conflict", "A"},
		"secret to setting": {s, []management.NewVariable{variable("MAIL_PASSWORD", "setting", "replace", "x")}, "setting_conflict", "MAIL_PASSWORD"},
		"too many":          {s, many, "too_many_variables", ""},
		"no database":       {other, []management.NewVariable{linked("MY_HOST", "DB_HOST")}, "link_unavailable", "MY_HOST"},
		"other engine":      {s, []management.NewVariable{linked("MY_SOCKET", "DB_SOCKET")}, "link_unavailable", "MY_SOCKET"},
		"supplied name":     {s, []management.NewVariable{linked("DB_HOST", "DB_HOST")}, "setting_conflict", ""},
		"twice":             {s, []management.NewVariable{variable("A", "secret", "add", ""), variable("A", "secret", "add", "")}, "setting_conflict", ""},
		"nothing":           {s, []management.NewVariable{}, "setting_conflict", ""},
	} {
		_, _, e := h.ManagementDeployment(t.Context(), tc.site.ID, "env-set", several(false, tc.list...))
		if !errors.Is(e, tc.code) || site.RefusedField(e) != tc.field {
			t.Errorf("%s: %v %q", name, e, site.RefusedField(e))
		}
	}
	// 508 more would be too many. 500 fit, saved in one revision.
	after := applyDeployment(t, h.SiteManager, s, "env-set", several(false, many[:500]...))
	if after.Config != s.Config+1 {
		t.Fatal(after.Config)
	}
}

// Somebody else may change one of them between the review and the
// confirmation. A change of any other variable does not matter.
func TestSeveralVariablesNeedTheSameOnes(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	in := several(false, variable("NEW", "secret", "add", "mine"), variable("APP_ENV", "setting", "replace", "mine"))
	plan := func() string {
		t.Helper()
		p, _, e := h.ManagementDeployment(t.Context(), s.ID, "env-set", in)
		must(t, e)
		return p.Plan
	}
	first := plan()
	s = applyDeployment(t, h.SiteManager, s, "env-set", saving("OTHER", "x", false))
	if plan() != first {
		t.Fatal("another variable changed the review")
	}
	theirs := saving("APP_ENV", "theirs", false)
	theirs.Mode = "replace"
	s = applyDeployment(t, h.SiteManager, s, "env-set", theirs)
	if plan() == first {
		t.Fatal("kept the review of a replaced variable")
	}
}

// A new site gets linked variables with its own database.
func TestSetupWithLinkedVariables(t *testing.T) {
	h := setupHostLab(t, 30)
	form := laravelForm()
	form.Variables = append(form.Variables, management.SetupVariable{Name: "DB_PGSQL_PASSWORD", Secret: true, Link: "DB_PASSWORD"})
	id := "17d50b48-8983-429e-baeb-7ec122d43c75"
	if _, out := h.run(t, id, "setup", form); out.State != agent.Success {
		t.Fatal(out)
	}
	s := h.online(t, id)
	env := h.values(t, s, s.Active.Config)
	if p := envValue(t, env, "DB_PGSQL_PASSWORD"); p == "" || p != envValue(t, env, "DB_PASSWORD") {
		t.Fatal(p)
	}
}

// A setup that stopped before its variables were saved asks for the values
// again, not for what the database fills in.
func TestContinueWithLinkedVariables(t *testing.T) {
	h := setupHostLab(t, 30)
	h.pg.fail = func() error { return errors.New("down") }
	form := laravelForm()
	values := slices.Clone(form.Variables)
	form.Variables = append(form.Variables, management.SetupVariable{Name: "DB_PGSQL_PASSWORD", Secret: true, Link: "DB_PASSWORD"})
	id := "17d50b48-8983-429e-baeb-7ec122d43c75"
	if _, out := h.run(t, id, "setup", form); out.State != agent.Failed {
		t.Fatal(out)
	}
	h.pg.fail = nil
	p, _, _ := h.review(t, id, "setup-continue", nil)
	if slices.Contains(p.Missing, "DB_PGSQL_PASSWORD") || len(p.Missing) != len(values) {
		t.Fatal(p.Missing)
	}
	if _, out := h.run(t, id, "setup-continue", &management.Setup{Variables: values}); out.State != agent.Success {
		t.Fatal(out)
	}
	s := h.online(t, id)
	env := h.values(t, s, s.Active.Config)
	if p := envValue(t, env, "DB_PGSQL_PASSWORD"); p == "" || p != envValue(t, env, "DB_PASSWORD") {
		t.Fatal(p)
	}
}
