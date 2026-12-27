// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const mysqlRuntime = "FrankenPHP v1.9.0 PHP 8.4.12 extensions Core,json,pdo_mysql"

func mysqlForm() *management.Setup {
	form := laravelForm()
	form.DatabaseEngine, form.DatabaseName = site.MySQL, "shop_data"
	return form
}

func TestMySQLSetup(t *testing.T) {
	h := setupHostLab(t, 30)
	h.docker.runtime = mysqlRuntime
	id := uuid.NewString()
	p, j, r := h.review(t, id, "setup", mysqlForm())
	if p.Database != "shop_data" || !slices.Contains(p.Supplied, "DB_SOCKET") {
		t.Fatalf("%+v", p)
	}
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	s := h.online(t, id)
	d := s.Database
	if !d.MySQL() || d.Name != "shop_data" || d.Physical() != "shop_data" || d.Role(true) != "shop_data_owner" || d.Role(false) != "shop_data_app" {
		t.Fatalf("%+v", d)
	}
	env := h.values(t, s, s.Active.Config)
	if !env.MySQL || env.Postgres {
		t.Error("sockets", env.MySQL, env.Postgres)
	}
	for name, want := range map[string]string{"DB_CONNECTION": "mysql", "DB_HOST": "localhost", "DB_PORT": "3306", "DB_SOCKET": site.MySQLSocketFile, "DB_DATABASE": "shop_data", "DB_USERNAME": "shop_data_app"} {
		if got := envValue(t, env, name); got != want {
			t.Error(name, got)
		}
	}
	if slices.ContainsFunc(env.Values, func(v string) bool { return strings.HasPrefix(v, "PG") }) {
		t.Error("variables of PostgreSQL")
	}
	// The migrations asked for this database as its owner.
	if want := []string{"shop_data", "shop_data_owner", "mysql"}; !slices.Equal(h.docker.target[1:], want) || !h.docker.command.MySQL {
		t.Error(h.docker.target)
	}
	list, e := h.ManagementDatabases(t.Context(), s.ID)
	must(t, e)
	if len(list) != 1 || list[0].Engine != "mysql-8.0" || list[0].Status != "ready" || !slices.Equal(list[0].Variables, append(furtherNames(""), "DB_SOCKET")) {
		t.Fatalf("%+v", list)
	}

	// MySQL cannot undo a failed migration, and the review says so.
	for _, migrate := range []bool{true, false} {
		p, _, e := h.ManagementDeployment(t.Context(), s.ID, "update", management.Selection{Draft: uuid.NewString(), Digest: secondDigest, Backup: true, Migrate: migrate})
		must(t, e)
		if p.Migrate != migrate || p.NoUndo != migrate {
			t.Errorf("%v: %+v", migrate, p)
		}
	}

	// One site can have a database on each server.
	h.docker.runtime = frankenRuntime
	if _, _, e = h.ManagementDeployment(t.Context(), s.ID, "database-create", management.Selection{Name: "reports"}); !errors.Is(e, agent.Refusal("pdo_pgsql_missing")) {
		t.Error("offered a database that the application cannot open", e)
	}
	if _, e = h.CreateDatabase(t.Context(), s.Domain, site.DatabaseChoice{Name: "reports"}); !errors.Is(e, agent.Refusal("pdo_pgsql_missing")) {
		t.Error("made a database that the application cannot open", e)
	}
	now, e := h.recorded(s.Domain)
	must(t, e)
	if len(now.Databases()) != 1 || now.Config != s.Config {
		t.Error("a refusal changed the site")
	}
}

// Only a clear yes from the image leads to a database.
func TestMySQLDriverWithoutAnswer(t *testing.T) {
	for name, say := range map[string]func(string) (string, int){
		"silence":        func(string) (string, int) { return "", 0 },
		"failure":        func(string) (string, int) { return "", 1 },
		"yes, then dies": func(token string) (string, int) { return answer(token), 1 },
		"its own words":  func(token string) (string, int) { return token, 0 },
	} {
		h := setupHostLab(t, 30)
		h.docker.say = say
		_, out := h.run(t, uuid.NewString(), "setup", mysqlForm())
		s, e := h.recorded("store.test")
		must(t, e)
		if out.State != agent.Failed || out.Info != "mysql_driver_missing" || s.Database.ID != "" || h.pg.provisions != 0 {
			t.Error(name, out, s.Database, h.pg.provisions)
		}
	}
	// A running PHP site whose extensions are not known.
	previous := mysqlInstalled
	mysqlInstalled = func() bool { return true }
	t.Cleanup(func() { mysqlInstalled = previous })
	if e := driverReady(site.Site{Spec: site.Spec{Type: "php"}, Revision: 3}, site.MySQL); !errors.Is(e, agent.Refusal("mysql_driver_missing")) {
		t.Error(e)
	}
	for _, s := range []site.Site{{Spec: site.Spec{Type: "php"}}, {Spec: site.Spec{Type: "node"}, Revision: 3}} {
		if e := driverReady(s, site.MySQL); e != nil {
			t.Error(s.Type, e)
		}
	}
}

// A developer who sets the connection by hand still needs the way to it.
func TestSocketWithOwnVariables(t *testing.T) {
	previous := mysqlInstalled
	mysqlInstalled = func() bool { return true }
	t.Cleanup(func() { mysqlInstalled = previous })
	for _, c := range []struct{ engine, main, name, value string }{
		{site.MySQL, "", "REPORTS_DB_SOCKET", site.MySQLSocketFile},
		{site.PostgreSQL, site.MySQL, "REPORTS_DB_HOST", site.Socket},
	} {
		h := setupHostLab(t, 30)
		h.docker.runtime = "FrankenPHP v1.9.0 PHP 8.4.12 extensions Core,json,pdo_mysql,pdo_pgsql"
		id, form := uuid.NewString(), laravelForm()
		if c.main == site.MySQL {
			form = mysqlForm()
		}
		form.Variables = append(form.Variables, management.SetupVariable{Name: c.name, Value: c.value})
		if _, out := h.run(t, id, "setup", form); out.State != agent.Success {
			t.Fatal(out)
		}
		s := h.online(t, id)
		before := h.values(t, s, s.Config)
		_, e := h.CreateDatabase(t.Context(), s.Domain, site.DatabaseChoice{Name: "reports", Engine: c.engine})
		must(t, e)
		now, e := h.recorded(s.Domain)
		must(t, e)
		env := h.values(t, now, now.Config)
		if !env.MySQL || !env.Postgres {
			t.Error(c.engine, "sockets", env.MySQL, env.Postgres)
		}
		if envValue(t, env, c.name) != c.value || len(env.Values) != len(before.Values) {
			t.Error(c.engine, "added variables beside the developer's own")
		}
		// The running release has no such database, and no way to it.
		if old := h.values(t, now, s.Active.Config); old.MySQL && old.Postgres {
			t.Error(c.engine, "opened the server for an older release")
		}
	}
}

func TestMySQLNeedsItsDriver(t *testing.T) {
	h := setupHostLab(t, 30)
	h.docker.say = func(string) (string, int) { return "", 0 }
	id := uuid.NewString()
	j, out := h.run(t, id, "setup", mysqlForm())
	if out.State != agent.Failed || out.Info != "mysql_driver_missing" {
		t.Fatal(out)
	}
	if got, _ := h.stages(t, j, out); got != stagesAfter("database", "mysql_driver_missing") {
		t.Fatal(got)
	}
	s, e := h.recorded("store.test")
	must(t, e)
	if s.Database.ID != "" || h.pg.provisions != 0 {
		t.Fatal("made a database first", s.Database)
	}
	// A corrected image continues with the chosen name and server.
	h.docker.say, h.docker.runtime = nil, mysqlRuntime
	if _, out = h.run(t, id, "setup-continue", &management.Setup{Variables: mysqlForm().Variables}); out.State != agent.Success {
		t.Fatal(out)
	}
	if d := h.online(t, id).Database; !d.MySQL() || d.Physical() != "shop_data" {
		t.Fatalf("%+v", d)
	}

	// A running site says it before anything is changed.
	previous := mysqlInstalled
	mysqlInstalled = func() bool { return true }
	t.Cleanup(func() { mysqlInstalled = previous })
	h = setupHostLab(t, 30)
	s = h.laravel(t)
	_, _, e = h.ManagementDeployment(t.Context(), s.ID, "database-create", management.Selection{Name: "legacy", Engine: site.MySQL})
	if !errors.Is(e, agent.Refusal("mysql_driver_missing")) {
		t.Error(e)
	}
	if _, e = h.CreateDatabase(t.Context(), s.Domain, site.DatabaseChoice{Name: "legacy", Engine: site.MySQL}); !errors.Is(e, agent.Refusal("mysql_driver_missing")) {
		t.Error(e)
	}
	// Without the server, a corrected image would not help.
	mysqlInstalled = func() bool { return false }
	_, _, e = h.ManagementDeployment(t.Context(), s.ID, "database-create", management.Selection{Name: "legacy", Engine: site.MySQL})
	if !errors.Is(e, agent.Refusal("engine_missing")) {
		t.Error(e)
	}
	if _, e = h.CreateDatabase(t.Context(), s.Domain, site.DatabaseChoice{Name: "legacy", Engine: site.MySQL}); !errors.Is(e, agent.Refusal("engine_missing")) {
		t.Error(e)
	}
}

func TestSetupDatabaseChoice(t *testing.T) {
	ask := func(h *setupHost, form *management.Setup) error {
		form.Environment = uuid.NewString()
		_, _, e := h.ManagementDeployment(t.Context(), form.Environment, "setup", management.Selection{Draft: uuid.NewString(), Setup: form})
		return e
	}
	h := setupHostLab(t, 30)
	h.pg.taken = []string{"theirs"}
	for name, want := range map[string]string{"theirs": "name_taken", "mysql": "name_reserved", "postgres": "name_reserved"} {
		form := mysqlForm()
		form.DatabaseName = name
		if e := ask(h, form); !errors.Is(e, agent.Refusal(want)) || site.RefusedField(e) != "databaseName" {
			t.Error(name, e, site.RefusedField(e))
		}
	}
	// A generated name on MySQL.
	form := mysqlForm()
	form.DatabaseName = ""
	if p, _, _ := h.review(t, uuid.NewString(), "setup", form); p.Database != "store" {
		t.Error(p.Database)
	}
	// Another server or name is another plan.
	plan := func(engine, name string) string {
		form := laravelForm()
		form.DatabaseEngine, form.DatabaseName = engine, name
		p, _, _ := h.review(t, uuid.Nil.String(), "setup", form)
		return p.Plan
	}
	if a, b, c := plan("", ""), plan(site.MySQL, ""), plan("", "other"); a == b || a == c || b == c {
		t.Error("same digest for another database")
	}
	// Neither works before the inventory has room for it.
	old := setupHostLab(t, 29)
	for _, form := range []*management.Setup{mysqlForm(), func() *management.Setup { f := laravelForm(); f.DatabaseName = "shop_data"; return f }()} {
		if e := ask(old, form); !errors.Is(e, agent.Refusal("database_upgrade")) {
			t.Error(e)
		}
	}
	// MySQL itself is missing.
	previous := mysqlInstalled
	defer func() { mysqlInstalled = previous }()
	mysqlInstalled = func() bool { return false }
	h.tools.database = nil
	for _, name := range []string{"", "shop_data"} {
		form := mysqlForm()
		form.DatabaseName = name
		if e := ask(h, form); !errors.Is(e, agent.Refusal("engine_missing")) || !strings.Contains(e.Error(), installMySQL) {
			t.Error(e)
		}
	}
}

func TestDatabaseEngines(t *testing.T) {
	services := []management.Service{{Name: "postgresql", Version: "16.11", State: "running"}, {Name: "docker", State: "running"}}
	want := []management.DatabaseEngine{
		{Name: "postgresql", Engine: "postgresql-16", Version: "16.11", Available: true},
		{Name: "mysql", Engine: "mysql-8.0", Reason: "not_installed", Command: "keelstead database install mysql"},
	}
	if got := databaseEngines(services); !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	services = append(services, management.Service{Name: "mysql", Version: "8.0.46", State: "failed"})
	want[1] = management.DatabaseEngine{Name: "mysql", Engine: "mysql-8.0", Version: "8.0.46", Reason: "stopped"}
	if got := databaseEngines(services); !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	services[2].State = "running"
	want[1] = management.DatabaseEngine{Name: "mysql", Engine: "mysql-8.0", Version: "8.0.46", Available: true}
	if got := databaseEngines(services); !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
}

// Migrations change what Laravel is connected to, whatever its settings say.
func TestMySQLTarget(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil || exec.Command(php, "-r", "exit(PHP_VERSION_ID < 80100 ? 1 : 0);").Run() != nil {
		t.Skip("needs PHP 8.1")
	}
	const (
		pgsql  = "'pgsql'"
		socket = "return '/var/run/postgresql';"
		row    = "[$this->name === 'reports' ? 'other' : 'managed', 'ddl', null]"
	)
	for name, c := range map[string]struct {
		driver, config, row, body string
		want                      bool
	}{
		"ours":             {"'mysql'", "", "", "return;", true},
		"another database": {"'mysql'", "", "['other', 'ddl@localhost', '/var/run/mysqld/mysqld.sock']", "return;", false},
		"another user":     {"'mysql'", "", "['managed', 'app@localhost', '/var/run/mysqld/mysqld.sock']", "return;", false},
		"another server":   {"'mysql'", "", "['managed', 'ddl@localhost', '/tmp/mysql.sock']", "return;", false},
		"over the network": {"'mysql'", "return ['host' => '192.0.2.1'][$key] ?? null;", "", "return;", false},
		"PostgreSQL":       {pgsql, "", "", "return;", false},
		"MariaDB driver":   {"'mariadb'", "", "", "return;", false},
		"named connection": {"'mysql'", "", "", "DB::connection('reports');", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if c.config == "" {
				c.config = "return ['unix_socket' => '/var/run/mysqld/mysqld.sock', 'host' => 'localhost'][$key] ?? null;"
			}
			if c.row == "" {
				c.row = "[$this->name === 'reports' ? 'other' : 'managed', 'ddl@localhost', '/var/run/mysqld/mysqld.sock']"
			}
			app := strings.NewReplacer("return 'pgsql';", "return "+c.driver+";", socket, c.config, row, c.row).Replace(targetApp)
			dir := t.TempDir()
			must(t, os.Mkdir(filepath.Join(dir, "vendor"), 0700))
			must(t, os.Mkdir(filepath.Join(dir, "bootstrap"), 0700))
			must(t, os.WriteFile(filepath.Join(dir, "vendor/autoload.php"), []byte("<?php\n"), 0600))
			must(t, os.WriteFile(filepath.Join(dir, "bootstrap/app.php"), []byte(app), 0600))
			must(t, os.WriteFile(filepath.Join(dir, "migration.php"), []byte("<?php\nreturn new class {\n public function getConnection() { return null; }\n public function up() {\n"+c.body+"\n }\n};\n"), 0600))
			cmd := exec.Command(php, targetCommand("token", site.Database{Real: "managed", Owner: "ddl", Engine: site.MySQL})[1:]...)
			cmd.Dir = dir
			out, e := cmd.Output()
			if got := e == nil && strings.Contains(string(out), answer("token")); got != c.want {
				t.Fatalf("accepted %v: %v %q", got, e, out)
			}
			if !c.want && cmd.ProcessState.ExitCode() != 4 {
				t.Fatal("refused for another reason", e)
			}
		})
	}
}
