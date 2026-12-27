// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package host

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/mysql"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

// canOpen tries a login exactly as an application or a developer would.
func canOpen(t *testing.T, d site.Database, user, password string) bool {
	t.Helper()
	out, err := asUser(t.Context(), d, user, password, "SELECT 1").CombinedOutput()
	return err == nil && strings.TrimSpace(string(out)) == "1"
}

func asUser(ctx context.Context, d site.Database, user, password, query string) *exec.Cmd {
	if d.MySQL() {
		cmd := exec.CommandContext(ctx, "/usr/bin/mysql", "--no-defaults", "-BN", "-S", site.MySQLSocketFile, "-u", user, "-e", query, d.Physical())
		cmd.Env = []string{"PATH=/usr/bin:/bin", "MYSQL_PWD=" + password}
		return cmd
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/psql", "-XqAtw", "-v", "ON_ERROR_STOP=1", "-h", site.Socket, "-d", d.Physical(), "-U", user, "-c", query)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "PGPASSWORD=" + password}
	return cmd
}

// requireLab needs a disposable container with a server of this kind.
func requireLab(t *testing.T, engine string) {
	t.Helper()
	if engine == site.MySQL {
		if os.Getenv("KEELSTEAD_TEST_MYSQL_LAB") != "1" {
			t.Skip("requires a disposable MySQL lab")
		}
		t.Setenv("KEELSTEAD_TEST_BACKUP_LAB", "1")
		previous := mysqlInstalled
		mysqlInstalled = func() bool { return true }
		t.Cleanup(func() { mysqlInstalled = previous })
	} else if os.Getenv("KEELSTEAD_TEST_MYSQL_LAB") == "1" {
		t.Skip("requires PostgreSQL")
	}
	requireBackupLab(t)
}

func askDatabase(t *testing.T, d site.Database, query string) string {
	t.Helper()
	if d.MySQL() {
		out, e := asUser(t.Context(), d, "root", "", query).CombinedOutput()
		if e != nil {
			t.Fatal(d.Physical(), query, string(out), e)
		}
		return strings.TrimSpace(string(out))
	}
	out, e := probeSQL(t.Context(), site.Site{Database: d}, query)
	if e != nil {
		t.Fatal(d.Physical(), query, out, e)
	}
	return out
}

type labLogin struct {
	d              site.Database
	name, password string
}

// severalDatabases is a site with two databases, added users and rows.
type severalDatabases struct {
	SiteManager
	s     site.Site
	own   []labLogin
	added []labLogin
}

func (x *severalDatabases) logins(t *testing.T, m SiteManager, s site.Site) (out []labLogin) {
	t.Helper()
	key := read(t, m.host.key())
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		for _, d := range s.Databases() {
			for _, owner := range []bool{false, true} {
				pw, e := db.DatabasePassword(key, s, d, owner)
				must(t, e)
				out = append(out, labLogin{d, d.Role(owner), pw})
			}
		}
		return nil
	}))
	return
}

func fillPeople(t *testing.T, d site.Database, email string) {
	t.Helper()
	role := ""
	if !d.MySQL() {
		role = "SET ROLE " + d.Role(true) + ";"
	}
	askDatabase(t, d, role+"CREATE TABLE people(email text);INSERT INTO people VALUES('"+email+"')")
}

// The tests share one server, so each uses names of its own.
func newSeveralDatabases(t *testing.T, m SiteManager, own string, engine ...string) *severalDatabases {
	t.Helper()
	ctx := t.Context()
	s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	for _, name := range []string{own + "orders", own + "analytics"} {
		d, e := m.CreateDatabase(ctx, s.Domain, site.DatabaseChoice{Name: name, Engine: strings.Join(engine, "")})
		must(t, e)
		fillPeople(t, d, name+"@production.test")
	}
	must(t, m.Authorize(s.Domain, stageRepo))
	c, e := m.Launch(ctx, s.Domain, sourceImage, 0)
	must(t, e)
	must(t, m.Activate(ctx, s.Domain, c.ID, "local", 0))
	x := &severalDatabases{SiteManager: m}
	x.s, e = m.recorded(s.Domain)
	must(t, e)
	for i, u := range []site.DatabaseUser{{Name: own + "reader", Role: site.UserRead}, {Name: own + "mover", Role: site.UserMigration}} {
		d := x.s.Databases()[i]
		pw, e := m.AddDatabaseUser(ctx, s.Domain, d.Name, u)
		must(t, e)
		x.added = append(x.added, labLogin{d, u.Name, pw})
	}
	x.own = x.logins(t, m, x.s)
	for _, l := range append(slices.Clone(x.own), x.added...) {
		if !canOpen(t, l.d, l.name, l.password) {
			t.Fatal(l.name, "cannot open its own database")
		}
	}
	return x
}

func TestSeveralDatabases(t *testing.T)      { copiesOn(t, site.PostgreSQL) }
func TestSeveralDatabasesMySQL(t *testing.T) { copiesOn(t, site.MySQL) }

func copiesOn(t *testing.T, engine string) {
	requireLab(t, engine)
	version := map[string]string{site.PostgreSQL: "16.", site.MySQL: "8.0."}[engine]
	m, _, key := deploymentLabKey(t, 30)
	x := newSeveralDatabases(t, m, "", engine)
	ctx := t.Context()
	r, manifest, plain := openBackup(t, m, key, x.s.Domain)

	env := manifest.Environments[0]
	if len(env.Databases) != 2 {
		t.Fatalf("%+v", env.Databases)
	}
	for i, want := range []struct{ name, user, role string }{{"orders", "reader", "read"}, {"analytics", "mover", "migration"}} {
		got := env.Databases[i]
		if got.Database != want.name || got.Owner != want.name+"_owner" || got.App != want.name+"_app" || got.Engine != engine || !strings.HasPrefix(got.Version, version) ||
			got.Snapshot.Before(manifest.Started) || got.Snapshot.After(manifest.Completed) || !slices.Equal(got.Users, []site.DatabaseUser{{Name: want.user, Role: want.role}}) {
			t.Errorf("%+v", got)
		}
	}
	for _, l := range append(slices.Clone(x.own), x.added...) {
		if bytes.Contains(plain, []byte(l.password)) {
			t.Error("password in a backup")
		}
	}

	t.Run("restore beside the original", func(t *testing.T) {
		path := t.TempDir() + "/site.tar"
		must(t, os.WriteFile(path, plain, 0600))
		copied := func(confirm string) ImportPlan {
			p, e := m.RestoreSite(ctx, r.ID, path, "copy.test", confirm, bytes.NewReader(read(t, m.host.key())))
			must(t, e)
			return p
		}
		p := copied("")
		if !slices.Equal(p.Users, []string{"reader (read) on orders", "mover (migration) on analytics"}) {
			t.Error(p.Users)
		}
		copied(p.Confirmation)
		s, e := m.recorded("copy.test")
		must(t, e)
		x.separate(t, s, "@production.test")
		// The copy gets further changes like any other site.
		_, e = m.CreateDatabase(ctx, s.Domain, site.DatabaseChoice{Name: "later", Engine: engine})
		must(t, e)
	})

	t.Run("staging", func(t *testing.T) {
		base, e := m.CloneBaseline(x.s.Domain, stageTarget, x.s.Revision, "")
		must(t, e)
		mask := t.TempDir() + "/mask.json"
		const hide = `[{"table":"people","column":"email","action":"email"}]`
		must(t, os.WriteFile(mask, []byte(hide), 0600))
		if _, e = m.SeedStage(ctx, x.s.Domain, stageTarget, base.ID, mask, ""); e == nil {
			t.Fatal("masked two databases with rules for one")
		}
		must(t, os.WriteFile(mask, []byte(`{"orders":`+hide+`,"analytics":`+hide+`}`), 0600))
		token, e := m.SeedStage(ctx, x.s.Domain, stageTarget, base.ID, mask, "")
		must(t, e)
		_, e = m.SeedStage(ctx, x.s.Domain, stageTarget, base.ID, mask, token)
		must(t, e)
		s, e := m.recorded(stageTarget)
		must(t, e)
		x.separate(t, s, "@example.invalid")
		must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
		for _, l := range x.logins(t, m, s) {
			if canOpen(t, l.d, l.name, l.password) {
				t.Error("a retired staging copy opens its database")
			}
		}
	})

	t.Run("empty staging", func(t *testing.T) {
		base, e := m.CloneBaseline(x.s.Domain, "empty.test", x.s.Revision, "")
		must(t, e)
		s, e := m.AllocateStaging(ctx, x.s.Domain, "empty.test", base.ID)
		must(t, e)
		if len(s.Further) != 1 {
			t.Fatalf("%+v", s)
		}
		for _, d := range s.Databases() {
			if askDatabase(t, d, "SELECT COUNT(*) FROM information_schema.tables WHERE table_name='people'"+map[bool]string{true: " AND table_schema=DATABASE()"}[d.MySQL()]) != "0" {
				t.Error("copied tables")
			}
		}
		again, e := m.AllocateStaging(ctx, x.s.Domain, "empty.test", base.ID)
		must(t, e)
		if !slices.Equal(again.Databases(), s.Databases()) {
			t.Error("a repeat made other databases")
		}
	})
	// Nothing above changed production.
	for _, l := range append(slices.Clone(x.own), x.added...) {
		if !canOpen(t, l.d, l.name, l.password) {
			t.Error(l.name, "lost its access")
		}
	}
}

// Masking refuses a table whose row rules count. One whose rules are switched
// off is copied, and the rules must fit the copy when somebody switches them on.
func TestStagingKeepsAccessRules(t *testing.T) {
	requireLab(t, site.PostgreSQL)
	m, _, _ := deploymentLabKey(t, 30)
	x := newSeveralDatabases(t, m, "ruled")
	ctx := t.Context()
	from, second := x.s.Database, x.s.Databases()[1]
	app, owner := from.Role(false), from.Role(true)
	askDatabase(t, from, "SET ROLE "+owner+`;CREATE TABLE notes(n int);INSERT INTO notes VALUES(42),(43);CREATE TABLE closed(n int);REVOKE ALL ON closed FROM `+app+`;
CREATE POLICY few ON notes USING (true);CREATE POLICY limits ON notes AS RESTRICTIVE TO `+app+` USING (n=42)`)
	// The rule that cannot be copied is in the last database.
	hold := func() {
		askDatabase(t, second, "SET ROLE "+second.Role(true)+";CREATE POLICY held ON people AS RESTRICTIVE TO ruledmover USING (true)")
	}
	drop := func() { askDatabase(t, second, "SET ROLE "+second.Role(true)+";DROP POLICY held ON people") }
	mask := t.TempDir() + "/mask.json"
	const people = `{"table":"people","column":"email","action":"email"}`
	must(t, os.WriteFile(mask, []byte(`{"ruledorders":[`+people+`,{"table":"notes","column":"n","action":"keep"},{"table":"closed","column":"n","action":"keep"}],"ruledanalytics":[`+people+`]}`), 0600))
	base, e := m.CloneBaseline(x.s.Domain, stageTarget, x.s.Revision, "")
	must(t, e)
	seed := func(confirm string) (string, error) {
		return m.SeedStage(ctx, x.s.Domain, stageTarget, base.ID, mask, confirm)
	}
	const made = "SELECT (SELECT count(*) FROM pg_database)+(SELECT count(*) FROM pg_roles)"
	before := askDatabase(t, from, made)
	refused := func(confirm string) {
		t.Helper()
		if _, e := seed(confirm); e == nil || !strings.Contains(e.Error(), "policy held on public.people (ruledmover)") {
			t.Error(e)
		}
		if after := askDatabase(t, from, made); after != before {
			t.Fatal("a refused copy left something", before, after)
		}
	}
	// A copy that the server stopped hard left its files.
	old := m.host.data + "/.seed-1"
	must(t, os.Mkdir(old, 0700))
	must(t, os.WriteFile(old+"/seed-1.dump", nil, 0600))
	hold()
	refused("")
	drop()
	token, e := seed("")
	must(t, e)
	// The rule came after the preview.
	hold()
	refused(token)
	drop()
	_, e = seed(token)
	must(t, e)
	if left, e := filepath.Glob(m.host.data + "/.seed-*"); e != nil || left != nil {
		t.Error("unmasked data is left", left, e)
	}
	s, e := m.recorded(stageTarget)
	must(t, e)
	stage := x.logins(t, m, s)[0]
	for _, l := range []labLogin{x.own[0], stage} {
		askDatabase(t, l.d, "SET ROLE "+l.d.Role(true)+";ALTER TABLE notes ENABLE ROW LEVEL SECURITY")
		if out, e := asUser(ctx, l.d, l.name, l.password, "SELECT n FROM notes").CombinedOutput(); e != nil || strings.TrimSpace(string(out)) != "42" {
			t.Error(l.name, "sees", string(out), e)
		}
		if out, e := asUser(ctx, l.d, l.name, l.password, "SELECT n FROM closed").CombinedOutput(); e == nil || !strings.Contains(string(out), "permission denied") {
			t.Error(l.name, "opens a closed table", string(out), e)
		}
	}
}

// separate checks a copy: the same data, and no login in common.
func (x *severalDatabases) separate(t *testing.T, s site.Site, rows string) {
	t.Helper()
	if len(s.Databases()) != 2 {
		t.Fatalf("%+v", s.Databases())
	}
	for i, d := range s.Databases() {
		from := x.s.Databases()[i]
		if d.State != "complete" || d.Name != from.Name || d.MySQL() != from.MySQL() || d.MySQL() != (d.Real != "") || d.Physical() == from.Physical() {
			t.Errorf("%+v", d)
		}
		if got := askDatabase(t, d, "SELECT email FROM people"); !strings.HasSuffix(got, rows) {
			t.Error(got)
		}
		for _, l := range append(slices.Clone(x.own), x.added...) {
			for _, name := range []string{l.name, d.Role(false), d.Role(true)} {
				if canOpen(t, d, name, l.password) {
					t.Error("a production password opens the copy as", name)
				}
			}
		}
		if users, e := serverUsers(t, d); e != nil || len(users) != 0 {
			t.Error("copied added users", users, e)
		}
	}
	for _, l := range x.logins(t, x.SiteManager, s) {
		if !canOpen(t, l.d, l.name, l.password) {
			t.Error("the copy cannot open its own database as", l.name)
		}
		for _, d := range x.s.Databases() {
			if canOpen(t, d, l.name, l.password) {
				t.Error("the copy opens production")
			}
		}
	}
}

func TestSeveralDatabasesRetireAndRemove(t *testing.T) {
	requireLab(t, site.PostgreSQL)
	crashChild(t, os.Geteuid())
	r, _ := purgeLabAt(t, 30)
	m := r.manager
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	m.connect = func() (candidateEngine, error) {
		return &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}, nil
	}
	m.services = func() []Check { return nil }
	r.manager = m
	before := read(t, postgres.HBAPath)
	x := newSeveralDatabases(t, m, "old_")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	open := exec.CommandContext(ctx, "/usr/bin/psql", "-XqAtw", "-h", site.Socket, "-d", "old_analytics", "-U", "old_mover", "-c", "SELECT pg_sleep(60)")
	open.Env = []string{"PATH=/usr/bin:/bin", "PGPASSWORD=" + x.added[1].password}
	must(t, open.Start())
	must(t, m.Delete(ctx, x.s.Domain, Confirmation(x.s)))
	if open.Wait() == nil || ctx.Err() != nil {
		t.Error("a connection of an added user survived")
	}
	for _, l := range append(slices.Clone(x.own), x.added...) {
		if canOpen(t, l.d, l.name, l.password) {
			t.Error("access after retirement:", l.name)
		}
	}
	for _, d := range x.s.Databases() {
		if got := askDatabase(t, d, "SELECT count(*) FROM people"); got != "1" {
			t.Error("retirement lost data", got)
		}
	}
	p, e := r.check(ctx, x.s.ID, "waive")
	must(t, e)
	if text := strings.Join(p.Preview.Resources, "\n"); !strings.Contains(text, "Database old_orders") || !strings.Contains(text, "Database old_analytics") {
		t.Error(text)
	}
	// Die in the first database, between the two, and twice in the second.
	for _, at := range []string{"after:drop retired database", "after:verify PostgreSQL reload", "after:drop retired database", "after:remove exact managed HBA"} {
		killAt(t, r, x.s.ID, p, at)
		p, e = r.check(ctx, x.s.ID, "waive")
		must(t, e)
	}
	_, e = r.confirm(ctx, x.s.ID, p.Token, approvePurge)
	must(t, e)
	for _, d := range x.s.Databases() {
		if got, e := postgres.InspectRemoval(ctx, d); e != nil || got != (postgres.RetiredObjects{}) {
			t.Error(d.Name, got, e)
		}
	}
	if !bytes.Equal(before, read(t, postgres.HBAPath)) {
		t.Error("access file differs")
	}
	// Every name is free again.
	_, e = m.Create(site.Spec{Domain: "next.test", Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	_, e = m.CreateDatabase(ctx, "next.test", site.DatabaseChoice{Name: "old_analytics"})
	must(t, e)
}

func serverUsers(t *testing.T, d site.Database) ([]site.DatabaseUser, error) {
	if d.MySQL() {
		return mysql.Users(t.Context(), d)
	}
	return postgres.Users(t.Context(), d)
}

// loseDatabases leaves nothing of them, as on a new server. It counts the
// added users.
func loseDatabases(t *testing.T, list []site.Database) (n int) {
	t.Helper()
	for _, d := range list {
		users, e := serverUsers(t, d)
		must(t, e)
		n += len(users)
		if d.MySQL() {
			askDatabase(t, d, "DROP DATABASE "+d.Physical())
			names := []string{d.Role(false), d.Role(true)}
			for _, u := range users {
				names = append(names, u.Name)
			}
			server := site.Database{Engine: site.MySQL, Real: "mysql"}
			askDatabase(t, server, "DROP USER '"+strings.Join(names, "'@localhost,'")+"'@localhost")
			continue
		}
		must(t, postgres.Disable(t.Context(), d))
		askDatabase(t, site.Database{ID: d.ID, Real: "postgres", Name: "postgres"}, "DROP DATABASE "+d.Physical())
		askDatabase(t, site.Database{ID: d.ID, Real: "postgres", Name: "postgres"}, "DROP ROLE "+d.Role(false)+","+d.Role(true))
		hba := string(read(t, postgres.HBAPath))
		must(t, os.WriteFile(postgres.HBAPath, []byte(strings.Replace(hba, postgres.RetiredBlock([]byte(hba), d), "", 1)), 0600))
	}
	return n
}

// A restore lets in who could get in at the time of the backup, whatever was
// only planned then or had been changed without Keelstead.
func TestRestoreCurrentPasswords(t *testing.T) {
	requireLab(t, site.PostgreSQL)
	m, _, key := deploymentLabKey(t, 30)
	x := newSeveralDatabases(t, m, "real_")
	ctx := t.Context()
	hostKey := read(t, m.host.key())
	main, second := x.s.Databases()[0], x.s.Databases()[1]
	server := site.Database{ID: main.ID, Real: "postgres", Name: "postgres"}
	in, out := map[string]labLogin{}, map[string]labLogin{}
	own := func(d site.Database, owner bool) labLogin {
		return x.own[slices.IndexFunc(x.own, func(l labLogin) bool { return l.name == d.Role(owner) })]
	}
	add := func(name string) labLogin {
		pw, e := m.AddDatabaseUser(ctx, x.s.Domain, main.Name, site.DatabaseUser{Name: name, Role: site.UserRead})
		must(t, e)
		return labLogin{main, name, pw}
	}
	// change sets a password as its user does, without Keelstead.
	change := func(l labLogin, password string) {
		cmd := exec.CommandContext(ctx, "/usr/bin/psql", "-XqAtw", "-v", "ON_ERROR_STOP=1", "-h", site.Socket, "-d", l.d.Physical(), "-U", l.name, "-c", "SET scram_iterations=5000", "-c", "ALTER ROLE CURRENT_USER PASSWORD "+password)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "PGPASSWORD=" + l.password}
		if text, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(string(text), e)
		}
	}
	with := func(l labLogin, password string) labLogin { l.password = password; return l }

	in["an application nobody touched"] = own(main, false)
	in["a migration user nobody touched"] = x.added[1]

	l := x.added[0]
	change(l, "'hand-made'")
	in["a password its user chose"], out["the one before it"] = with(l, "hand-made"), l

	l = add("real_locked")
	change(l, "NULL")
	out["a password its user took away"] = l

	l = add("real_early")
	verifier, e := postgres.Verifier(labPassword)
	must(t, e)
	user := func(l labLogin) site.DatabaseUser { return site.DatabaseUser{Name: l.name, Role: site.UserRead} }
	late, fresh := add("real_late"), labLogin{main, "real_fresh", labPassword}
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		must(t, db.ChangeUser(x.s, main, user(l), verifier, hostKey))
		must(t, db.ChangeUser(x.s, main, user(late), verifier, hostKey))
		must(t, postgres.SetUserPassword(ctx, main, user(late), verifier))
		must(t, db.AddUser(x.s, main, user(fresh), verifier, hostKey))
		must(t, postgres.AddUser(ctx, main, user(fresh), verifier))
		must(t, db.BeginPassword(hostKey, x.s, main, true, labPassword))
		return postgres.SetOwnerPassword(ctx, main, labPassword)
	}))
	in["a password whose change never reached the server"], out["the planned one"] = l, with(l, labPassword)
	in["a changed password that was not recorded"], out["its old one"] = with(late, labPassword), late
	out["a user that was not finished"] = fresh
	in["a changed owner that was not recorded"], out["the old owner"] = with(own(main, true), labPassword), own(main, true)

	for _, owner := range []bool{true, false} {
		l = own(second, owner)
		change(l, "'by-hand'")
		out[l.name+" before a change by hand"] = l
	}

	r, manifest, plain := openBackup(t, m, key, "")
	hashes := strings.Fields(askDatabase(t, server, "SELECT rolpassword FROM pg_authid WHERE rolpassword IS NOT NULL"))
	for _, secret := range append(hashes, "hand-made", labPassword) {
		if bytes.Contains(plain, []byte(secret)) {
			t.Error("a readable password in the backup")
		}
	}
	if _, one, _ := openBackup(t, m, key, x.s.Domain); manifest.Environments[0].Databases[0].Logins == nil || one.Environments[0].Databases[0].Logins != nil {
		t.Error("only a backup of the server keeps passwords")
	}
	loseDatabases(t, x.s.Databases())
	target, restore := restoreFixture(t, m, r.ID, plain)
	p, e := restore("")
	must(t, e)
	_, e = restore(p.Confirmation)
	must(t, e)
	for what, l := range in {
		if !canOpen(t, l.d, l.name, l.password) {
			t.Error("does not get in:", what)
		}
	}
	for what, l := range out {
		if canOpen(t, l.d, l.name, l.password) {
			t.Error("gets in:", what)
		}
	}
	// Keelstead itself always knows how to get in.
	for _, l := range x.logins(t, target, x.s) {
		if !canOpen(t, l.d, l.name, l.password) {
			t.Error("Keelstead lost its login:", l.name)
		}
	}
	// What was begun can be finished there.
	must(t, target.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		users, e := db.Users(main)
		must(t, e)
		states := map[string]string{}
		for _, u := range users {
			states[u.Name] = u.State
		}
		if want := (map[string]string{"real_reader": "complete", "real_locked": "complete", "real_early": "password", "real_late": "password", "real_fresh": "adding"}); !maps.Equal(states, want) {
			t.Error(states)
		}
		pending, e := db.PasswordPending(x.s, main, true)
		if pending {
			t.Error("the owner's change is not finished")
		}
		return e
	}))
}

// A new server takes the place of the old one, so every login stays.
func TestSeveralDatabasesOnNewServer(t *testing.T) { newServerOn(t, site.PostgreSQL) }
func TestMySQLOnNewServer(t *testing.T)            { newServerOn(t, site.MySQL) }

func newServerOn(t *testing.T, engine string) {
	requireLab(t, engine)
	m, _, key := deploymentLabKey(t, 30)
	x := newSeveralDatabases(t, m, "moved_", engine)
	ctx := t.Context()
	// An application password change stopped halfway: its second login exists.
	d := x.s.Database
	hostKey := read(t, m.host.key())
	var second site.DatabaseUser
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		must(t, db.BeginPassword(hostKey, x.s, d, false, labPassword))
		_, e := m.openSecond(ctx, db, hostKey, x.s, d)
		must(t, e)
		u, e := db.SecondLogin(d)
		second = u.DatabaseUser
		return e
	}))
	old, e := m.Create(site.Spec{Domain: "gone.test", Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	for _, name := range []string{"moved_gone", "moved_gone_too"} {
		d, e := m.CreateDatabase(ctx, old.Domain, site.DatabaseChoice{Name: name, Engine: engine})
		must(t, e)
		fillPeople(t, d, "kept")
	}
	old, e = m.recorded(old.Domain)
	must(t, e)
	closed := x.logins(t, m, old)
	must(t, m.Delete(ctx, old.Domain, Confirmation(old)))
	r, _, plain := openBackup(t, m, key, "")
	if n := loseDatabases(t, append(x.s.Databases(), old.Databases()...)); n != 3 {
		t.Fatal("expected added users", n)
	}
	target, restore := restoreFixture(t, m, r.ID, plain)
	p, e := restore("")
	must(t, e)
	_, e = restore(p.Confirmation)
	must(t, e)
	s, e := target.recorded(x.s.Domain)
	must(t, e)
	if !slices.Equal(s.Databases(), x.s.Databases()) {
		t.Fatalf("%+v", s.Databases())
	}
	for _, d := range s.Databases() {
		if got := askDatabase(t, d, "SELECT email FROM people"); got != d.Name+"@production.test" {
			t.Error(got)
		}
		must(t, serverOf(d).Managed(ctx, d))
	}
	for _, l := range append(append(slices.Clone(x.own), x.added...), labLogin{d, second.Name, labPassword}) {
		if !canOpen(t, l.d, l.name, l.password) {
			t.Error("lost its password:", l.name)
		}
	}
	for _, l := range closed {
		if opens := canOpen(t, l.d, l.name, l.password); opens || askDatabase(t, l.d, "SELECT email FROM people") != "kept" {
			t.Error("a retired database came back open or empty:", l.name, opens)
		}
	}
	// The interrupted change can continue there.
	must(t, target.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		pending, e := db.PasswordPending(s, d, false)
		if e == nil && !pending {
			t.Error("forgot the unfinished change")
		}
		return e
	}))
}

func TestRemoveDatabaseOnPostgreSQL(t *testing.T) {
	requireLab(t, site.PostgreSQL)
	m, _, key := deploymentLabKey(t, 30)
	before := string(read(t, postgres.HBAPath))
	x := newSeveralDatabases(t, m, "cut_")
	ctx := t.Context()
	gone, rest := x.s.Databases()[1], x.s.Databases()[0]
	open := exec.CommandContext(ctx, "/usr/bin/psql", "-XqAtw", "-h", site.Socket, "-d", gone.Physical(), "-U", "cut_mover", "-c", "SELECT pg_sleep(60)")
	open.Env = []string{"PATH=/usr/bin:/bin", "PGPASSWORD=" + x.added[1].password}
	must(t, open.Start())
	// The application writes all the time. Each row that was accepted counts.
	askDatabase(t, gone, "SET ROLE "+gone.Role(true)+";CREATE TABLE written(n int)")
	accepted, writer := 0, make(chan int)
	app := slices.IndexFunc(x.own, func(l labLogin) bool { return l.name == gone.Role(false) })
	p, e := m.RemoveDatabase(ctx, x.s.Domain, gone.Name, "test", func(DatabaseRemoval) error {
		started := make(chan bool)
		go func() {
			for n := 1; ; n++ {
				cmd := exec.Command("/usr/bin/psql", "-XqAtw", "-h", site.Socket, "-d", gone.Physical(), "-U", x.own[app].name, "-c", fmt.Sprintf("INSERT INTO written VALUES(%d)", n))
				cmd.Env = []string{"PATH=/usr/bin:/bin", "PGPASSWORD=" + x.own[app].password}
				if cmd.Run() != nil {
					writer <- n - 1
					return
				}
				if n == 5 {
					close(started)
				}
			}
		}()
		<-started
		return nil
	})
	must(t, e)
	accepted = <-writer
	plain, e := age.Decrypt(bytes.NewReader(read(t, filepath.Join(m.host.backups(), p.Backup, backup.Archive))), key)
	must(t, e)
	tr := tar.NewReader(plain)
	rows := -1
	for h, e := tr.Next(); e != io.EOF; h, e = tr.Next() {
		must(t, e)
		if strings.HasSuffix(h.Name, "databases/"+gone.ID+".dump") {
			cmd := exec.CommandContext(ctx, "/usr/lib/postgresql/16/bin/pg_restore", "--data-only", "--table=written", "--file=-")
			cmd.Stdin = tr
			out, e := cmd.Output()
			must(t, e)
			_, data, _ := strings.Cut(string(out), "FROM stdin;\n")
			data, _, _ = strings.Cut(data, "\\.")
			rows = strings.Count(data, "\n")
		}
	}
	if t.Log("rows", accepted, "in the backup", rows); accepted < 5 || rows != accepted {
		t.Error("the backup misses rows")
	}
	if open.Wait() == nil || p.Bytes == 0 || p.Backup == "" {
		t.Errorf("%+v", p)
	}
	if got, e := postgres.InspectRemoval(ctx, gone); e != nil || got != (postgres.RetiredObjects{}) {
		t.Error(got, e)
	}
	for _, l := range append(slices.Clone(x.own), x.added...) {
		if canOpen(t, l.d, l.name, l.password) != (l.d.ID == rest.ID) {
			t.Error("wrong access:", l.name)
		}
	}
	must(t, postgres.InspectManaged(ctx, rest, true))
	// A removal that stopped after any step continues.
	saved := ""
	for done := range 5 {
		d, e := m.CreateDatabase(ctx, x.s.Domain, site.DatabaseChoice{Name: gone.Name})
		must(t, e)
		_, e = m.AddDatabaseUser(ctx, x.s.Domain, d.Name, site.DatabaseUser{Name: "cut_mover", Role: site.UserMigration})
		must(t, e)
		must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
			s, e := db.Site(x.s.Domain)
			must(t, e)
			must(t, db.BeginRemoval(s, d))
			if done > 0 {
				s, e = db.Site(x.s.Domain)
				must(t, e)
				saved, e = m.removalBackup(ctx, db, s, s.Further[0], "test")
			}
			return e
		}))
		if done > 0 {
			must(t, postgres.Disable(ctx, d))
		}
		for range done - 1 {
			o, e := postgres.InspectRemoval(ctx, d)
			must(t, e)
			must(t, o.Apply(ctx, d))
		}
		p, e = m.RemoveDatabase(ctx, x.s.Domain, gone.Name, "test", agreeRemoval)
		must(t, e)
		if done > 0 && p.Backup != saved || p.Backup == "" {
			t.Error("another backup", done, p.Backup, saved)
		}
		if got, e := postgres.InspectRemoval(ctx, d); !p.Continuing || e != nil || got != (postgres.RetiredObjects{}) {
			t.Error(done, got, e)
		}
	}
	// The site can still be retired and removed for good.
	s, e := m.recorded(x.s.Domain)
	must(t, e)
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	r := crashPurger(m)
	c, e := r.check(ctx, s.ID, "waive")
	must(t, e)
	_, e = r.confirm(ctx, s.ID, c.Token, approvePurge)
	must(t, e)
	if string(read(t, postgres.HBAPath)) != before {
		t.Error("access file differs")
	}
}
