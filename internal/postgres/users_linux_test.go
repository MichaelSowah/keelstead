// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/site"
)

type usersLab struct {
	*testing.T
	ctx      context.Context
	app, ddl string
}

func (l usersLab) must(err error) {
	l.Helper()
	if err != nil {
		l.Fatal(err)
	}
}

// as runs a query with one login.
func (l usersLab) as(d site.Database, user, password, query string) (string, bool) {
	l.Helper()
	out, err := sql(l.ctx, d.Physical(), user, password, query)
	return out, err == nil
}

func (l usersLab) allowed(d site.Database, user, password, query, want string) {
	l.Helper()
	if out, ok := l.as(d, user, password, query); !ok || out != want {
		l.Errorf("%s: %s: %q %v", user, query, out, ok)
	}
}

func (l usersLab) refused(d site.Database, user, password string, queries ...string) {
	l.Helper()
	for _, query := range queries {
		if out, ok := l.as(d, user, password, query); ok {
			l.Errorf("%s may: %s: %q", user, query, out)
		}
	}
}

func (l usersLab) add(d site.Database, name, role, password string) site.DatabaseUser {
	l.Helper()
	u := site.DatabaseUser{Name: name, Role: role}
	v, err := Verifier(password)
	l.must(err)
	l.must(AddUser(l.ctx, d, u, v))
	l.must(CheckUser(l.ctx, d, u, password))
	return u
}

func (l usersLab) healthy(d site.Database) {
	l.Helper()
	l.must(InspectManaged(l.ctx, d, true))
	l.must(Check(l.ctx, d, l.app, l.ddl))
}

func (l usersLab) database(d site.Database) site.Database {
	l.Helper()
	l.Cleanup(func() { l.clean(d) })
	l.must(ProvisionManaged(l.ctx, d, l.app, l.ddl))
	l.allowed(d, d.Role(true), l.ddl, "CREATE TABLE facts(id serial, n int); INSERT INTO facts(n) VALUES (42); CREATE SCHEMA extra; CREATE TABLE extra.more(n int); INSERT INTO extra.more VALUES (7)", "")
	return d
}

// clean leaves the server as it was, whatever state a test stopped in.
func (l usersLab) clean(d site.Database) {
	ctx := context.Background()
	if _, err := sql(ctx, "postgres", "postgres", "", `DROP DATABASE IF EXISTS "`+d.Physical()+`" WITH (FORCE);
DO $$ DECLARE r name; BEGIN FOR r IN SELECT rolname FROM pg_roles WHERE starts_with(shobj_description(oid,'pg_authid'),'Keelstead `+d.ID+`') ORDER BY oid DESC LOOP EXECUTE format('DROP ROLE %I', r); END LOOP; END $$;`); err != nil {
		l.Error("cleanup:", err)
	}
	raw, err := os.ReadFile(hba)
	if err != nil {
		l.Error(err)
	}
	rest, _ := cutUsers(string(raw), d)
	before, after, _ := strings.Cut("\n"+rest, "\n"+rules(d))
	if err = os.WriteFile(hba, []byte(strings.TrimPrefix(before+"\n"+after, "\n")), 0o640); err == nil {
		err = reloadRules(ctx)
	}
	if err != nil {
		l.Error("cleanup:", err)
	}
}

func labUsers(t *testing.T) usersLab {
	return usersLab{t, postgresLab(t), strings.Repeat("a", 64), strings.Repeat("d", 64)}
}

func TestUserRights(t *testing.T) {
	l := labUsers(t)
	old := site.Database{ID: uuid.NewString(), Name: "app", State: "complete", Config: 1}
	for word, d := range map[string]site.Database{"or": l.database(named("order")), "old": l.database(old)} {
		pw := map[string]string{site.UserRead: "read-password", site.UserWrite: "write-password", site.UserMigration: "migration-password"}
		reader := l.add(d, word+"_reader", site.UserRead, pw["read"])
		writer := l.add(d, word+"_writer", site.UserWrite, pw["write"])
		maker := l.add(d, word+"_maker", site.UserMigration, pw["migration"])
		l.healthy(d)

		// Made by the migration user, it belongs to the owner. The application
		// and the other users reach it like every other table.
		l.allowed(d, maker.Name, pw["migration"], "CREATE TABLE later(id serial, n int); INSERT INTO later(n) VALUES (1); CREATE SCHEMA newer; CREATE TABLE newer.deep(n int); INSERT INTO newer.deep VALUES (3); SELECT tableowner FROM pg_tables WHERE tablename='later'", d.Role(true))
		l.allowed(d, d.Role(false), l.app, "INSERT INTO later(n) VALUES (2); SELECT count(*) FROM later", "2")
		for _, u := range []struct{ name, pw string }{{reader.Name, pw["read"]}, {writer.Name, pw["write"]}} {
			l.allowed(d, u.name, u.pw, "SELECT (SELECT n FROM facts WHERE id=1), (SELECT n FROM extra.more), (SELECT count(*) FROM later)>1, (SELECT n FROM newer.deep)", "42|7|t|3")
			l.refused(d, u.name, u.pw, "CREATE TABLE mine(n int)", "CREATE TABLE extra.mine(n int)", "CREATE SCHEMA mine", "CREATE TEMP TABLE mine(n int)", "DROP TABLE facts", "TRUNCATE facts",
				"ALTER TABLE facts ADD x int", `SET ROLE "`+d.Role(true)+`"`, `SET ROLE "`+d.Role(false)+`"`, "CREATE ROLE other", `ALTER ROLE "`+u.name+`" CONNECTION LIMIT -1`, "SELECT * FROM pg_authid")
		}
		l.refused(d, reader.Name, pw["read"], "INSERT INTO facts(n) VALUES (1)", "UPDATE facts SET n=1", "DELETE FROM facts", "INSERT INTO newer.deep VALUES (1)", "SELECT nextval('facts_id_seq')")
		l.allowed(d, writer.Name, pw["write"], "INSERT INTO facts(n) VALUES (5); INSERT INTO later(n) VALUES (5); INSERT INTO newer.deep VALUES (5); UPDATE facts SET n=6 WHERE n=5; DELETE FROM facts WHERE n=6; SELECT count(*) FROM facts", "1")
		// Without the owner's role, a migration user has no rights at all.
		l.refused(d, maker.Name, pw["migration"], "SET ROLE NONE; SELECT n FROM facts", "SET ROLE NONE; CREATE TABLE mine(n int)", "CREATE ROLE other", "SELECT * FROM pg_authid", "CREATE DATABASE other")

		list, err := Users(l.ctx, d)
		l.must(err)
		if want := []site.DatabaseUser{maker, reader, writer}; !slices.Equal(list, want) {
			t.Fatal(list)
		}
		// Not one connection more than five.
		var open []*exec.Cmd
		for range 5 {
			open = append(open, l.session(d, reader.Name, pw["read"]))
		}
		l.refused(d, reader.Name, pw["read"], "SELECT 1")
		l.allowed(d, writer.Name, pw["write"], "SELECT 1", "1")
		for _, c := range open {
			end(c)
		}
		l.healthy(d)
	}
	// Nobody reaches the other database, not even the one everybody may open.
	for u, pw := range map[string]string{"or_reader": "read-password", "or_writer": "write-password", "or_maker": "migration-password"} {
		l.refused(old, u, pw, "SELECT 1")
		if _, err := sql(l.ctx, "postgres", u, pw, "SELECT 1"); err == nil {
			t.Error(u + " opened the postgres database")
		}
	}
}

// Read only is about what the user may do itself. A function that the
// application made to run with the owner's rights still has them, and
// PostgreSQL lets everybody call a new function. The documentation says so.
func TestFunctionsOfTheApplication(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("calls"))
	reader, writer := l.add(d, "calls_reader", site.UserRead, "read-password"), l.add(d, "calls_writer", site.UserWrite, "write-password")
	count := func(want string) {
		t.Helper()
		l.allowed(d, d.Role(false), l.app, "SELECT count(*) FROM facts", want)
	}
	owner := func(query string) {
		t.Helper()
		l.allowed(d, d.Role(true), l.ddl, query, "")
	}
	const body = " AS $$ INSERT INTO facts(n) VALUES (1); $$ LANGUAGE sql"
	owner("CREATE FUNCTION plain() RETURNS void" + body + "; CREATE FUNCTION elevated() RETURNS void" + body + " SECURITY DEFINER; CREATE FUNCTION wipe() RETURNS void AS $$ TRUNCATE facts; $$ LANGUAGE sql SECURITY DEFINER")
	// An ordinary function has only the rights of the user who calls it.
	l.refused(d, reader.Name, "read-password", "SELECT plain()")
	count("1")
	l.allowed(d, reader.Name, "read-password", "SELECT elevated()", "")
	count("2")
	l.allowed(d, writer.Name, "write-password", "SELECT wipe()", "")
	count("0")
	// What the documentation tells a developer to do about it.
	owner("REVOKE EXECUTE ON FUNCTION elevated(), wipe() FROM PUBLIC; GRANT EXECUTE ON FUNCTION elevated(), wipe() TO " + quoted(d.Role(false)))
	l.refused(d, reader.Name, "read-password", "SELECT elevated()", "SELECT wipe()")
	l.refused(d, writer.Name, "write-password", "SELECT elevated()", "SELECT wipe()")
	l.allowed(d, d.Role(false), l.app, "SELECT elevated()", "")
	count("1")
	l.healthy(d)
}

// end stops a client. It waits for input even when its connection has ended.
func end(c *exec.Cmd) {
	c.Process.Kill()
	c.Wait()
}

// session keeps a connection open until it is ended.
func (l usersLab) session(d site.Database, user, password string) *exec.Cmd {
	l.Helper()
	c := exec.CommandContext(l.ctx, "/usr/bin/psql", "-XqAtw", "-h", site.Socket, "-d", d.Physical(), "-U", user)
	c.Env = []string{"PATH=/usr/bin:/bin", "PGPASSWORD=" + password}
	in, err := c.StdinPipe()
	l.must(err)
	out, err := c.StdoutPipe()
	l.must(err)
	l.must(c.Start())
	l.Cleanup(func() { c.Process.Kill() })
	_, err = in.Write([]byte("SELECT 1;\n"))
	l.must(err)
	b := make([]byte, 2)
	if _, err = out.Read(b); err != nil || b[0] != '1' {
		l.Fatal("no session for "+user, err)
	}
	return c
}

func (l usersLab) sessions(users ...string) string {
	l.Helper()
	out, err := sql(l.ctx, "postgres", "postgres", "", "SELECT count(*) FROM pg_stat_activity WHERE usename IN ('"+strings.Join(users, "','")+"')")
	l.must(err)
	return out
}

func TestAddUserRefusals(t *testing.T) {
	l := labUsers(t)
	d, other := l.database(named("shop")), l.database(named("store"))
	l.add(other, "helper", site.UserRead, "helper-password")
	_, err := sql(l.ctx, "postgres", "postgres", "", "CREATE ROLE stranger LOGIN")
	l.must(err)
	t.Cleanup(func() { sql(context.Background(), "postgres", "postgres", "", "DROP ROLE stranger") })
	v, err := Verifier("another-password")
	l.must(err)
	l.must(FreeUser(l.ctx, d, site.DatabaseUser{Name: "fine", Role: site.UserRead}))
	l.must(FreeUser(l.ctx, other, site.DatabaseUser{Name: "helper", Role: site.UserRead}))
	for _, name := range []string{"stranger", "helper", "shop_owner", "shop_app", "store_app"} {
		if err := FreeUser(l.ctx, d, site.DatabaseUser{Name: name, Role: site.UserRead}); !errors.Is(err, site.ErrNameTaken) {
			t.Error("said it was free:", name, err)
		}
		if err := AddUser(l.ctx, d, site.DatabaseUser{Name: name, Role: site.UserRead}, v); !errors.Is(err, site.ErrNameTaken) {
			t.Error(name, err)
		}
	}
	for _, u := range []site.DatabaseUser{{Name: "ks_x", Role: site.UserRead}, {Name: `a" x`, Role: site.UserRead}, {Name: "fine", Role: "owner"}, {Name: "fine"}} {
		if AddUser(l.ctx, d, u, v) == nil {
			t.Error("accepted", u)
		}
	}
	if AddUser(l.ctx, d, site.DatabaseUser{Name: "fine", Role: site.UserRead}, "a clear password") == nil {
		t.Error("sent a clear password")
	}
	l.healthy(d)
	l.healthy(other)
	l.must(CheckUser(l.ctx, other, site.DatabaseUser{Name: "helper", Role: site.UserRead}, "helper-password"))

	// A repeated request finishes the same user with the password it holds.
	u := l.add(d, "again", site.UserWrite, "first-password")
	l.add(d, "again", site.UserWrite, "second-password")
	l.refused(d, u.Name, "first-password", "SELECT 1")
	// The same name with another permission is another request.
	if err := AddUser(l.ctx, d, site.DatabaseUser{Name: "again", Role: site.UserMigration}, v); !errors.Is(err, site.ErrNameTaken) {
		t.Error(err)
	}
	// Someone with administrator rights adds a login that Keelstead does not know.
	for _, q := range []string{`GRANT "shop_owner" TO stranger`, `GRANT CONNECT ON DATABASE "shop" TO stranger`, `COMMENT ON ROLE stranger IS 'Keelstead ` + d.ID + ` read'`, `GRANT "shop_owner" TO again`} {
		_, err = sql(l.ctx, "postgres", "postgres", "", q)
		l.must(err)
		if InspectManaged(l.ctx, d, true) == nil {
			t.Error("did not notice: " + q)
		}
		undo := strings.NewReplacer("GRANT", "REVOKE", " TO ", " FROM ", ` IS 'Keelstead `+d.ID+` read'`, " IS NULL").Replace(q)
		_, err = sql(l.ctx, "postgres", "postgres", "", undo)
		l.must(err)
		l.healthy(d)
	}
}

// A migration user acts as the owner. Before leaving, this one does what it
// can to come back.
func TestRemovedUserCannotComeBack(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("shop"))
	reader := l.add(d, "reader", site.UserRead, "read-password")
	maker := l.add(d, "maker", site.UserMigration, "migration-password")
	l.allowed(d, maker.Name, "migration-password", `CREATE TABLE made(n int); INSERT INTO made VALUES (9);
ALTER ROLE "shop_owner" PASSWORD 'known-to-maker'; ALTER ROLE "shop_owner" SET search_path='nowhere';
ALTER ROLE "shop_owner" IN DATABASE "shop" SET statement_timeout=1;
GRANT ALL ON SCHEMA public TO maker WITH GRANT OPTION; GRANT ALL ON ALL TABLES IN SCHEMA public TO maker WITH GRANT OPTION; GRANT ALL ON DATABASE "shop" TO maker WITH GRANT OPTION;
ALTER DEFAULT PRIVILEGES GRANT ALL ON TABLES TO maker;
SET ROLE NONE; CREATE TABLE own(n int); INSERT INTO own VALUES (8); CREATE SCHEMA hidden; GRANT SELECT ON made TO reader;`, "")
	asUser, asOwner := l.session(d, maker.Name, "migration-password"), l.session(d, d.Role(true), "known-to-maker")
	stays := l.session(d, reader.Name, "read-password")
	serves := l.session(d, d.Role(false), l.app)
	if l.sessions("maker", "shop_owner") != "2" {
		t.Fatal("expected two sessions")
	}
	l.must(RemoveUser(l.ctx, d, maker, l.ddl))
	if n := l.sessions("maker", "shop_owner"); n != "0" {
		t.Error("still connected:", n)
	}
	if l.sessions("reader") != "1" || l.sessions("shop_app") != "1" {
		t.Error("ended somebody else's connection")
	}
	for _, c := range []*exec.Cmd{asUser, asOwner, stays, serves} {
		end(c)
	}
	l.refused(d, maker.Name, "migration-password", "SELECT 1")
	l.refused(d, d.Role(true), "known-to-maker", "SELECT 1")
	l.healthy(d)
	l.allowed(d, d.Role(true), l.ddl, "SHOW search_path; SHOW statement_timeout; SELECT string_agg(DISTINCT tableowner,',') FROM pg_tables WHERE schemaname='public'", "\"$user\", public\n0\nshop_owner")
	l.allowed(d, d.Role(true), l.ddl, "SELECT n FROM own; SELECT n FROM made; SELECT count(*) FROM pg_roles WHERE rolname='maker'", "8\n9\n0")
	if raw, err := os.ReadFile(hba); err != nil || strings.Contains(string(raw), "maker") {
		t.Error("still in the access file", err)
	}
	l.must(CheckUser(l.ctx, d, reader, "read-password"))
	// Repeating it changes nothing, and the name is free again.
	l.must(RemoveUser(l.ctx, d, maker, l.ddl))
	l.healthy(d)
	l.add(d, "maker", site.UserRead, "new-password")
	l.refused(d, "maker", "new-password", "INSERT INTO made VALUES (1)", "CREATE TABLE more(n int)")
	l.must(RemoveUser(l.ctx, d, reader, l.ddl))
	if RemoveUser(l.ctx, d, site.DatabaseUser{Name: "shop_app", Role: site.UserRead}, l.ddl) == nil {
		t.Error("removed the application's login")
	}
	l.healthy(d)
}

func TestInterruptedUserRemoval(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("shop"))
	maker := l.add(d, "maker", site.UserMigration, "migration-password")
	for _, half := range []string{
		`ALTER ROLE maker NOLOGIN; ALTER ROLE "shop_owner" NOLOGIN`,
		`ALTER ROLE maker NOLOGIN; ALTER ROLE "shop_owner" NOLOGIN; ALTER ROLE "shop_owner" LOGIN PASSWORD 'half'`,
		`ALTER ROLE maker RESET ALL; ALTER ROLE maker NOLOGIN; DROP OWNED BY maker; DROP ROLE maker`,
	} {
		_, err := sql(l.ctx, d.Physical(), "postgres", "", half)
		l.must(err)
		l.must(RemoveUser(l.ctx, d, maker, l.ddl))
		l.healthy(d)
		l.refused(d, maker.Name, "migration-password", "SELECT 1")
		l.add(d, "maker", site.UserMigration, "migration-password")
	}
	// Adding stopped after the access file. A backup or a check still works.
	l.must(RemoveUser(l.ctx, d, maker, l.ddl))
	l.must(allowUser(l.ctx, d, "maker"))
	l.healthy(d)
	l.add(d, "maker", site.UserRead, "read-password")
	l.healthy(d)
}

func TestChangePassword(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("shop"))
	u := l.add(d, "reader", site.UserRead, "old-password")
	open := l.session(d, u.Name, "old-password")
	v, err := Verifier("new-password")
	l.must(err)
	l.must(SetUserPassword(l.ctx, d, u, v))
	l.refused(d, u.Name, "old-password", "SELECT 1")
	l.must(CheckUser(l.ctx, d, u, "new-password"))
	if l.sessions(u.Name) != "0" {
		t.Error("a connection with the old password stayed open")
	}
	end(open)
	if err = SetUserPassword(l.ctx, d, site.DatabaseUser{Name: "nobody", Role: site.UserRead}, v); err == nil {
		t.Error("changed a user that does not exist")
	}
	l.must(SetOwnerPassword(l.ctx, d, "new-owner-password"))
	l.refused(d, d.Role(true), l.ddl, "SELECT 1")
	l.must(Check(l.ctx, d, l.app, "new-owner-password"))
	l.must(InspectManaged(l.ctx, d, true))
}

// The second login acts as the application while its password changes.
func TestSecondLogin(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("shop"))
	second := l.add(d, "shop_app_2", site.UserSecond, "second-password")
	l.healthy(d)
	l.allowed(d, second.Name, "second-password", "INSERT INTO facts(n) VALUES (3); SELECT current_user, count(*) FROM facts", "shop_app|2")
	l.refused(d, second.Name, "second-password", "CREATE TABLE mine(n int)", "DROP TABLE facts", `SET ROLE "shop_owner"`)
	serving := l.session(d, second.Name, "second-password")
	l.must(SetApplicationPassword(l.ctx, d, "new-application-password"))
	// The running copy uses the second login. Nothing ends its connection.
	if l.sessions(second.Name) != "1" {
		t.Error("ended the second login's connection")
	}
	l.refused(d, d.Role(false), l.app, "SELECT 1")
	l.must(Check(l.ctx, d, "new-application-password", l.ddl))
	l.must(RemoveUser(l.ctx, d, second, l.ddl))
	end(serving)
	l.must(InspectManaged(l.ctx, d, true))
	l.refused(d, second.Name, "second-password", "SELECT 1")
}

func TestRetirementRemovesEveryUser(t *testing.T) {
	l := labUsers(t)
	d, other := l.database(named("shop")), l.database(named("store"))
	keep := l.add(other, "keeps", site.UserWrite, "keeps-password")
	names := map[string]string{"reader": site.UserRead, "writer": site.UserWrite, "maker": site.UserMigration}
	for name, role := range names {
		l.add(d, name, role, name+"-password")
	}
	open := l.session(d, "maker", "maker-password")
	l.must(Disable(l.ctx, d))
	end(open)
	// Repeating it is safe.
	l.must(Disable(l.ctx, d))
	for name := range names {
		l.refused(d, name, name+"-password", "SELECT 1")
	}
	if list, err := Users(l.ctx, d); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if _, err := InspectRetired(l.ctx, d); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		o, err := InspectRemoval(l.ctx, d)
		l.must(err)
		l.must(o.Apply(l.ctx, d))
	}
	l.must(ReloadAfterRemoval(l.ctx, d))
	l.healthy(other)
	l.must(CheckUser(l.ctx, other, keep, "keeps-password"))
}

// A user stays the same person's login only on this server. A copy of the
// data restores without the users and their rights.
func TestUsersAreNotInABackup(t *testing.T) {
	l := labUsers(t)
	d, copied := l.database(named("shop")), named("shop_copy")
	for name, role := range map[string]string{"reader": site.UserRead, "maker": site.UserMigration} {
		l.add(d, name, role, name+"-password")
	}
	f, err := os.CreateTemp(t.TempDir(), "")
	l.must(err)
	defer f.Close()
	var at time.Time
	l.must(DumpSnapshot(l.ctx, d, f, &at))
	l.must(f.Chmod(0o644))
	t.Cleanup(func() { l.clean(copied) })
	l.must(Restore(l.ctx, copied, f.Name(), l.app, l.ddl, database.Copy{}))
	l.healthy(copied)
	l.refused(copied, "reader", "reader-password", "SELECT 1")
	l.refused(copied, "maker", "maker-password", "SELECT 1")
	if list, err := Users(l.ctx, copied); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	l.healthy(d)
}

// Someone changed the rights in this database by hand. A user can still be
// removed, and the answer says so.
func TestRemovalDespiteOtherChanges(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("shop"))
	reader := l.add(d, "reader", site.UserRead, "read-password")
	maker := l.add(d, "maker", site.UserMigration, "migration-password")
	l.allowed(d, maker.Name, "migration-password", `GRANT CREATE ON SCHEMA public TO "shop_app"`, "")
	if InspectManaged(l.ctx, d, true) == nil {
		t.Fatal("the change was not noticed")
	}
	// Acting as the owner does not include passing that on.
	l.refused(d, maker.Name, "migration-password", `GRANT "shop_owner" TO reader`, `ALTER ROLE reader PASSWORD 'mine'`, `ALTER ROLE "shop_app" PASSWORD 'mine'`)
	for _, u := range []site.DatabaseUser{reader, maker} {
		l.must(RemoveUser(l.ctx, d, u, l.ddl))
	}
	l.refused(d, reader.Name, "read-password", "SELECT 1")
	l.refused(d, maker.Name, "migration-password", "SELECT 1")
	l.allowed(d, d.Role(true), l.ddl, `REVOKE CREATE ON SCHEMA public FROM "shop_app"`, "")
	l.healthy(d)
}
