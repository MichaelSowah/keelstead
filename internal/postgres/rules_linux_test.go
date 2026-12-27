// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/site"
)

const listRules = `SELECT polname, polpermissive, polcmd, (SELECT string_agg(rolname,',' ORDER BY rolname) FROM pg_roles WHERE oid=ANY(polroles)), obj_description(oid,'pg_policy') FROM pg_policy ORDER BY polname`

func (l usersLab) dump(d site.Database) string {
	l.Helper()
	f, err := os.Create(filepath.Join(l.TempDir(), "dump"))
	l.must(err)
	defer f.Close()
	l.must(Dump(l.ctx, d, f))
	return f.Name()
}

// to is a copy with accounts of its own.
func (l usersLab) to(name string) (site.Database, database.Copy) {
	d := named(name)
	l.Cleanup(func() { l.clean(d) })
	return d, database.Copy{Names: map[string]string{"shop_app": d.Role(false), "shop_owner": d.Role(true)}}
}

// alike compares what two applications may do.
func (l usersLab) alike(a, b site.Database, queries ...string) {
	l.Helper()
	for _, q := range queries {
		was, ok := l.as(a, a.Role(false), l.app, q)
		is, ok2 := l.as(b, b.Role(false), l.app, q)
		if was != is || ok != ok2 {
			l.Errorf("%s: original %q %v, copy %q %v", q, was, ok, is, ok2)
		}
	}
}

const limited = `INSERT INTO facts(n) VALUES (43),(44);
ALTER TABLE facts ENABLE ROW LEVEL SECURITY; ALTER TABLE facts FORCE ROW LEVEL SECURITY;
CREATE POLICY few ON facts USING (true);
CREATE POLICY "Never; ""it""" ON facts AS RESTRICTIVE TO shop_app USING (n<>43);
CREATE POLICY small ON facts AS RESTRICTIVE FOR SELECT TO shop_owner, shop_app USING (n<44); COMMENT ON POLICY small ON facts IS 'it''s; small';
CREATE POLICY admins ON facts TO postgres USING (true);
CREATE TABLE secret(n int); INSERT INTO secret VALUES (99); REVOKE ALL ON secret FROM shop_app;
CREATE TABLE part(a int, b int); INSERT INTO part VALUES (1,2); REVOKE ALL ON part FROM shop_app; GRANT SELECT(a) ON part TO shop_app;
CREATE TABLE fixed(a int); REVOKE INSERT,UPDATE,DELETE ON fixed FROM shop_app;
CREATE FUNCTION f() RETURNS int LANGUAGE sql SECURITY DEFINER AS 'SELECT n FROM public.secret'; REVOKE ALL ON FUNCTION f() FROM PUBLIC;
GRANT USAGE ON SCHEMA extra TO shop_app; GRANT SELECT ON extra.more TO shop_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE DELETE ON TABLES FROM shop_app`

var asApplication = []string{
	"SELECT n FROM facts ORDER BY n", "INSERT INTO facts(id,n) VALUES (9,43)", "UPDATE facts SET n=n RETURNING n", "SELECT n FROM secret", "SELECT a FROM part", "SELECT b FROM part",
	"SELECT * FROM fixed", "INSERT INTO fixed VALUES (1)", "SELECT f()", "SELECT n FROM extra.more", "DELETE FROM extra.more",
}

// The application of a copy sees what the original's sees, and no more. The
// rules are for the accounts of the copy, so neither needs the other.
func TestRestoreKeepsRulesOfACopy(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("shop"))
	l.allowed(d, d.Role(true), l.ddl, limited, "")
	l.allowed(d, d.Role(false), l.app, asApplication[0], "42")
	dump := l.dump(d)
	copied := func(name string) site.Database {
		t.Helper()
		to, c := l.to(name)
		l.must(CheckRestore(l.ctx, to, dump, c))
		l.must(Restore(l.ctx, to, dump, l.app, l.ddl, c))
		l.allowed(to, to.Role(true), l.ddl, listRules, `Never; "it"|f|*|`+name+"_app|\nadmins|t|*|postgres|\nfew|t|*||\nsmall|f|r|"+name+"_app,"+name+"_owner|it's; small")
		l.allowed(to, to.Role(false), l.app, asApplication[0], "42")
		l.healthy(to)
		return to
	}
	first := copied("beside")
	l.alike(d, first, asApplication...)
	l.allowed(first, first.Role(true), l.ddl, "SELECT n FROM facts ORDER BY n; CREATE TABLE later(n int)", "42\n43")
	l.refused(first, first.Role(false), l.app, "DELETE FROM later")
	l.allowed(first, first.Role(false), l.app, "SELECT n FROM later", "")
	// Without the copy, production has its accounts and rules as before.
	l.must(Remove(l.ctx, first))
	l.healthy(d)
	l.allowed(d, d.Role(false), l.app, asApplication[0], "42")
	second := copied("alone")
	l.must(Remove(l.ctx, d))
	l.healthy(second)
	l.allowed(second, second.Role(false), l.app, asApplication[0], "42")
	copied("elsewhere")
}

// A copy that could not have the same rules is refused while nothing exists.
func TestRestoreRefusesOtherRules(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("shop"))
	l.add(d, "maker", site.UserRead, "maker-password")
	l.allowed(d, d.Role(true), l.ddl, `ALTER TABLE facts ADD v text, ADD at timestamptz, ADD data jsonb, ADD id2 uuid, ADD "Odd name" int;
CREATE TYPE mood AS ENUM ('good');
CREATE FUNCTION plain(n int) RETURNS bool LANGUAGE sql AS 'SELECT n=42';
CREATE FUNCTION hidden(n int) RETURNS bool LANGUAGE sql AS $$ SELECT n=42 OR $x$
-- Name: x; Type: X; Schema: public; Owner: -
$x$ = session_user $$;
CREATE FUNCTION atomic(n int) RETURNS bool LANGUAGE sql BEGIN ATOMIC /* one; two */ SELECT n=42; -- three;
END`, "")
	refused := func(object string) {
		t.Helper()
		to, c := l.to("copy")
		dump := l.dump(d)
		if err := CheckRestore(l.ctx, to, dump, c); !refusedCopy(err, object) {
			t.Errorf("%s: %v", object, err)
		}
		if err := Restore(l.ctx, to, dump, l.app, l.ddl, c); !refusedCopy(err, object) {
			t.Errorf("%s: %v", object, err)
		}
		if out, err := sql(l.ctx, "postgres", "postgres", "", "SELECT count(*) FROM pg_roles WHERE rolname LIKE 'copy%'"); err != nil || out != "0" {
			t.Error("made something", out, err)
		}
		l.clean(to)
	}
	const why = "policy p on public.facts "
	for _, x := range [][2]string{
		{"AS RESTRICTIVE TO maker USING (n=42)", "(maker)"},
		{"TO shop_app, maker USING (n=42)", "(maker)"},
		{"USING (v = current_user)", "(CURRENT_USER)"},
		{`USING (v = "current_user"())`, "(current_user)"},
		{"USING (pg_has_role('shop_app','USAGE'))", "(pg_has_role)"},
		{"FOR INSERT WITH CHECK (public.plain(n))", "(public.plain)"},
		{"USING (public.hidden(n))", "(public.hidden)"},
		{"USING (EXISTS (SELECT FROM pg_stat_activity WHERE pid=pg_backend_pid() AND usename='shop_app'))", "(EXISTS)"},
		{"USING (v = (SELECT setting FROM pg_settings WHERE name='role'))", "(SELECT)"},
		{"USING (v = current_setting('role'))", "(current_setting)"},
		{"USING (v = current_setting(v))", "(current_setting)"},
		{"USING (v = current_setting('ro'||'le'))", "(current_setting)"},
		{"USING (v = 'good'::mood::text)", "(public.mood)"},
		{"USING (v = 1::oid::regrole::text)", "(oid)"},
		{"USING (CASE v WHEN 'a' THEN true ELSE false END)", "(CASE)"},
		{"USING (tableoid = 1)", "(tableoid)"},
		{`USING (v = 'a' COLLATE "C")`, "(COLLATE)"},
		{"USING (n = 42 AND (n < 50 OR v IS NULL) AND NOT n = ANY (ARRAY[1,2]) AND n BETWEEN 1 AND 9 AND n IN (1,2))", ""},
		{`USING ("Odd name" = 1 AND lower(v) LIKE 'a%' AND COALESCE(v,'x') <> 'it''s; \ "current_user"' AND v !~ '^b')`, ""},
		{"USING (at > now() - interval '1 day' AND at < CURRENT_TIMESTAMP AND id2 = 'a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11')", ""},
		{"USING (v = current_setting('app.tenant',true) AND n = NULLIF(current_setting('app.tenant_id',true),'')::int)", ""},
		{"FOR INSERT WITH CHECK ((data->>'tenant') = current_setting('request.jwt.tenant') AND n::numeric(10,2) > 1.5)", ""},
	} {
		// Also without row security in force, when a masked copy is allowed.
		l.allowed(d, d.Role(true), l.ddl, "DROP POLICY IF EXISTS p ON facts; CREATE POLICY p ON facts "+x[0], "")
		if x[1] != "" {
			refused(why + x[1])
			continue
		}
		to, c := l.to("copy")
		dump := l.dump(d)
		if err := CheckRestore(l.ctx, to, dump, c); err != nil {
			t.Error(x[0], err)
			continue
		}
		l.must(Restore(l.ctx, to, dump, l.app, l.ddl, c))
		const query = "SELECT polcmd, coalesce(pg_get_expr(polqual,polrelid),pg_get_expr(polwithcheck,polrelid)) FROM pg_policy"
		was, _ := l.as(d, d.Role(true), l.ddl, query)
		l.allowed(to, to.Role(true), l.ddl, query, was)
		l.clean(to)
	}
	// PostgreSQL does not show where it uses these.
	l.allowed(d, d.Role(true), l.ddl, `DROP POLICY p ON facts; CREATE TYPE odd AS (v text); ALTER TABLE facts ADD o odd;
CREATE FUNCTION yes(odd) RETURNS bool LANGUAGE sql AS $$SELECT length(session_user)=8$$; CREATE CAST (odd AS boolean) WITH FUNCTION yes AS IMPLICIT; CREATE POLICY p ON facts USING (o)`, "")
	refused(why + "(own casts or operators)")
	l.allowed(d, d.Role(true), l.ddl, `DROP POLICY p ON facts; DROP CAST (odd AS boolean); CREATE POLICY p ON facts USING (n=42);
CREATE FUNCTION same(a text, b text) RETURNS bool LANGUAGE sql AS 'SELECT a = b'; CREATE OPERATOR === (FUNCTION=same, LEFTARG=text, RIGHTARG=text)`, "")
	refused(why + "(own casts or operators)")
	l.allowed(d, d.Role(true), l.ddl, "DROP POLICY p ON facts; DROP OPERATOR === (text,text); CREATE FUNCTION acts() RETURNS int LANGUAGE sql SET role = 'shop_owner' AS 'SELECT 1'", "")
	refused("function public.acts (shop_owner)")
	l.healthy(d)
}

// A new server takes the place of the old one, with the same accounts.
func TestRestoreKeepsRulesOfAServer(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("shop"))
	maker := l.add(d, "maker", site.UserRead, "maker-password")
	l.allowed(d, d.Role(true), l.ddl, limited+`; CREATE POLICY his ON facts AS RESTRICTIVE TO maker USING (n>43); REVOKE ALL ON secret FROM maker; CREATE POLICY own ON extra.more USING (CURRENT_USER='shop_app')`, "")
	rules, _ := l.as(d, d.Role(true), l.ddl, listRules)
	var was []string
	for _, q := range asApplication {
		out, _ := l.as(d, d.Role(false), l.app, q)
		was = append(was, out)
	}
	dump := l.dump(d)
	c := database.Copy{Keep: true, Names: map[string]string{"shop_app": "shop_app", "shop_owner": "shop_owner"}}
	l.clean(d)
	if err := CheckRestore(l.ctx, d, dump, c); !refusedCopy(err, "policy his on public.facts (maker)") {
		t.Error(err)
	}
	c.Names["maker"] = "maker"
	c.Users = func() error { l.add(d, maker.Name, maker.Role, "maker-password"); return nil }
	l.must(CheckRestore(l.ctx, d, dump, c))
	l.must(Restore(l.ctx, d, dump, l.app, l.ddl, c))
	l.allowed(d, d.Role(true), l.ddl, listRules, rules)
	for i, q := range asApplication {
		if out, _ := l.as(d, d.Role(false), l.app, q); out != was[i] {
			t.Errorf("%s: %q, was %q", q, out, was[i])
		}
	}
	l.allowed(d, maker.Name, "maker-password", "SELECT n FROM facts", "44")
	l.refused(d, maker.Name, "maker-password", "SELECT n FROM secret")
	l.healthy(d)
	// Retiring removes the added users, also from the rules.
	l.must(Disable(l.ctx, d))
	dump = l.dump(d)
	l.clean(d)
	c = database.Copy{Keep: true, Retired: true, Names: map[string]string{"shop_app": "shop_app", "shop_owner": "shop_owner"}}
	l.must(CheckRestore(l.ctx, d, dump, c))
	l.must(Restore(l.ctx, d, dump, l.app, l.ddl, c))
	l.refused(d, d.Role(false), l.app, "SELECT 1")
}

// A backup can come from somewhere else. What it has for a rule runs in the
// database as the owner, and never reaches the commands of psql, which runs as
// the administrator of the server.
func TestRestoreOfATamperedRule(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("shop"))
	owned := filepath.Join(t.TempDir(), "owned")
	attack := `'a' /*'*/ \! touch ` + owned + ` #'`
	placeholder := "'" + strings.Repeat("x", len(attack)-2) + "'"
	l.allowed(d, d.Role(true), l.ddl, "ALTER TABLE facts ADD v text; CREATE POLICY p ON facts USING (v <> "+placeholder+")", "")
	path := l.dump(d)
	raw, err := os.ReadFile(path)
	l.must(err)
	if !bytes.Contains(raw, []byte(placeholder)) {
		t.Fatal("no place for the attack")
	}
	l.must(os.WriteFile(path, bytes.ReplaceAll(raw, []byte(placeholder), []byte(attack)), 0o600))
	to, c := l.to("copy")
	err = Restore(l.ctx, to, path, l.app, l.ddl, c)
	if _, e := os.Stat(owned); !os.IsNotExist(e) || err == nil {
		t.Fatal("ran a command", e, err)
	}
}

// Rights of accounts that are not from Keelstead come back on a new server,
// also with odd names, and one that is missing there refuses it.
func TestRestoreKeepsOtherRights(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("shop"))
	admin := func(db, query string) string {
		t.Helper()
		out, err := sql(l.ctx, db, "postgres", "", query)
		l.must(err)
		return out
	}
	const odd = `"by ""hand"""`
	admin("postgres", "CREATE ROLE "+odd+"; CREATE ROLE operator_x")
	t.Cleanup(func() {
		l.clean(d)
		sql(context.Background(), "postgres", "postgres", "", "DROP ROLE IF EXISTS "+odd+"; DROP ROLE IF EXISTS operator_x")
	})
	l.allowed(d, d.Role(true), l.ddl, "GRANT SELECT ON facts TO "+odd+", pg_monitor, operator_x, postgres; CREATE POLICY his ON facts TO "+odd+" USING (true); ALTER DEFAULT PRIVILEGES GRANT SELECT ON TABLES TO "+odd, "")
	l.allowed(d, d.Role(false), l.app, "ALTER DEFAULT PRIVILEGES REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC", "")
	admin(d.Physical(), "ALTER DEFAULT PRIVILEGES REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC")
	const rights = "SELECT x FROM (SELECT format('facts %s',a) x FROM pg_class, unnest(relacl) a WHERE relname='facts' UNION ALL SELECT format('%s %s %s %s',defaclrole::regrole,defaclnamespace,defaclobjtype,a) FROM pg_default_acl, unnest(defaclacl) a) q ORDER BY x COLLATE \"C\""
	was := admin(d.Physical(), rights)
	dump := l.dump(d)
	c := database.Copy{Keep: true, Names: map[string]string{"shop_app": "shop_app", "shop_owner": "shop_owner"}}
	l.clean(d)
	l.must(CheckRestore(l.ctx, d, dump, c))
	l.must(Restore(l.ctx, d, dump, l.app, l.ddl, c))
	if is := admin(d.Physical(), rights); is != was {
		t.Errorf("rights are\n%s\nwere\n%s", is, was)
	}
	l.clean(d)
	admin("postgres", "DROP ROLE operator_x")
	if err := CheckRestore(l.ctx, d, dump, c); !refusedCopy(err, "right GRANT SELECT ON TABLE public.facts (operator_x)") {
		t.Error(err)
	}
	// One that Keelstead leaves out itself is not missed.
	c.Names["operator_x"] = ""
	l.must(CheckRestore(l.ctx, d, dump, c))
	l.must(Restore(l.ctx, d, dump, l.app, l.ddl, c))
}

// A copy where a right could not be taken away is not used.
func TestRestoreStopsAtAnOpenRight(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("shop"))
	l.allowed(d, d.Role(true), l.ddl, "CREATE EXTENSION citext; CREATE TABLE people(email citext)", "")
	to, c := l.to("copy")
	l.must(Restore(l.ctx, to, l.dump(d), l.app, l.ddl, c))
	l.clean(to)
	_, err := sql(l.ctx, d.Physical(), "postgres", "", "REVOKE ALL ON FUNCTION public.citext_hash(public.citext) FROM PUBLIC")
	l.must(err)
	if err = Restore(l.ctx, to, l.dump(d), l.app, l.ddl, c); err == nil {
		out, _ := l.as(to, to.Role(false), l.app, "SELECT has_function_privilege('citext_hash(citext)','EXECUTE')")
		t.Error("a closed function is open in the copy:", out)
	}
}
