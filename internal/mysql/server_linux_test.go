// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/site"
)

type lab struct {
	*testing.T
	ctx      context.Context
	app, ddl string
}

// newLab needs a disposable container with MySQL 8.0 and no network.
func newLab(t *testing.T) lab {
	t.Helper()
	if os.Getenv("KEELSTEAD_TEST_MYSQL_LAB") != "1" {
		t.Skip("requires disposable MySQL lab")
	}
	interfaces, err := net.Interfaces()
	if err != nil || len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 || os.Geteuid() != 0 {
		t.Fatal("requires isolated container")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	t.Cleanup(cancel)
	return lab{t, ctx, strings.Repeat("a", 64), strings.Repeat("d", 64)}
}

func named(name string) site.Database {
	c, _ := site.DatabaseChoice{Name: name, Engine: site.MySQL}.Complete()
	return site.Database{ID: uuid.NewString(), Name: name, State: "complete", Config: 1, Engine: c.Engine, Real: c.Name, Owner: c.Owner, App: c.App}
}

func (l lab) must(err error) {
	l.Helper()
	if err != nil {
		l.Fatal(err)
	}
}

func (l lab) admin(query string) string {
	l.Helper()
	out, err := admin(l.ctx, query)
	l.must(err)
	return out
}

func (l lab) allowed(d site.Database, user, password, query, want string) {
	l.Helper()
	if out, err := sql(l.ctx, user, password, d.Physical(), query); err != nil || out != want {
		l.Errorf("%s: %s: %q %v", user, query, out, err)
	}
}

func (l lab) refused(d site.Database, user, password string, queries ...string) {
	l.Helper()
	for _, query := range queries {
		if out, err := sql(l.ctx, user, password, d.Physical(), query); err == nil {
			l.Errorf("%s may: %s: %q", user, query, out)
		}
	}
}

func (l lab) healthy(d site.Database) {
	l.Helper()
	l.must(InspectManaged(l.ctx, d, true))
	l.must(Check(l.ctx, d, l.app, l.ddl))
}

func (l lab) add(d site.Database, name, role, password string) site.DatabaseUser {
	l.Helper()
	u := site.DatabaseUser{Name: name, Role: role}
	v, err := Verifier(password)
	l.must(err)
	l.must(AddUser(l.ctx, d, u, v))
	l.must(CheckUser(l.ctx, d, u, password))
	return u
}

func (l lab) database(d site.Database) site.Database {
	l.Helper()
	l.Cleanup(func() { l.clean(d) })
	l.must(Provision(l.ctx, d, l.app, l.ddl))
	l.allowed(d, d.Role(true), l.ddl, "CREATE TABLE facts(id int AUTO_INCREMENT PRIMARY KEY, n int); INSERT INTO facts(n) VALUES (42)", "")
	return d
}

// clean leaves the server as it was, whatever state a test stopped in.
func (l lab) clean(d site.Database) {
	ctx := context.Background()
	out, err := admin(ctx, "DROP DATABASE IF EXISTS "+quoted(d.Physical())+"; SELECT User FROM mysql.user WHERE User_attributes LIKE '%Keelstead "+d.ID+"%';")
	for name := range strings.FieldsSeq(out) {
		if _, e := admin(ctx, "DROP USER "+account(name)); e != nil {
			err = e
		}
	}
	if err != nil {
		l.Error("cleanup:", err)
	}
}

// session keeps a connection open until it is ended.
func (l lab) session(d site.Database, user, password, first string) *exec.Cmd {
	l.Helper()
	c := exec.CommandContext(l.ctx, client, "--no-defaults", "--unbuffered", "--batch", "--skip-column-names", "--socket="+socket, "--user="+user, d.Physical())
	c.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "MYSQL_PWD=" + password}
	in, err := c.StdinPipe()
	l.must(err)
	out, err := c.StdoutPipe()
	l.must(err)
	l.must(c.Start())
	l.Cleanup(func() { c.Process.Kill(); c.Wait() })
	_, err = in.Write([]byte(first + "\nSELECT 'open';\n"))
	l.must(err)
	b, got := make([]byte, 64), ""
	for !strings.Contains(got, "open") {
		n, err := out.Read(b)
		if err != nil {
			l.Fatal("no session for "+user, err)
		}
		got += string(b[:n])
	}
	return c
}

func (l lab) sessions(users ...string) string {
	l.Helper()
	return l.admin("SELECT COUNT(*) FROM information_schema.PROCESSLIST WHERE USER IN ('" + strings.Join(users, "','") + "')")
}

func TestServer(t *testing.T) {
	l := newLab(t)
	if v, err := Version(l.ctx); err != nil || !strings.HasPrefix(v, "8.0.") || strings.ContainsAny(v, "-u") {
		t.Fatal(v, err)
	}
	// An underscore in a grant stands for any character.
	list := []site.Database{named("shop_a"), named("shopxa"), named("order"), site.Database{ID: uuid.NewString(), Name: "copy", State: "complete", Config: 1}.OnMySQL()}
	list[2].Owner, list[2].App = "table", "select"
	for i, d := range list {
		if d.Name != "copy" {
			l.must(Free(l.ctx, site.DatabaseChoice{Name: d.Real, Owner: d.Owner, App: d.App, Engine: site.MySQL}))
		}
		l.must(InspectManaged(l.ctx, d, false))
		l.Cleanup(func() { l.clean(d) })
		l.must(Provision(l.ctx, d, l.app, l.ddl))
		// A repeated request continues the same database.
		l.must(Provision(l.ctx, d, l.app, l.ddl))
		if empty, err := Empty(l.ctx, d); err != nil || !empty {
			t.Fatal(d.Physical(), empty, err)
		}
		l.allowed(d, d.Role(true), l.ddl, "CREATE TABLE facts(n int); INSERT INTO facts VALUES (42)", "")
		l.allowed(d, d.Role(false), l.app, "SELECT n FROM facts", "42")
		if empty, err := Empty(l.ctx, d); err != nil || empty {
			t.Error("not empty any more", err)
		}
		if size, err := Size(l.ctx, d); err != nil || size <= 0 {
			t.Error(size, err)
		}
		for _, before := range list[:i+1] {
			l.healthy(before)
		}
	}
	for _, d := range list {
		for _, other := range list {
			if d.ID != other.ID {
				l.refused(other, d.Role(false), l.app, "SELECT 1")
				l.refused(other, d.Role(true), l.ddl, "SELECT 1")
				l.refused(d, d.Role(true), l.ddl, "SELECT * FROM "+quoted(other.Physical())+".facts", "CREATE TABLE "+quoted(other.Physical())+".mine(n int)")
			}
		}
		l.refused(d, d.Role(false), l.app, "CREATE TABLE mine(n int)", "DROP TABLE facts", "TRUNCATE facts", "CREATE TEMPORARY TABLE mine(n int)", "CREATE VIEW mine AS SELECT 1")
		for user, pw := range map[string]string{d.Role(false): l.app, d.Role(true): l.ddl} {
			l.refused(d, user, pw, "SELECT User FROM mysql.user", "CREATE USER other", "CREATE DATABASE other", "SET GLOBAL max_connections=1", "SELECT * FROM facts INTO OUTFILE '/tmp/facts'",
				"SELECT LOAD_FILE('/etc/passwd') FROM mysql.user", "CREATE EVENT later ON SCHEDULE EVERY 1 DAY DO SELECT 1", "CREATE TABLE old(n int) ENGINE=MyISAM", "GRANT SELECT ON facts TO "+account(list[1].Role(false)),
				"ALTER USER "+account(user)+" COMMENT 'x'", "SHUTDOWN")
		}
	}

	// Names that somebody else made on this server are taken too.
	l.admin("CREATE USER visitor@'%' IDENTIFIED BY 'visitor-password'; CREATE DATABASE theirs")
	t.Cleanup(func() { admin(context.Background(), "DROP USER visitor@'%'; DROP DATABASE theirs") })
	for c, field := range map[site.DatabaseChoice]string{{Name: "shop_a"}: "name", {Name: "theirs"}: "name", {Name: "fine", Owner: "visitor"}: "owner", {Name: "fine", App: "select"}: "application"} {
		c.Engine = site.MySQL
		if err := Free(l.ctx, c); !errors.Is(err, site.ErrNameTaken) || site.RefusedField(err) != field {
			t.Error(c, err, site.RefusedField(err))
		}
	}
	theirs := named("theirs")
	if Provision(l.ctx, theirs, l.app, l.ddl) == nil {
		t.Error("took over a database of somebody else")
	}
	if n := l.admin("SELECT COUNT(*) FROM mysql.user WHERE User LIKE 'theirs%'"); n != "0" {
		t.Error("left logins behind:", n)
	}
	// Rights that Keelstead did not give.
	d := list[0]
	for grant, revoke := range map[string]string{
		"GRANT SELECT ON `shop_a`.* TO visitor@'%'":                     "REVOKE SELECT ON `shop_a`.* FROM visitor@'%'",
		"GRANT SELECT ON `shop%`.* TO visitor@'%'":                      "REVOKE SELECT ON `shop%`.* FROM visitor@'%'",
		"GRANT SELECT ON shop_a.facts TO visitor@'%'":                   "REVOKE SELECT ON shop_a.facts FROM visitor@'%'",
		"GRANT SELECT ON theirs.* TO shop_a_app@localhost":              "REVOKE SELECT ON theirs.* FROM shop_a_app@localhost",
		"GRANT CREATE ON `shop\\_a`.* TO shop_a_app@localhost":          "REVOKE CREATE ON `shop\\_a`.* FROM shop_a_app@localhost",
		"GRANT PROCESS ON *.* TO shop_a_owner@localhost":                "REVOKE PROCESS ON *.* FROM shop_a_owner@localhost",
		"GRANT SYSTEM_VARIABLES_ADMIN ON *.* TO shop_a_owner@localhost": "REVOKE SYSTEM_VARIABLES_ADMIN ON *.* FROM shop_a_owner@localhost",
		"GRANT GRANT OPTION ON `shop\\_a`.* TO shop_a_owner@localhost":  "REVOKE GRANT OPTION ON `shop\\_a`.* FROM shop_a_owner@localhost",
		"GRANT visitor@'%' TO shop_a_app@localhost":                     "REVOKE visitor@'%' FROM shop_a_app@localhost",
		"CREATE USER shop_a_app@'%'":                                    "DROP USER shop_a_app@'%'",
		"ALTER USER shop_a_app@localhost ACCOUNT LOCK":                  "ALTER USER shop_a_app@localhost ACCOUNT UNLOCK",
		"ALTER USER visitor@'%' COMMENT 'Keelstead " + d.ID + " read'":  "ALTER USER visitor@'%' COMMENT ''",
	} {
		l.admin(grant)
		if InspectManaged(l.ctx, d, true) == nil {
			t.Error("did not notice: " + grant)
		}
		l.admin(revoke)
		l.healthy(d)
	}

	// Remove one after another. The rest must not notice.
	for i, d := range list {
		l.must(Disable(l.ctx, d))
		l.refused(d, d.Role(false), l.app, "SELECT 1")
		l.refused(d, d.Role(true), l.ddl, "SELECT 1")
		if i%2 == 0 {
			l.must(Remove(l.ctx, d))
		} else {
			// What a clean-up of a retired site does, one recorded step at a time.
			for range 2 {
				o, err := InspectRemoval(l.ctx, d)
				l.must(err)
				if o == (RetiredObjects{}) || o.Apply(l.ctx, list[(i+1)%len(list)]) == nil {
					t.Fatal("wrong object", o)
				}
				l.must(o.Apply(l.ctx, d))
			}
		}
		if o, err := InspectRemoval(l.ctx, d); err != nil || o != (RetiredObjects{}) {
			t.Error(o, err)
		}
		l.must(Remove(l.ctx, d))
		for _, rest := range list[i+1:] {
			l.healthy(rest)
			l.allowed(rest, rest.Role(false), l.app, "SELECT n FROM facts", "42")
		}
		if d.Name != "copy" {
			l.must(Free(l.ctx, site.DatabaseChoice{Name: d.Real, Owner: d.Owner, App: d.App, Engine: site.MySQL}))
		}
	}
	if Remove(l.ctx, theirs) == nil || l.admin("SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME='theirs'") != "1" {
		t.Error("removed a database of somebody else")
	}
}

// Every point where the creation can stop continues with the same request.
func TestInterruptedProvision(t *testing.T) {
	l := newLab(t)
	for n := range 5 {
		d := named("half")
		v, _ := Verifier("other-password")
		steps := []string{
			"CREATE USER 'half_app'@'localhost' IDENTIFIED WITH caching_sha2_password AS " + v + " ACCOUNT LOCK COMMENT 'Keelstead " + d.ID + "'",
			"CREATE USER 'half_owner'@'localhost' IDENTIFIED WITH caching_sha2_password AS " + v + " ACCOUNT LOCK COMMENT 'Keelstead " + d.ID + "'",
			"CREATE DATABASE half",
			"GRANT " + rights(site.UserSecond) + " ON `half`.* TO 'half_app'@'localhost'",
		}
		for _, q := range steps[:n] {
			l.admin(q)
		}
		l.must(InspectManaged(l.ctx, d, false))
		if n > 0 && InspectManaged(l.ctx, d, true) == nil {
			t.Error("unfinished passes as ready", n)
		}
		l.must(Provision(l.ctx, d, l.app, l.ddl))
		l.healthy(d)
		l.must(Remove(l.ctx, d))
		l.clean(d)
	}
}

func TestUserRights(t *testing.T) {
	l := newLab(t)
	d, other := l.database(named("shop")), l.database(named("store"))
	pw := map[string]string{site.UserRead: "read-password", site.UserWrite: "write-password", site.UserMigration: "migration-password"}
	reader, writer, maker := l.add(d, "reader", site.UserRead, pw["read"]), l.add(d, "writer", site.UserWrite, pw["write"]), l.add(d, "maker", site.UserMigration, pw["migration"])
	l.healthy(d)
	l.allowed(d, maker.Name, pw["migration"], "CREATE TABLE later(id int AUTO_INCREMENT PRIMARY KEY, n int); INSERT INTO later(n) VALUES (1); CREATE VIEW seen AS SELECT n FROM later; CREATE PROCEDURE wipe() DELETE FROM facts", "")
	l.allowed(d, d.Role(false), l.app, "INSERT INTO later(n) VALUES (2); SELECT COUNT(*) FROM seen", "2")
	for _, u := range []struct{ name, pw string }{{reader.Name, pw["read"]}, {writer.Name, pw["write"]}} {
		l.allowed(d, u.name, u.pw, "SELECT (SELECT n FROM facts WHERE id=1), (SELECT COUNT(*) FROM later)>1", "42\t1")
		// A procedure runs with the rights of whoever made it, so these users
		// may not call any.
		l.refused(d, u.name, u.pw, "CREATE TABLE mine(n int)", "CREATE TEMPORARY TABLE mine(n int)", "DROP TABLE facts", "TRUNCATE facts", "ALTER TABLE facts ADD x int", "CALL wipe()",
			"CREATE USER other", "SELECT * FROM mysql.user", "LOCK TABLES facts READ")
	}
	l.refused(d, reader.Name, pw["read"], "INSERT INTO facts(n) VALUES (1)", "UPDATE facts SET n=1", "DELETE FROM facts")
	l.allowed(d, writer.Name, pw["write"], "INSERT INTO facts(n) VALUES (5); UPDATE facts SET n=6 WHERE n=5; DELETE FROM facts WHERE n=6; SELECT COUNT(*) FROM facts", "1")
	l.refused(d, maker.Name, pw["migration"], "CREATE USER other", "SELECT * FROM mysql.user", "CREATE DATABASE other", "ALTER USER "+account(d.Role(true))+" IDENTIFIED BY 'known-to-maker'")
	for name, pw := range map[string]string{"reader": pw["read"], "writer": pw["write"], "maker": pw["migration"]} {
		l.refused(other, name, pw, "SELECT 1")
	}
	list, err := Users(l.ctx, d)
	l.must(err)
	if want := []site.DatabaseUser{maker, reader, writer}; !slices.Equal(list, want) {
		t.Fatal(list)
	}
	// Not one connection more than five.
	for range 5 {
		l.session(d, reader.Name, pw["read"], "")
	}
	l.refused(d, reader.Name, pw["read"], "SELECT 1")
	l.allowed(d, writer.Name, pw["write"], "SELECT 1", "1")
	l.healthy(d)
	l.healthy(other)
}

// The login of a WordPress site changes the tables of its own database, and makes
// nothing that would later run with the rights of somebody else.
func TestTablesRights(t *testing.T) {
	l := newLab(t)
	d := named("blog")
	d.Tables = true
	other := l.database(named("shop"))
	l.database(d)
	l.healthy(d)
	app := d.Role(false)
	l.allowed(d, app, l.app, "CREATE TABLE posts(id int AUTO_INCREMENT PRIMARY KEY, t varchar(20)); ALTER TABLE posts ADD KEY(t); INSERT INTO posts(t) VALUES ('a'); CREATE TEMPORARY TABLE x AS SELECT * FROM posts; TRUNCATE posts; DROP TABLE posts; SHOW TABLES LIKE 'posts'", "")
	l.refused(d, app, l.app, "CREATE VIEW v AS SELECT 1", "CREATE PROCEDURE p() SELECT 1", "CREATE FUNCTION f() RETURNS int DETERMINISTIC RETURN 1", "CREATE EVENT e ON SCHEDULE EVERY 1 DAY DO SELECT 1",
		"CREATE TRIGGER t BEFORE INSERT ON facts FOR EACH ROW SET NEW.n=1", "CREATE USER other", "SELECT * FROM mysql.user", "CREATE DATABASE other", "GRANT SELECT ON *.* TO CURRENT_USER()")
	l.refused(other, app, l.app, "SELECT 1")
	// Without the record of WordPress the same rights are somebody's change.
	d.Tables = false
	if err := InspectManaged(l.ctx, d, true); err == nil {
		t.Fatal("accepted rights that Keelstead did not give")
	}
}

func TestAddUserRefusals(t *testing.T) {
	l := newLab(t)
	d, other := l.database(named("shop")), l.database(named("store"))
	l.add(other, "helper", site.UserRead, "helper-password")
	l.admin("CREATE USER stranger@'10.0.0.1'")
	t.Cleanup(func() { admin(context.Background(), "DROP USER stranger@'10.0.0.1'") })
	v, err := Verifier("another-password")
	l.must(err)
	l.must(FreeUser(l.ctx, d, site.DatabaseUser{Name: "fine", Role: site.UserRead}))
	l.must(FreeUser(l.ctx, other, site.DatabaseUser{Name: "helper", Role: site.UserRead}))
	for _, name := range []string{"stranger", "helper", "shop_owner", "shop_app", "store_app"} {
		u := site.DatabaseUser{Name: name, Role: site.UserRead}
		if err := FreeUser(l.ctx, d, u); !errors.Is(err, site.ErrNameTaken) {
			t.Error("said it was free:", name, err)
		}
		if err := AddUser(l.ctx, d, u, v); !errors.Is(err, site.ErrNameTaken) {
			t.Error(name, err)
		}
	}
	for _, u := range []site.DatabaseUser{{Name: "ks_x", Role: site.UserRead}, {Name: "a' x", Role: site.UserRead}, {Name: "fine", Role: "owner"}, {Name: "fine", Role: former}, {Name: "fine"}} {
		if AddUser(l.ctx, d, u, v) == nil {
			t.Error("accepted", u)
		}
	}
	if AddUser(l.ctx, d, site.DatabaseUser{Name: "fine", Role: site.UserRead}, "a clear password") == nil {
		t.Error("sent a clear password")
	}
	l.healthy(d)
	l.healthy(other)
	// A repeated request finishes the same user with the password it holds.
	l.admin("CREATE USER 'again'@'localhost' IDENTIFIED BY 'half' ACCOUNT LOCK COMMENT 'Keelstead " + d.ID + " write'")
	l.must(InspectManaged(l.ctx, d, true))
	u := l.add(d, "again", site.UserWrite, "first-password")
	l.add(d, "again", site.UserWrite, "second-password")
	l.refused(d, u.Name, "first-password", "SELECT 1")
	if err := AddUser(l.ctx, d, site.DatabaseUser{Name: "again", Role: site.UserMigration}, v); !errors.Is(err, site.ErrNameTaken) {
		t.Error(err)
	}
}

// What a migration user made keeps working without that user.
func TestRemovedUser(t *testing.T) {
	l := newLab(t)
	d := l.database(named("shop"))
	reader, maker := l.add(d, "reader", site.UserRead, "read-password"), l.add(d, "maker", site.UserMigration, "migration-password")
	l.allowed(d, maker.Name, "migration-password", "CREATE PROCEDURE bump() UPDATE facts SET n=n+1; CREATE VIEW seen AS SELECT n FROM facts; CREATE TRIGGER doubled BEFORE INSERT ON facts FOR EACH ROW SET NEW.n=NEW.n*2", "")
	l.session(d, maker.Name, "migration-password", "START TRANSACTION; UPDATE facts SET n=0;")
	l.session(d, reader.Name, "read-password", "")
	l.session(d, d.Role(false), l.app, "")
	for range 2 {
		l.must(RemoveUser(l.ctx, d, maker, l.ddl))
		if n := l.sessions("maker"); n != "0" {
			t.Error("still connected:", n)
		}
		if l.sessions("reader") != "1" || l.sessions("shop_app") != "1" {
			t.Error("ended somebody else's connection")
		}
		l.refused(d, maker.Name, "migration-password", "SELECT 1")
		l.healthy(d)
	}
	l.allowed(d, d.Role(false), l.app, "CALL bump(); INSERT INTO facts(n) VALUES (4); SELECT n FROM seen", "43\n8")
	list, err := Users(l.ctx, d)
	l.must(err)
	if !slices.Equal(list, []site.DatabaseUser{reader}) {
		t.Error("still in the list", list)
	}
	logins, err := Logins(l.ctx, d)
	l.must(err)
	if _, ok := logins[maker.Name]; ok || len(logins) != 3 || !Matches(logins["reader"], "read-password") || !Matches(logins["shop_app"], l.app) {
		t.Error(len(logins), ok)
	}
	// Closing and opening the database does not let the user in again.
	a, err := Close(l.ctx, d)
	l.must(err)
	l.must(Reopen(l.ctx, d, a))
	l.refused(d, maker.Name, "migration-password", "SELECT 1")
	l.healthy(d)
	// With fewer rights, what the old user made would stop working.
	if err = FreeUser(l.ctx, d, site.DatabaseUser{Name: maker.Name, Role: site.UserRead}); !errors.Is(err, site.ErrNameTaken) {
		t.Error(err)
	}
	l.must(FreeUser(l.ctx, d, maker))
	l.add(d, maker.Name, maker.Role, "new-password")
	l.refused(d, maker.Name, "migration-password", "SELECT 1")
	l.allowed(d, d.Role(true), l.ddl, "DROP PROCEDURE bump; DROP VIEW seen; DROP TRIGGER doubled", "")
	l.must(RemoveUser(l.ctx, d, maker, l.ddl))
	if n := l.admin("SELECT COUNT(*) FROM mysql.user WHERE User='maker'"); n != "0" {
		t.Error("nothing needs the login any more, but it is still there")
	}
	// The name is free again, also for another permission.
	l.add(d, maker.Name, site.UserRead, "read-again")
	l.must(RemoveUser(l.ctx, d, reader, l.ddl))
	if RemoveUser(l.ctx, d, site.DatabaseUser{Name: "shop_app", Role: site.UserRead}, l.ddl) == nil {
		t.Error("removed the application's login")
	}
	l.healthy(d)
}

func TestPasswords(t *testing.T) {
	l := newLab(t)
	d := l.database(named("shop"))
	reader, second := l.add(d, "reader", site.UserRead, "read-password"), site.SecondLogin()
	second = l.add(d, second.Name, second.Role, "second-password")
	l.allowed(d, second.Name, "second-password", "INSERT INTO facts(n) VALUES (1); SELECT COUNT(*) FROM facts", "2")
	l.refused(d, second.Name, "second-password", "CREATE TABLE mine(n int)")
	l.session(d, reader.Name, "read-password", "")
	l.session(d, second.Name, "second-password", "")
	l.session(d, d.Role(false), l.app, "")
	v, err := Verifier("read-again")
	l.must(err)
	l.must(SetUserPassword(l.ctx, d, reader, v))
	l.refused(d, reader.Name, "read-password", "SELECT 1")
	l.must(CheckUser(l.ctx, d, reader, "read-again"))
	l.must(SetApplicationPassword(l.ctx, d, "application-again"))
	l.must(SetOwnerPassword(l.ctx, d, "owner-again"))
	if l.sessions("reader", "shop_app") != "0" || l.sessions(second.Name) != "1" {
		t.Error("wrong connections ended")
	}
	l.refused(d, d.Role(false), l.app, "SELECT 1")
	l.refused(d, d.Role(true), l.ddl, "SELECT 1")
	l.must(Check(l.ctx, d, "application-again", "owner-again"))
	if SetUserPassword(l.ctx, d, site.DatabaseUser{Name: "nobody", Role: site.UserRead}, v) == nil || SetUserPassword(l.ctx, d, site.DatabaseUser{Name: "shop_app", Role: site.UserRead}, v) == nil {
		t.Error("changed the password of another login")
	}
	// Somebody who empties a password is no login that a backup may restore.
	l.allowed(d, reader.Name, "read-again", "ALTER USER USER() IDENTIFIED BY ''", "")
	if logins, err := Logins(l.ctx, d); err != nil || logins["reader"] != "" || logins["shop_app"] == "" {
		t.Error(logins["reader"], err)
	}
}

func TestCloseDatabase(t *testing.T) {
	l := newLab(t)
	d, other := l.database(named("door")), l.database(named("next"))
	reader := l.add(d, "reader", site.UserRead, "read-password")
	l.session(d, d.Role(false), l.app, "")
	l.session(d, reader.Name, "read-password", "START TRANSACTION; SELECT * FROM facts;")
	l.session(other, other.Role(false), l.app, "")
	a, err := Close(l.ctx, d)
	l.must(err)
	if !a.Exists || !a.Open || l.sessions("reader", "door_app") != "0" || l.sessions("next_app") != "1" {
		t.Errorf("%+v", a)
	}
	l.refused(d, d.Role(false), l.app, "SELECT 1")
	l.refused(d, reader.Name, "read-password", "SELECT 1")
	// A backup of the closed database still works.
	l.dump(d)
	if again, err := Close(l.ctx, d); err != nil || !again.Exists || again.Open {
		t.Error(again, err)
	}
	l.must(Reopen(l.ctx, d, a))
	l.healthy(d)
	l.must(CheckUser(l.ctx, d, reader, "read-password"))
	if got, err := Close(l.ctx, named("missing")); err != nil || got != (database.Access{}) {
		t.Error(got, err)
	}
}

func (l lab) dump(d site.Database) *os.File {
	l.Helper()
	f, err := os.Create(filepath.Join(l.TempDir(), "dump"))
	l.must(err)
	l.Cleanup(func() { f.Close() })
	var at time.Time
	l.must(Dump(l.ctx, d, f, &at, f))
	if age := time.Since(at); age < 0 || age > time.Minute {
		l.Error("wrong time of the copy", at)
	}
	return f
}

func text(t *testing.T, f *os.File) string {
	t.Helper()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	f.Seek(0, 0)
	return string(b)
}

func TestBackupAndRestore(t *testing.T) {
	l := newLab(t)
	d := l.database(named("shop_a"))
	maker := l.add(d, "maker", site.UserMigration, "migration-password")
	l.allowed(d, maker.Name, "migration-password", strings.ReplaceAll(`CREATE TABLE notes(id int PRIMARY KEY, body text CHARACTER SET utf8mb4, raw blob, at timestamp(6) NOT NULL DEFAULT '2020-01-02 03:04:05', total int GENERATED ALWAYS AS (id*2) STORED, fact int, FOREIGN KEY (fact) REFERENCES facts(id));
INSERT INTO notes(id,body,raw,fact) VALUES (1,'line one\nCREATE DEFINER=~maker~@~localhost~ PROCEDURE \\'' ; \\\\! touch /tmp/ran ; 😀',x'00ff0a0d1a',1),(2,NULL,NULL,NULL);
delimiter ;;
CREATE FUNCTION twice(a int) RETURNS int DETERMINISTIC RETURN a*2;;
CREATE PROCEDURE bump()
BEGIN
 -- CREATE DEFINER=~maker~@~localhost~ PROCEDURE in a comment
 UPDATE facts SET n=n+1;
END;;
CREATE TRIGGER doubled BEFORE INSERT ON facts FOR EACH ROW SET NEW.n=twice(NEW.n);;
delimiter ;
CREATE VIEW seen AS SELECT id, twice(n) AS n2 FROM facts;
CREATE SQL SECURITY INVOKER VIEW own AS SELECT n FROM facts;`, "~", "`"), "")
	// After this, mysqldump adds statements that carry the database's name.
	l.admin("ALTER DATABASE shop_a CHARACTER SET latin1")
	const state = "SELECT (SELECT GROUP_CONCAT(n ORDER BY id) FROM facts), (SELECT GROUP_CONCAT(n2 ORDER BY id) FROM seen), (SELECT CONCAT(HEX(body),HEX(raw),total,at) FROM notes WHERE id=1), (SELECT COUNT(*) FROM notes WHERE body IS NULL)"
	want, err := sql(l.ctx, d.Role(true), l.ddl, d.Physical(), state)
	l.must(err)

	f := l.dump(d)
	raw := text(t, f)
	if strings.Contains(raw, "\nCREATE DEFINER") || strings.Contains(raw, "/*!50013 DEFINER") || strings.Contains(raw, "/*!50017 DEFINER") || strings.Contains(raw, "DATABASE `shop_a`") {
		t.Error("the copy still names the original")
	}
	if !strings.Contains(raw, "-- CREATE DEFINER=`maker`@`localhost` PROCEDURE in a comment") {
		t.Error("changed the text of a procedure")
	}
	for name, role := range map[string]string{"back": "copy", "kept": "retired"} {
		to := named(name)
		l.must(CheckRestore(l.ctx, to, f.Name()))
		l.Cleanup(func() { l.clean(to) })
		l.must(Restore(l.ctx, to, f.Name(), "app-password", "owner-password", role == "retired"))
		if role == "retired" {
			l.refused(to, to.Role(false), "app-password", "SELECT 1")
			if o, err := InspectRemoval(l.ctx, to); err != nil || o == (RetiredObjects{}) {
				t.Error(o, err)
			}
			continue
		}
		l.must(InspectManaged(l.ctx, to, true))
		l.allowed(to, to.Role(true), "owner-password", state, want)
		l.allowed(to, to.Role(false), "app-password", "INSERT INTO facts(n) VALUES (5); CALL bump(); SELECT n FROM facts ORDER BY id DESC LIMIT 1", "11")
		if n := l.admin("SELECT COUNT(*) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA='back' AND DEFINER<>'back_owner@localhost'"); n != "0" {
			t.Error("made by a login of the original")
		}
		if CheckRestore(l.ctx, to, f.Name()) == nil {
			t.Error("would restore into a database that exists")
		}
	}
	if _, err := os.Stat("/tmp/ran"); err == nil {
		t.Error("the text of a row ran as a command")
	}
	l.healthy(d)
	l.allowed(d, d.Role(true), l.ddl, state, want)

	// A copy that ends early, or that is not from MySQL, is refused.
	b, err := os.ReadFile(f.Name())
	l.must(err)
	for name, data := range map[string][]byte{"short": b[:len(b)-9], "empty": nil, "other": []byte("PGDMP")} {
		path := filepath.Join(t.TempDir(), name)
		l.must(os.WriteFile(path, data, 0o600))
		if CheckRestore(l.ctx, named("fresh"), path) == nil {
			t.Error("accepted a copy that is " + name)
		}
	}
}

// A copy keeps what tables, variables and parameters get when nobody says
// otherwise, also when it returns under its own name.
func TestRestoredDefaults(t *testing.T) {
	l := newLab(t)
	d := l.database(named("shop_source"))
	l.allowed(d, d.Role(true), l.ddl, "ALTER DATABASE shop_source CHARACTER SET utf8mb4 COLLATE utf8mb4_bin; CREATE TABLE items(code varchar(40) PRIMARY KEY); INSERT INTO items VALUES ('a'),('A')", "")
	f := l.dump(d)
	l.clean(d)
	for _, name := range []string{"shop_source", "shop_copy"} {
		to := named(name)
		l.Cleanup(func() { l.clean(to) })
		l.must(CheckRestore(l.ctx, to, f.Name()))
		l.must(Restore(l.ctx, to, f.Name(), "app-password", "owner-password", false))
		if got := l.admin("SELECT DEFAULT_COLLATION_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME='" + name + "'"); got != "utf8mb4_bin" {
			t.Error(name, got)
		}
		l.allowed(to, to.Role(true), "owner-password", "CREATE TABLE more(code varchar(40) PRIMARY KEY); INSERT INTO more SELECT code FROM items; SELECT COUNT(*) FROM more", "2")
	}
}

// What names its own database works in a copy under another name, and never
// reaches the original.
func TestCopyNamesItself(t *testing.T) {
	l := newLab(t)
	d := l.database(named("shop"))
	l.allowed(d, d.Role(true), l.ddl, `CREATE TABLE shop(id int PRIMARY KEY, n int); INSERT INTO shop VALUES (1,5);
delimiter ;;
CREATE FUNCTION twice(a int) RETURNS int DETERMINISTIC RETURN a*2;;
CREATE PROCEDURE total() SELECT COUNT(*) FROM shop.facts;;
CREATE PROCEDURE both_names() SELECT shop.n+(SELECT MAX(n) FROM shop.facts) FROM shop;;
CREATE TRIGGER doubled BEFORE INSERT ON shop.facts FOR EACH ROW SET NEW.n=shop.twice(NEW.n);;
CREATE VIEW seen AS SELECT shop.twice(shop.n) AS n FROM shop;;
SET sql_mode='ANSI_QUOTES';;
CREATE PROCEDURE ansi() SELECT 'shop.facts', COUNT(*) FROM "shop"."facts";;
delimiter ;`, "")
	f := l.dump(d)
	to := named("shop_copy")
	l.Cleanup(func() { l.clean(to) })
	l.must(CheckRestore(l.ctx, to, f.Name()))
	l.must(Restore(l.ctx, to, f.Name(), "app-password", "owner-password", false))
	l.allowed(to, to.Role(false), "app-password", "INSERT INTO facts(n) VALUES (4); CALL total(); CALL both_names(); SELECT n FROM seen; CALL ansi()", "2\n47\n10\nshop.facts\t2")
	l.allowed(d, d.Role(false), l.app, "CALL total()", "1")

	// One that cannot be understood is refused before anything is made.
	l.allowed(d, d.Role(true), l.ddl, `CREATE PROCEDURE unclear() SELECT shop.n FROM shop, shop.facts`, "")
	f = l.dump(d)
	if err := CheckRestore(l.ctx, named("shop_other"), f.Name()); err == nil || !strings.Contains(err.Error(), "unclear") {
		t.Error("does not say which procedure:", err)
	}
	l.clean(d)
	l.must(CheckRestore(l.ctx, d, f.Name()))
}

// A text that a procedure puts together can name the database in many ways.
func TestCopyRunsText(t *testing.T) {
	l := newLab(t)
	d := l.database(named("shop"))
	run := func(name, text string) string {
		return "delimiter ;;\nCREATE PROCEDURE " + name + "(a text) BEGIN SET @q=" + text + "; PREPARE cmd FROM @q; EXECUTE cmd; DEALLOCATE PREPARE cmd; END;;\ndelimiter ;\n"
	}
	l.allowed(d, d.Role(true), l.ddl, run("own", "CONCAT('SELECT COUNT(*) FROM `', DATABASE(), '`.', a)"), "")
	f, to := l.dump(d), named("shop_copy")
	l.Cleanup(func() { l.clean(to) })
	l.must(CheckRestore(l.ctx, to, f.Name()))
	l.must(Restore(l.ctx, to, f.Name(), "app-password", "owner-password", false))
	l.allowed(to, to.Role(false), "app-password", "INSERT INTO facts(n) VALUES (1); CALL own('facts')", "2")

	for i, text := range []string{"CONCAT('SELECT COUNT(*) FROM ', 'shop', '.facts')", "CONCAT('SELECT COUNT(*) FROM sh', 'op.facts')", "CONCAT('SELECT COUNT(*) FROM ', a, '.facts')"} {
		l.allowed(d, d.Role(true), l.ddl, run("other", text)+"CALL other('shop')", "1")
		f = l.dump(d)
		if err := CheckRestore(l.ctx, named("shop_other"), f.Name()); err == nil || !strings.Contains(err.Error(), "procedure other") {
			t.Error(i, "does not say which procedure:", err)
		}
		l.allowed(d, d.Role(true), l.ddl, "DROP PROCEDURE other", "")
	}
	// Under its own name everything still works.
	l.clean(d)
	l.must(CheckRestore(l.ctx, d, f.Name()))
}

// One procedure can use the text that another one puts together.
func TestCopyGivesText(t *testing.T) {
	l := newLab(t)
	d := l.database(named("shop"))
	l.allowed(d, d.Role(true), l.ddl, `delimiter ;;
CREATE PROCEDURE run(q text) BEGIN SET @q=q; PREPARE cmd FROM @q; EXECUTE cmd; DEALLOCATE PREPARE cmd; END;;
CREATE PROCEDURE counts(db text) SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=db AND table_name='facts';;
CREATE PROCEDURE total() BEGIN CALL run(CONCAT('SELECT COUNT(*) FROM ', DATABASE(), '.facts')); CALL counts(DATABASE()); END;;
delimiter ;`, "")
	f, to := l.dump(d), named("shop_copy")
	l.Cleanup(func() { l.clean(to) })
	l.must(CheckRestore(l.ctx, to, f.Name()))
	l.must(Restore(l.ctx, to, f.Name(), "app-password", "owner-password", false))
	l.allowed(to, to.Role(false), "app-password", "CALL total()", "1\n1")

	for i, text := range []string{
		"BEGIN DECLARE db text DEFAULT 'shop'; CALL run(CONCAT('SELECT COUNT(*) FROM ', db, '.facts')); END",
		"BEGIN DECLARE a, b text; SET a='sh', b='op'; CALL run(CONCAT('SELECT COUNT(*) FROM ', a, b, '.facts')); END",
		"CALL counts('shop')",
		"SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=CONCAT('sh','op') AND table_name='facts'",
	} {
		l.allowed(d, d.Role(true), l.ddl, "delimiter ;;\nCREATE PROCEDURE other() "+text+";;\ndelimiter ;\nCALL other()", "1")
		f = l.dump(d)
		if err := CheckRestore(l.ctx, named("shop_other"), f.Name()); err == nil || !strings.Contains(err.Error(), "procedure other") {
			t.Error(i, "does not say which procedure:", err)
		}
		l.allowed(d, d.Role(true), l.ddl, "DROP PROCEDURE other", "")
	}
}

// In a trigger, NEW and OLD are rows, also when the database has that name.
func TestCopyRows(t *testing.T) {
	for _, name := range []string{"new", "old"} {
		l := newLab(t)
		d := l.database(named(name))
		l.allowed(d, d.Role(true), l.ddl, "CREATE TABLE kept(n int);\ndelimiter ;;\nCREATE TRIGGER a BEFORE UPDATE ON facts FOR EACH ROW BEGIN SET new.n=new.n+old.n; INSERT INTO "+name+".kept VALUES ("+name+".n); END;;\ndelimiter ;", "")
		f, to := l.dump(d), named(name+"_copy")
		l.Cleanup(func() { l.clean(to) })
		l.must(CheckRestore(l.ctx, to, f.Name()))
		l.must(Restore(l.ctx, to, f.Name(), "app-password", "owner-password", false))
		l.allowed(to, to.Role(false), "app-password", "UPDATE facts SET n=1; SELECT n FROM facts; SELECT n FROM kept", "43\n"+map[string]string{"new": "43", "old": "42"}[name])
	}
}

// A copy that came from somewhere else can hold any statement.
func TestHostileRestore(t *testing.T) {
	l := newLab(t)
	other := l.database(named("other"))
	for i, line := range []string{"DROP TABLE other.facts;", "\\! touch /tmp/ran", "system touch /tmp/ran", "\\. /etc/passwd", "CREATE USER hostile;", "SELECT 1 INTO OUTFILE '/tmp/ran';", "LOAD DATA LOCAL INFILE '/etc/passwd' INTO TABLE got;", "SET GLOBAL max_connections=1;"} {
		path := filepath.Join(t.TempDir(), "dump")
		f, err := os.Create(path)
		l.must(err)
		z := gzip.NewWriter(f)
		z.Write([]byte("-- MySQL dump 10.13  Distrib 8.0.46, for Linux (x86_64)\n--\nCREATE TABLE got(n text);\n" + line + "\n-- Dump completed\n"))
		l.must(errors.Join(z.Close(), f.Close(), os.Chmod(path, 0o600)))
		d := named("into" + string(rune('a'+i)))
		t.Cleanup(func() { l.clean(d) })
		if Restore(l.ctx, d, path, l.app, l.ddl, false) == nil {
			t.Error("accepted: " + line)
		}
	}
	if _, err := os.Stat("/tmp/ran"); err == nil {
		t.Error("a statement of the copy reached the server")
	}
	l.healthy(other)
	l.allowed(other, other.Role(false), l.app, "SELECT n FROM facts", "42")
}

// The site keeps writing while it is copied. A table change that waits for
// the copy, or that the copy waits for, must not hold it up for long.
func TestBackupBesideWork(t *testing.T) {
	l := newLab(t)
	d := l.database(named("busy"))
	waitForLock = 2 * time.Second
	t.Cleanup(func() { waitForLock = 30 * time.Second })
	// An unfinished write is not in the copy, and nobody waits.
	writer := l.session(d, d.Role(false), l.app, "START TRANSACTION; INSERT INTO facts(n) VALUES (7);")
	if raw := text(t, l.dump(d)); !strings.Contains(raw, "(1,42)") || strings.Contains(raw, "7)") {
		t.Error("wrong rows in the copy")
	}
	writer.Process.Kill()
	// Somebody holds the whole table.
	l.session(d, d.Role(true), l.ddl, "LOCK TABLES facts WRITE;")
	f, err := os.Create(filepath.Join(t.TempDir(), "dump"))
	l.must(err)
	defer f.Close()
	start, at := time.Now(), time.Time{}
	if err = Dump(l.ctx, d, f, &at, f); err == nil || !strings.Contains(err.Error(), "table change") || time.Since(start) > 15*time.Second {
		t.Error(err, time.Since(start))
	}
	if n := l.sessions("root"); n != "1" {
		t.Error("the copy still waits in the server:", n)
	}
	ctx, cancel := context.WithTimeout(l.ctx, time.Second)
	defer cancel()
	if err = Dump(ctx, d, f, &at, f); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, database.ErrDumpCleanup) {
		t.Error(err)
	}
	if n := l.sessions("root"); n != "1" {
		t.Error("the stopped copy still waits in the server:", n)
	}
}

func TestBrokenView(t *testing.T) {
	l := newLab(t)
	d := l.database(named("shop"))
	l.allowed(d, d.Role(true), l.ddl, "CREATE VIEW seen AS SELECT n FROM facts; ALTER TABLE facts DROP n", "")
	f, err := os.Create(filepath.Join(t.TempDir(), "dump"))
	l.must(err)
	defer f.Close()
	var at time.Time
	if err = Dump(l.ctx, d, f, &at, f); err == nil || !strings.Contains(err.Error(), "seen") {
		t.Error("does not say which view:", err)
	}
}

func TestMaskOnServer(t *testing.T) {
	l := newLab(t)
	d := l.database(named("shop"))
	owner := func(q string) {
		t.Helper()
		l.allowed(d, d.Role(true), l.ddl, q, "")
	}
	owner("DROP TABLE facts; CREATE TABLE people(id int PRIMARY KEY, Mail varchar(80) UNIQUE, note text, at timestamp NOT NULL DEFAULT '2020-01-02 03:04:05' ON UPDATE CURRENT_TIMESTAMP); INSERT INTO people(id,Mail,note) VALUES (1,'a@b.c','x'),(2,'d@e.f','y'); CREATE VIEW seen AS SELECT id FROM people")
	policy := func(raw string) database.MaskRules {
		t.Helper()
		m, err := database.ParseMask([]byte(raw))
		l.must(err)
		rules, err := m.For("shop", []string{"shop"})
		l.must(err)
		return rules
	}
	rules := policy(`[{"table":"people","column":"id","action":"keep"},{"table":"people","column":"Mail","action":"email"},{"table":"people","column":"note","action":"null"},{"table":"people","column":"at","action":"keep"}]`)
	l.must(CheckMask(l.ctx, rules, d, l.ddl))
	l.must(Mask(l.ctx, rules, d, l.ddl))
	l.allowed(d, d.Role(false), l.app, "SELECT COUNT(*), COUNT(DISTINCT Mail), SUM(Mail LIKE '%@example.invalid'), COUNT(note), MAX(at) FROM people", "2\t2\t2\t0\t2020-01-02 03:04:05")
	if CheckMask(l.ctx, rules[1:], d, l.ddl) == nil {
		t.Error("accepted a column without a rule")
	}
	for change, undo := range map[string]string{
		"ALTER TABLE people ADD twice int GENERATED ALWAYS AS (id*2) STORED":                     "ALTER TABLE people DROP twice",
		"CREATE TRIGGER t BEFORE UPDATE ON people FOR EACH ROW SET NEW.note='kept in a trigger'": "DROP TRIGGER t",
		"CREATE TABLE added(n int)": "DROP TABLE added",
	} {
		owner(change)
		more := rules
		if strings.Contains(change, "twice") {
			more = append(slices.Clone(rules), database.MaskRule{Table: "people", Column: "twice", Action: "keep"})
		}
		if CheckMask(l.ctx, more, d, l.ddl) == nil || Mask(l.ctx, more, d, l.ddl) == nil {
			t.Error("accepted: " + change)
		}
		owner(undo)
	}
	// The value does not fit, so nothing changes.
	owner("UPDATE people SET note='z'; ALTER TABLE people MODIFY note varchar(5)")
	rules[2].Action = "random"
	if Mask(l.ctx, rules, d, l.ddl) == nil {
		t.Error("cut a value")
	}
	l.allowed(d, d.Role(false), l.app, "SELECT COUNT(*) FROM people WHERE note='z'", "2")
}
