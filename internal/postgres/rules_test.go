// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"errors"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/database"
)

const dumpHead = "--\n-- PostgreSQL database dump\n--\n\n\\restrict a;b'c\n\nSET statement_timeout = 0;\nSELECT pg_catalog.set_config('search_path', '', false);\n\n--\n-- Name: facts it's; Type: POLICY; Schema: public; Owner: -\n--\n\n"

func copyAccounts() accounts {
	return accounts{Copy: database.Copy{Names: map[string]string{"shop_app": "copy_app", "shop_owner": "copy_owner"}}, here: map[string]bool{"postgres": true, "pg_read_all_data": true, "maker": true}}
}

func refusedCopy(err error, object string) bool {
	var o *database.Obstacle
	return errors.As(err, &o) && o.Object == object
}

func TestCopyRules(t *testing.T) {
	for name, c := range map[string]struct{ in, out, refused string }{
		"everybody":    {in: "CREATE POLICY few ON public.facts USING ((n < 44));", out: "CREATE POLICY few ON public.facts USING ((n < 44));"},
		"one":          {in: "CREATE POLICY mine ON public.facts TO shop_app USING (true);", out: `CREATE POLICY mine ON public.facts TO "copy_app" USING (true);`},
		"several":      {in: "CREATE POLICY mine ON public.facts AS RESTRICTIVE FOR SELECT TO shop_app, shop_owner USING (true);", out: `CREATE POLICY mine ON public.facts AS RESTRICTIVE FOR SELECT TO "copy_app", "copy_owner" USING (true);`},
		"every server": {in: "CREATE POLICY mine ON public.facts TO postgres, pg_read_all_data USING (true);", out: `CREATE POLICY mine ON public.facts TO "postgres", "pg_read_all_data" USING (true);`},
		"insert":       {in: "CREATE POLICY mine ON public.facts FOR INSERT TO shop_app WITH CHECK (true);", out: `CREATE POLICY mine ON public.facts FOR INSERT TO "copy_app" WITH CHECK (true);`},
		"comment":      {in: "COMMENT ON POLICY his ON public.facts IS 'a;b';\nCOMMENT ON POLICY his ON public.facts IS E'it''s \\'; TO shop_app';", out: "COMMENT ON POLICY his ON public.facts IS 'a;b';\nCOMMENT ON POLICY his ON public.facts IS E'it''s \\'; TO shop_app';"},
		"text": {in: `CREATE POLICY "a; TO shop_app ""x" ON "Odd".facts TO shop_app USING (((v <> 'it''s; TO shop_app'::text) AND (v <> E'\\'';'::text))) WITH CHECK ((v <> ' TO shop_app'));`,
			out: `CREATE POLICY "a; TO shop_app ""x" ON "Odd".facts TO "copy_app" USING (((v <> 'it''s; TO shop_app'::text) AND (v <> E'\\'';'::text))) WITH CHECK ((v <> ' TO shop_app'));`},
		"only a value":         {in: "CREATE POLICY mine ON public.facts USING (((v = 'shop_app'::text) AND (\"user\" = 'user'::text) AND (user_id = 1)));", out: "CREATE POLICY mine ON public.facts USING (((v = 'shop_app'::text) AND (\"user\" = 'user'::text) AND (user_id = 1)));"},
		"setting":              {in: "CREATE POLICY mine ON public.facts USING ((n = (NULLIF(current_setting('app.tenant'::text, true), ''::text))::integer));", out: "CREATE POLICY mine ON public.facts USING ((n = (NULLIF(current_setting('app.tenant'::text, true), ''::text))::integer));"},
		"small e":              {in: "CREATE POLICY mine ON public.facts USING ((v = e'\\'; DROP TABLE public.facts; --'));", out: "CREATE POLICY mine ON public.facts USING ((v = e'\\'; DROP TABLE public.facts; --'));"},
		"other account":        {in: `CREATE POLICY his ON public.facts AS RESTRICTIVE TO shop_app, maker, "Other ""one" USING (true);`, refused: `policy his on public.facts (maker, Other "one)`},
		"not here":             {in: "CREATE POLICY his ON public.facts TO pg_monitor USING (true);", refused: "policy his on public.facts (pg_monitor)"},
		"who asks":             {in: `CREATE POLICY mine ON public.facts USING ((v = CURRENT_USER));`, refused: "policy mine on public.facts (CURRENT_USER)"},
		"small letters":        {in: `CREATE POLICY mine ON public.facts USING ((v = current_user));`, refused: "policy mine on public.facts (current_user)"},
		"role setting":         {in: `CREATE POLICY mine ON public.facts USING ((v = current_setting('role'::text)));`, refused: "policy mine on public.facts (current_setting)"},
		"setting by name":      {in: `CREATE POLICY mine ON public.facts USING ((v = current_setting(v, true)));`, refused: "policy mine on public.facts (current_setting)"},
		"setting put together": {in: `CREATE POLICY mine ON public.facts USING ((v = current_setting(('app.'::text || v))));`, refused: "policy mine on public.facts (current_setting)"},
		"own function":         {in: `CREATE POLICY mine ON public.facts USING (public.is_mine(n));`, refused: "policy mine on public.facts (public.is_mine)"},
		"quoted function":      {in: `CREATE POLICY mine ON public.facts USING ("App"."is mine"(n));`, refused: "policy mine on public.facts (App.is mine)"},
		"other function":       {in: `CREATE POLICY mine ON public.facts USING ((v = quote_ident(v)));`, refused: "policy mine on public.facts (quote_ident)"},
		"own operator":         {in: `CREATE POLICY mine ON public.facts USING ((v OPERATOR(public.=) v));`, refused: "policy mine on public.facts (OPERATOR)"},
		"own type":             {in: `CREATE POLICY mine ON public.facts USING ((v = ('x'::public.mood)::text));`, refused: "policy mine on public.facts (public.mood)"},
		"other type":           {in: `CREATE POLICY mine ON public.facts USING ((v = ((n)::regrole)::text));`, refused: "policy mine on public.facts (regrole)"},
		"hidden operator":      {in: `CREATE POLICY mine ON public.facts USING (NULLIF(a, b));`, refused: "policy mine on public.facts (NULLIF)"},
		"distinct":             {in: `CREATE POLICY mine ON public.facts USING ((a IS DISTINCT FROM b));`, refused: "policy mine on public.facts (DISTINCT)"},
		"field":                {in: `CREATE POLICY mine ON public.facts USING (((o).name = 'x'::text));`, refused: "policy mine on public.facts (unknown sign)"},
		"query":                {in: `CREATE POLICY mine ON public.facts USING ((EXISTS ( SELECT 1 FROM public.people)));`, refused: "policy mine on public.facts (EXISTS)"},
		// PostgreSQL never writes these, but somebody could change a backup.
		"space":         {in: "CREATE POLICY mine ON public.facts USING (pg_has_role ('shop_app', 'USAGE'));", refused: "policy mine on public.facts (pg_has_role)"},
		"space setting": {in: "CREATE POLICY mine ON public.facts USING ((v = current_setting ('role')));", refused: "policy mine on public.facts (current_setting)"},
		"line break":    {in: "CREATE POLICY mine ON public.facts USING ((v = current_setting\n\t('role')));", refused: "policy mine on public.facts (current_setting)"},
		"quoted space":  {in: "CREATE POLICY mine ON public.facts USING ((v = \"current_user\" ()));", refused: "policy mine on public.facts (current_user)"},
		"small cast":    {in: "CREATE POLICY mine ON public.facts USING ((v = (cast (cast (1 as oid) as regrole))::text));", refused: "policy mine on public.facts (cast)"},
		"type before":   {in: "CREATE POLICY mine ON public.facts USING ((v = (regrole '10')::text));", refused: "policy mine on public.facts (regrole)"},
		"small case":    {in: "CREATE POLICY mine ON public.facts USING ((case when b then b end));", refused: "policy mine on public.facts (case)"},
		"escaped name":  {in: "CREATE POLICY mine ON public.facts USING ((v = u&\"current\\005fuser\"));", refused: "policy mine on public.facts (unknown sign)"},
	} {
		out, err := copyAccounts().rules(dumpHead+c.in+"\n\n\n--\n-- PostgreSQL database dump complete\n--\n\n\\unrestrict a;b'c\n\n", false)
		if c.refused != "" {
			if !refusedCopy(err, c.refused) {
				t.Errorf("%s: %v", name, err)
			}
		} else if err != nil || strings.Join(out, "\n") != c.out {
			t.Errorf("%s:\n%s\n%v", name, out, err)
		}
	}
	for name, in := range map[string]string{
		"cut":             "CREATE POLICY mine ON public.facts TO shop_app USING ('a",
		"no end":          "CREATE POLICY mine ON public.facts TO shop_app USING (true)",
		"something else":  "DROP TABLE public.facts;",
		"command":         "CREATE POLICY mine ON public.facts USING (true) \\! id\n;",
		"unknown shape":   "CREATE POLICY mine FOR public.facts;",
		"another comment": "COMMENT ON TABLE public.facts IS 'x';",
		"two in one":      "COMMENT ON POLICY mine ON public.facts IS 'x' /* ; */ || 'y';",
		"line comment":    "CREATE POLICY mine ON public.facts USING (true -- ;\n);",
	} {
		if out, err := copyAccounts().rules(dumpHead+in, false); err == nil {
			t.Errorf("%s: accepted: %s", name, out)
		}
	}
	// A new server in place of the old one has the same accounts.
	a := accounts{Copy: database.Copy{Keep: true, Names: map[string]string{"shop_app": "shop_app", "maker": "maker"}}, here: map[string]bool{"by_hand": true, `by "hand`: true}}
	if out, err := a.rules("CREATE POLICY p ON public.facts TO maker, by_hand, \"by \"\"hand\" USING ((v = CURRENT_USER));", true); err != nil || out[0] != `CREATE POLICY p ON public.facts TO "maker", "by_hand", "by ""hand" USING ((v = CURRENT_USER));` {
		t.Error(out, err)
	}
	if _, err := a.rules("CREATE POLICY p ON public.facts TO gone USING (true);", false); !refusedCopy(err, "policy p on public.facts (gone)") {
		t.Error(err)
	}
}

func TestCopyCode(t *testing.T) {
	const at = "--\n-- Name: x; Type: X; Schema: public; Owner: -\n--\n\n"
	for in, want := range map[string]string{
		"CREATE FUNCTION public.f() RETURNS void\n    LANGUAGE sql\n    SET role TO 'shop_app'\n    AS $$SELECT$$;": "function public.f (shop_app)",
		"CREATE VIEW public.\"V\" AS\n SELECT (CURRENT_USER = 'shop_app'::name) AS mine;":                           "view public.V (shop_app)",
		"CREATE FUNCTION public.g() RETURNS int\n    LANGUAGE sql\n    AS $_$SELECT ';' -- it's $1\n$_$;\n" + at + "CREATE FUNCTION public.f() RETURNS bool\n    LANGUAGE sql\n    AS $x$\n-- Name: x; Type: X; Schema: public; Owner: -\nSELECT session_user = 'shop_app'$x$;": "function public.f (shop_app)",
		"CREATE FUNCTION public.f() RETURNS bool\n    LANGUAGE sql\n    BEGIN ATOMIC\n SELECT 1;\n SELECT (SESSION_USER = 'shop_app'::name);\nEND;":                                                                                                                             "function public.f (shop_app)",
		"CREATE FUNCTION public.f() RETURNS name\n    LANGUAGE sql\n    AS $$SELECT current_user$$;":                                                                                                                                                                            "",
		"CREATE FUNCTION public.f() RETURNS void\n    LANGUAGE sql\n    SET role TO 'none'\n    AS $$SELECT$$;":                                                                                                                                                                 "",
		"CREATE FUNCTION public.f() RETURNS text\n    LANGUAGE sql\n    AS $$SELECT 'shop_app is not a login'$$;":                                                                                                                                                               "",
	} {
		err := copyAccounts().code(at + in + "\n")
		if want == "" && err != nil || want != "" && !refusedCopy(err, want) {
			t.Errorf("%s\n%v", in, err)
		}
	}
}

func TestCopyRights(t *testing.T) {
	const text = `GRANT USAGE ON SCHEMA extra TO shop_app;
SET SESSION AUTHORIZATION shop_app;
GRANT SELECT(a) ON TABLE public."x TO shop_app; y" TO shop_app WITH GRANT OPTION;
RESET SESSION AUTHORIZATION;
GRANT SELECT ON TABLE public.facts TO maker;
GRANT SELECT ON TABLE public.facts TO pg_read_all_data;
REVOKE ALL ON FUNCTION public.f() FROM PUBLIC;
ALTER DEFAULT PRIVILEGES FOR ROLE shop_owner IN SCHEMA public GRANT SELECT ON TABLES TO shop_app;
ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA public REVOKE ALL ON FUNCTIONS FROM PUBLIC;
ALTER DEFAULT PRIVILEGES FOR ROLE shop_owner GRANT SELECT ON TABLES TO maker;
`
	check := func(a accounts, want string) {
		t.Helper()
		now, later, err := a.rights(dumpHead + text)
		if got := strings.Join(now, "\n") + "\n\n" + strings.Join(later, "\n"); err != nil || got != want {
			t.Errorf("%s\n%v", got, err)
		}
	}
	const now = `GRANT USAGE ON SCHEMA extra TO "copy_app"
GRANT SELECT(a) ON TABLE public."x TO shop_app; y" TO "copy_app" WITH GRANT OPTION
`
	const rest = `GRANT SELECT ON TABLE public.facts TO "pg_read_all_data"
REVOKE ALL ON FUNCTION public.f() FROM PUBLIC

ALTER DEFAULT PRIVILEGES FOR ROLE "copy_owner" IN SCHEMA public GRANT SELECT ON TABLES TO "copy_app"
ALTER DEFAULT PRIVILEGES FOR ROLE "postgres" IN SCHEMA public REVOKE ALL ON FUNCTIONS FROM PUBLIC`
	check(copyAccounts(), now+rest)
	a := copyAccounts()
	a.Keep = true
	check(a, now+"GRANT SELECT ON TABLE public.facts TO \"maker\"\n"+rest+"\nALTER DEFAULT PRIVILEGES FOR ROLE \"copy_owner\" GRANT SELECT ON TABLES TO \"maker\"")
	// Somebody made the account, and it is not on the new server.
	delete(a.here, "maker")
	if _, _, err := a.rights(text); !refusedCopy(err, "right GRANT SELECT ON TABLE public.facts (maker)") {
		t.Error(err)
	}
	// Its removal had begun.
	a.Names["maker"] = ""
	check(a, now+rest)
	if out, _, err := copyAccounts().rights("GRANT shop_owner TO shop_app;"); err == nil {
		t.Error("accepted a membership", out)
	}
}

func TestSplitArchive(t *testing.T) {
	const list = `;
; Archive created at 2026-12-26 16:00:00 UTC
;     TOC Entries: 9
;
217; 1259 16390 TABLE public POLICY shop_owner
223; 1255 16411 FUNCTION public f() shop_owner
222; 1259 16412 VIEW public v shop_owner
3301; 0 16390 TABLE DATA public POLICY shop_owner
3150; 3256 16401 POLICY public facts mine shop_owner
3151; 3256 16402 POLICY my schema facts his shop_owner
3310; 0 0 COMMENT public POLICY mine ON facts shop_owner
3149; 0 16390 ROW SECURITY public facts shop_owner
3457; 0 0 ACL - SCHEMA public pg_database_owner
3459; 0 0 ACL - SCHEMA public x shop_owner
3460; 0 0 ACL public FUNCTION "a ACL - SCHEMA public b"() shop_owner
3458; 0 0 ACL public FUNCTION f() shop_owner
2063; 826 16388 DEFAULT ACL public DEFAULT PRIVILEGES FOR SEQUENCES shop_owner
`
	p := splitArchive(list)
	if want := "3150; 3256 16401 POLICY public facts mine shop_owner\n3151; 3256 16402 POLICY my schema facts his shop_owner\n3310; 0 0 COMMENT public POLICY mine ON facts shop_owner\n"; p.rules != want {
		t.Errorf("rules:\n%s", p.rules)
	}
	if want := "3459; 0 0 ACL - SCHEMA public x shop_owner\n3460; 0 0 ACL public FUNCTION \"a ACL - SCHEMA public b\"() shop_owner\n3458; 0 0 ACL public FUNCTION f() shop_owner\n2063; 826 16388 DEFAULT ACL public DEFAULT PRIVILEGES FOR SEQUENCES shop_owner\n"; p.rights != want {
		t.Errorf("rights:\n%s", p.rights)
	}
	if want := "223; 1255 16411 FUNCTION public f() shop_owner\n222; 1259 16412 VIEW public v shop_owner\n"; p.code != want {
		t.Errorf("code:\n%s", p.code)
	}
	if p.own || !splitArchive("3200; 2605 16450 CAST - CAST (public.odd AS boolean) shop_owner\n").own || !splitArchive("3200; 2617 16450 OPERATOR public === shop_owner\n").own {
		t.Error("own casts and operators")
	}
	for _, line := range strings.SplitAfter(list, "\n") {
		if line != "" && strings.Contains(p.rest, line) == strings.Contains(p.rules, line) {
			t.Error("not in exactly one part:", line)
		}
	}
}
