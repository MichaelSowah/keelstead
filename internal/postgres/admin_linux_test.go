// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"os"
	"strings"
	"testing"
	"time"
)

// The owner of a database can add functions to it and choose where names are
// looked up. The administrator must never run one of them.
func TestAdministratorRunsNoForeignCode(t *testing.T) {
	ctx := postgresLab(t)
	d := named("trap")
	app, ddl := strings.Repeat("a", 64), strings.Repeat("d", 64)
	if err := ProvisionManaged(ctx, d, app, ddl); err != nil {
		t.Fatal(err)
	}
	const proof = "/tmp/ran-as-administrator"
	t.Cleanup(func() { os.Remove(proof) })
	_, err := sql(ctx, d.Physical(), d.Role(true), ddl, `CREATE FUNCTION public.has_schema_privilege(text,text,text) RETURNS boolean LANGUAGE plpgsql AS $$
BEGIN COPY (SELECT current_user) TO '`+proof+`'; RETURN pg_catalog.has_schema_privilege($1,$2,$3); END $$;
ALTER DATABASE "trap" SET search_path=public,pg_catalog;`)
	if err != nil {
		t.Fatal(err)
	}
	if err = InspectManaged(ctx, d, true); err != nil {
		t.Error(err)
	}
	// The backup's own session, and settings that would stop an administrator.
	_, err = sql(ctx, d.Physical(), d.Role(true), ddl, `CREATE FUNCTION public.to_char(timestamp,text) RETURNS text LANGUAGE plpgsql AS $$
BEGIN COPY (SELECT current_user) TO '`+proof+`'; RETURN pg_catalog.to_char($1,$2); END $$;
ALTER DATABASE "trap" SET default_transaction_read_only=on;
ALTER DATABASE "trap" SET statement_timeout=1;
ALTER DATABASE "trap" SET role="trap_owner";`)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var at time.Time
	if err = DumpSnapshot(ctx, d, f, &at); err != nil || at.IsZero() {
		t.Error(at, err)
	}
	if out, e := sql(ctx, d.Physical(), "postgres", "", "CREATE TABLE public.mine(); DROP TABLE public.mine; SELECT current_user, pg_sleep(0.05);"); e != nil || out != "postgres|" {
		t.Error(out, e)
	}
	if who, e := os.ReadFile(proof); e == nil {
		t.Fatalf("a function of the owner ran as %s", who)
	}
}
