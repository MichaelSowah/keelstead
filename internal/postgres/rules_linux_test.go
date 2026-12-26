// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"bytes"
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
	l.allowed(d, d.Role(true), l.ddl, `ALTER TABLE facts ADD v text; CREATE FUNCTION who() RETURNS name LANGUAGE sql AS 'SELECT session_user'; CREATE FUNCTION mine(v text) RETURNS bool LANGUAGE sql AS 'SELECT v = public.who()';
CREATE FUNCTION same(a text, b text) RETURNS bool LANGUAGE sql AS 'SELECT a = b'; CREATE OPERATOR === (FUNCTION=same, LEFTARG=text, RIGHTARG=text)`, "")
	for policy, want := range map[string]string{
		"AS RESTRICTIVE TO maker USING (n=42)":           "policy p on public.facts (maker)",
		"TO shop_app, maker USING (n=42)":                "policy p on public.facts (maker)",
		"USING (v = current_user)":                       "policy p on public.facts (who is connected)",
		"FOR INSERT WITH CHECK (public.mine(v))":         "policy p on public.facts (who is connected)",
		"USING (pg_has_role('shop_app','USAGE'))":        "policy p on public.facts (who is connected)",
		"USING (v === 'shop_app' AND n=42)":              "",
		"USING (v = current_setting('app.tenant',true))": "",
	} {
		// Also without row security in force, when a masked copy is allowed.
		l.allowed(d, d.Role(true), l.ddl, "DROP POLICY IF EXISTS p ON facts; CREATE POLICY p ON facts "+policy, "")
		to, c := l.to("copy")
		dump := l.dump(d)
		err := CheckRestore(l.ctx, to, dump, c)
		if want == "" {
			l.must(err)
			continue
		}
		if !refusedCopy(err, want) {
			t.Errorf("%s: %v", policy, err)
		}
		if err = Restore(l.ctx, to, dump, l.app, l.ddl, c); !refusedCopy(err, want) {
			t.Errorf("%s: %v", policy, err)
		}
		if out, err := sql(l.ctx, "postgres", "postgres", "", "SELECT count(*) FROM pg_roles WHERE rolname LIKE 'copy%'"); err != nil || out != "0" {
			t.Fatal("made something", out, err)
		}
	}
	l.allowed(d, d.Role(true), l.ddl, "DROP POLICY p ON facts; CREATE FUNCTION acts() RETURNS int LANGUAGE sql SET role = 'shop_owner' AS 'SELECT 1'", "")
	to, c := l.to("copy")
	if err := CheckRestore(l.ctx, to, l.dump(d), c); !refusedCopy(err, "function public.acts (shop_owner)") {
		t.Error(err)
	}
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
