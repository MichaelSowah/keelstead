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
	return accounts{Copy: database.Copy{Names: map[string]string{"shop_app": "copy_app", "shop_owner": "copy_owner"}}}
}

func refusedCopy(err error, object string) bool {
	var o *database.Obstacle
	return errors.As(err, &o) && o.Code == database.CopyNeedsAccount && o.Object == object
}

func TestCopyRules(t *testing.T) {
	const code = `--
-- Name: is_mine(integer); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.is_mine(n integer) RETURNS boolean
    LANGUAGE sql
    AS $$ SELECT public."Who"() = n $$;


--
-- Name: Who(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public."Who"() RETURNS integer
    LANGUAGE sql
    AS $$ SELECT id FROM people WHERE login = session_user $$;


--
-- Name: tenant(); Type: FUNCTION; Schema: public; Owner: -
--

CREATE FUNCTION public.tenant() RETURNS integer
    LANGUAGE sql
    AS $$ SELECT current_setting('app.tenant')::int -- of the user
 $$;
`
	for name, c := range map[string]struct{ in, out, refused string }{
		"everybody":    {in: "CREATE POLICY few ON public.facts USING ((n < 44));", out: "CREATE POLICY few ON public.facts USING ((n < 44));"},
		"one":          {in: "CREATE POLICY mine ON public.facts TO shop_app USING (true);", out: `CREATE POLICY mine ON public.facts TO "copy_app" USING (true);`},
		"several":      {in: "CREATE POLICY mine ON public.facts AS RESTRICTIVE FOR SELECT TO shop_app, shop_owner USING (true);", out: `CREATE POLICY mine ON public.facts AS RESTRICTIVE FOR SELECT TO "copy_app", "copy_owner" USING (true);`},
		"every server": {in: "CREATE POLICY mine ON public.facts TO postgres, pg_read_all_data USING (true);", out: `CREATE POLICY mine ON public.facts TO "postgres", "pg_read_all_data" USING (true);`},
		"insert":       {in: "CREATE POLICY mine ON public.facts FOR INSERT TO shop_app WITH CHECK (true);", out: `CREATE POLICY mine ON public.facts FOR INSERT TO "copy_app" WITH CHECK (true);`},
		"comment":      {in: "COMMENT ON POLICY his ON public.facts IS 'a;b';\nCOMMENT ON TABLE public.facts IS E'it''s \\'; TO shop_app';", out: "COMMENT ON POLICY his ON public.facts IS 'a;b';\nCOMMENT ON TABLE public.facts IS E'it''s \\'; TO shop_app';"},
		"text": {in: `CREATE POLICY "a; TO shop_app ""x" ON "Odd".facts TO shop_app USING (((v <> 'it''s; TO shop_app'::text) AND (v <> E'\\'';'::text))) WITH CHECK ((v <> ' TO shop_app'));`,
			out: `CREATE POLICY "a; TO shop_app ""x" ON "Odd".facts TO "copy_app" USING (((v <> 'it''s; TO shop_app'::text) AND (v <> E'\\'';'::text))) WITH CHECK ((v <> ' TO shop_app'));`},
		"only a value":  {in: "CREATE POLICY mine ON public.facts USING (((v = 'shop_app'::text) AND (\"user\" = 'user'::text) AND (user_id = 1)));", out: "CREATE POLICY mine ON public.facts USING (((v = 'shop_app'::text) AND (\"user\" = 'user'::text) AND (user_id = 1)));"},
		"setting":       {in: "CREATE POLICY mine ON public.facts USING ((n = public.tenant()));", out: "CREATE POLICY mine ON public.facts USING ((n = public.tenant()));"},
		"other account": {in: `CREATE POLICY his ON public.facts AS RESTRICTIVE TO shop_app, maker, "Other ""one" USING (true);`, refused: `policy his on public.facts (maker, Other "one)`},
		"who asks":      {in: "CREATE POLICY mine ON public.facts USING ((v = CURRENT_USER));", refused: "policy mine on public.facts (who is connected)"},
		"user":          {in: "CREATE POLICY mine ON public.facts USING ((v = USER));", refused: "policy mine on public.facts (who is connected)"},
		"role setting":  {in: "CREATE POLICY mine ON public.facts USING ((v = current_setting('role'::text)));", refused: "policy mine on public.facts (who is connected)"},
		"through code":  {in: "CREATE POLICY mine ON public.facts USING (public.is_mine(n));", refused: "policy mine on public.facts (who is connected)"},
	} {
		out, err := copyAccounts().rules(dumpHead+c.in+"\n\n\n--\n-- PostgreSQL database dump complete\n--\n\n\\unrestrict a;b'c\n\n", code)
		if c.refused != "" {
			if !refusedCopy(err, c.refused) {
				t.Errorf("%s: %v", name, err)
			}
		} else if err != nil || strings.Join(out, "\n") != c.out {
			t.Errorf("%s:\n%s\n%v", name, out, err)
		}
	}
	for name, in := range map[string]string{
		"cut":            "CREATE POLICY mine ON public.facts TO shop_app USING ('a",
		"no end":         "CREATE POLICY mine ON public.facts TO shop_app USING (true)",
		"something else": "DROP TABLE public.facts;",
		"command":        "CREATE POLICY mine ON public.facts USING (true) \\! id\n;",
		"unknown shape":  "CREATE POLICY mine FOR public.facts;",
	} {
		if out, err := copyAccounts().rules(dumpHead+in, ""); err == nil {
			t.Errorf("%s: accepted: %s", name, out)
		}
	}
	// A new server in place of the old one has the same accounts.
	a := accounts{Copy: database.Copy{Keep: true, Names: map[string]string{"shop_app": "shop_app", "maker": "maker"}}, here: map[string]bool{"by_hand": true}}
	if out, err := a.rules("CREATE POLICY p ON public.facts TO maker, by_hand USING ((v = CURRENT_USER));", ""); err != nil || out[0] != `CREATE POLICY p ON public.facts TO "maker", "by_hand" USING ((v = CURRENT_USER));` {
		t.Error(out, err)
	}
	if _, err := a.rules("CREATE POLICY p ON public.facts TO gone USING (true);", ""); !refusedCopy(err, "policy p on public.facts (gone)") {
		t.Error(err)
	}
}

func TestCopyCode(t *testing.T) {
	const at = "--\n-- Name: x; Type: X; Schema: public; Owner: -\n--\n\n"
	for in, want := range map[string]string{
		"CREATE FUNCTION public.f() RETURNS void\n    LANGUAGE sql\n    SET role TO 'shop_app'\n    AS $$SELECT$$;": "function public.f (shop_app)",
		"CREATE VIEW public.\"V\" AS\n SELECT (CURRENT_USER = 'shop_app'::name) AS mine;":                           "view public.V (shop_app)",
		"CREATE FUNCTION public.f() RETURNS name\n    LANGUAGE sql\n    AS $$SELECT current_user$$;":                "",
		"CREATE FUNCTION public.f() RETURNS void\n    LANGUAGE sql\n    SET role TO 'none'\n    AS $$SELECT$$;":     "",
		"CREATE FUNCTION public.f() RETURNS text\n    LANGUAGE sql\n    AS $$SELECT 'shop_app is not a login'$$;":   "",
	} {
		_, err := copyAccounts().rules("", at+in+"\n")
		if want == "" && err != nil || want != "" && !refusedCopy(err, want) {
			t.Errorf("%s\n%v", in, err)
		}
	}
}

func TestCopyRights(t *testing.T) {
	out, err := copyAccounts().rights(dumpHead + `GRANT USAGE ON SCHEMA extra TO shop_app;
SET SESSION AUTHORIZATION shop_app;
GRANT SELECT(a) ON TABLE public."x TO shop_app; y" TO shop_app WITH GRANT OPTION;
RESET SESSION AUTHORIZATION;
GRANT SELECT ON TABLE public.facts TO maker;
REVOKE ALL ON FUNCTION public.f() FROM PUBLIC;
ALTER DEFAULT PRIVILEGES FOR ROLE shop_owner IN SCHEMA public GRANT SELECT ON TABLES TO shop_app;
ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA public GRANT SELECT ON TABLES TO shop_app;
ALTER DEFAULT PRIVILEGES FOR ROLE shop_owner GRANT SELECT ON TABLES TO maker;
`)
	want := `GRANT USAGE ON SCHEMA extra TO "copy_app"
GRANT SELECT(a) ON TABLE public."x TO shop_app; y" TO "copy_app" WITH GRANT OPTION
REVOKE ALL ON FUNCTION public.f() FROM PUBLIC
ALTER DEFAULT PRIVILEGES FOR ROLE "copy_owner" IN SCHEMA public GRANT SELECT ON TABLES TO "copy_app"`
	if err != nil || strings.Join(out, "\n") != want {
		t.Errorf("%s\n%v", strings.Join(out, "\n"), err)
	}
	if out, err = copyAccounts().rights("GRANT shop_owner TO shop_app;"); err == nil {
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
3458; 0 0 ACL public FUNCTION f() shop_owner
2063; 826 16388 DEFAULT ACL public DEFAULT PRIVILEGES FOR SEQUENCES shop_owner
`
	p := splitArchive(list)
	if want := "3150; 3256 16401 POLICY public facts mine shop_owner\n3151; 3256 16402 POLICY my schema facts his shop_owner\n3310; 0 0 COMMENT public POLICY mine ON facts shop_owner\n"; p.rules != want {
		t.Errorf("rules:\n%s", p.rules)
	}
	if want := "3458; 0 0 ACL public FUNCTION f() shop_owner\n2063; 826 16388 DEFAULT ACL public DEFAULT PRIVILEGES FOR SEQUENCES shop_owner\n"; p.rights != want {
		t.Errorf("rights:\n%s", p.rights)
	}
	if want := "223; 1255 16411 FUNCTION public f() shop_owner\n222; 1259 16412 VIEW public v shop_owner\n"; p.code != want {
		t.Errorf("code:\n%s", p.code)
	}
	for _, line := range strings.SplitAfter(list, "\n") {
		if line != "" && strings.Contains(p.rest, line) == strings.Contains(p.rules, line) {
			t.Error("not in exactly one part:", line)
		}
	}
}
