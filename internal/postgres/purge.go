// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
)

// A valid partial state is a strict suffix of database, both roles, HBA.
// The caller must also match the original OIDs and journal ordinals.
type RetiredObjects struct {
	Database, App, DDL uint32
	Block              string
}

func InspectRemoval(ctx context.Context, d site.Database) (out RetiredObjects, err error) {
	if err = d.Validate(); err != nil {
		return
	}
	raw, err := inspect.Read(hba, 4<<20)
	if err != nil {
		return out, err
	}
	if retiredRules(string(raw), d) {
		// Other sites legitimately replace the shared file by rename.
		// retiredRules requires exactly one intact, exclusive block.
		out.Block = fmt.Sprintf("%x", sha256.Sum256([]byte(rules(d))))
	} else if mentions(string(raw), d) {
		return out, errors.New("unrecognized retired HBA block")
	}
	q := fmt.Sprintf(`BEGIN READ ONLY;
 SELECT coalesce((SELECT oid FROM pg_database WHERE datname='%[1]s'),0),
 coalesce((SELECT oid FROM pg_roles WHERE rolname='%[2]s'),0),
 coalesce((SELECT oid FROM pg_roles WHERE rolname='%[3]s'),0)
 WHERE current_setting('hba_file')='%[4]s'
 AND NOT EXISTS(SELECT FROM pg_roles WHERE starts_with(shobj_description(oid,'pg_authid'),'Keelstead %[5]s') AND rolname NOT IN ('%[2]s','%[3]s'))
 AND NOT EXISTS(SELECT FROM pg_hba_file_rules WHERE error IS NOT NULL);
 ROLLBACK;`, d.Physical(), d.Role(false), d.Role(true), hba, d.ID)
	value, err := sql(ctx, "postgres", "postgres", "", q)
	if err != nil {
		return out, err
	}
	bad := errors.New("inconsistent retired database, roles or HBA")
	if n, e := fmt.Sscanf(value, "%d|%d|%d", &out.Database, &out.App, &out.DDL); e != nil || n != 3 {
		return out, bad
	}
	if out.Database != 0 {
		meta, e := InspectRetired(ctx, d)
		if e != nil {
			return out, e
		}
		if meta.Database != out.Database || meta.App != out.App || meta.DDL != out.DDL {
			return out, bad
		}
	} else if out.App != 0 || out.DDL != 0 {
		if out.App == 0 || out.DDL == 0 || out.Block == "" {
			return out, bad
		}
		check, e := sql(ctx, "postgres", "postgres", "", "BEGIN READ ONLY; SELECT "+out.rolePredicate(d)+"; ROLLBACK;")
		if e != nil || check != "t" {
			return out, errors.New("unexpected remaining role permissions or dependencies")
		}
	}
	return out, nil
}
func (o RetiredObjects) rolePredicate(d site.Database) string {
	return fmt.Sprintf(`(SELECT count(*)=2 FROM pg_roles WHERE
 ((oid=%[1]d AND rolname='%[3]s') OR (oid=%[2]d AND rolname='%[4]s'))
 AND shobj_description(oid,'pg_authid')='Keelstead %[5]s'
 AND NOT (rolcanlogin OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls))
 AND NOT EXISTS(SELECT FROM pg_database WHERE datname='%[6]s')
 AND NOT EXISTS(SELECT FROM pg_auth_members WHERE roleid IN (%[1]d,%[2]d) OR member IN (%[1]d,%[2]d) OR grantor IN (%[1]d,%[2]d))
 AND NOT EXISTS(SELECT FROM pg_stat_activity WHERE usesysid IN (%[1]d,%[2]d))
 AND NOT EXISTS(SELECT FROM pg_shdepend WHERE refclassid='pg_authid'::regclass AND refobjid IN (%[1]d,%[2]d))`, o.App, o.DDL, d.Role(false), d.Role(true), d.ID, d.Physical())
}

// Never force connections closed or cascade to dependent objects.
func (o RetiredObjects) Apply(ctx context.Context, d site.Database) error {
	current, err := InspectRemoval(ctx, d)
	if err != nil {
		return err
	}
	if current != o {
		return errors.New("PostgreSQL identity changed")
	}
	want := o
	switch {
	case o.Database != 0:
		// DROP DATABASE must run outside a transaction. Recheck the OID
		// in the same psql session immediately before the standalone command.
		_, err = sql(ctx, "postgres", "postgres", "", fmt.Sprintf(`SELECT 1 / count(*) FROM pg_database WHERE oid=%d AND datname='%s' AND datdba=%d;
DROP DATABASE %s;`, o.Database, d.Physical(), o.DDL, quoted(d.Physical())))
		want.Database = 0
	case o.App != 0:
		_, err = sql(ctx, "postgres", "postgres", "", fmt.Sprintf(`BEGIN;
 DO $$ BEGIN IF NOT (%s) THEN RAISE EXCEPTION 'role ownership changed'; END IF; END $$;
 DROP ROLE %s, %s;
 COMMIT;`, o.rolePredicate(d), quoted(d.Role(false)), quoted(d.Role(true))))
		want.App, want.DDL = 0, 0
	case o.Block != "":
		raw, e := inspect.Read(hba, 4<<20)
		if e != nil || !retiredRules(string(raw), d) {
			return errors.New("HBA changed")
		}
		before, after, _ := strings.Cut("\n"+string(raw), "\n"+rules(d))
		next := strings.TrimPrefix(before+"\n"+after, "\n")
		if err = replaceHBA(raw, []byte(next)); err != nil {
			return err
		}
		dir, e := os.Open(filepath.Dir(hba))
		if e != nil {
			return e
		}
		defer dir.Close()
		err = dir.Sync()
		want.Block = ""
	default:
		return errors.New("no bound database resource")
	}
	if err != nil {
		return err
	}
	got, err := InspectRemoval(ctx, d)
	if err != nil {
		return err
	}
	if got != want {
		return errors.New("PostgreSQL postcondition failed")
	}
	return nil
}

func ReloadAfterRemoval(ctx context.Context, d site.Database) error {
	if got, e := InspectRemoval(ctx, d); e != nil || got != (RetiredObjects{}) {
		return errors.New("unexpected database, roles or HBA before reload")
	}
	prev, err := sql(ctx, "postgres", "postgres", "", "SELECT pg_conf_load_time()::text;")
	if err != nil || prev == "" {
		return errors.New("cannot reload PostgreSQL")
	}
	if ok, e := sql(ctx, "postgres", "postgres", "", "SELECT pg_reload_conf();"); e != nil || ok != "t" {
		return errors.New("cannot signal PostgreSQL reload")
	}
	wait, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	for {
		select {
		case <-wait.Done():
			return errors.New("PostgreSQL reload not verified")
		case <-time.After(50 * time.Millisecond):
			v, e := sql(wait, "postgres", "postgres", "", "SELECT pg_conf_load_time()::text WHERE NOT EXISTS(SELECT FROM pg_hba_file_rules WHERE error IS NOT NULL);")
			if e == nil && v != "" && v != prev {
				return nil
			}
		}
	}
}

// Remove deletes one database with its logins and access rules. It ends open
// connections first, and continues a removal that stopped after any step.
func Remove(ctx context.Context, d site.Database) error {
	if err := d.Validate(); err != nil {
		return err
	}
	left, err := sql(ctx, "postgres", "postgres", "", "SELECT count(*) FROM pg_database WHERE datname='"+d.Physical()+"';")
	if err != nil {
		return err
	}
	if left != "0" {
		if err = Disable(ctx, d); err != nil {
			return err
		}
	}
	for {
		o, err := settledRemoval(ctx, d)
		if err != nil {
			return err
		}
		if o == (RetiredObjects{}) {
			return ReloadAfterRemoval(ctx, d)
		}
		if err = o.Apply(ctx, d); err != nil {
			return err
		}
	}
}

// PostgreSQL's own cleanup can be connected to the database for a moment.
func settledRemoval(ctx context.Context, d site.Database) (o RetiredObjects, err error) {
	for range 20 {
		if o, err = InspectRemoval(ctx, d); err == nil {
			return o, nil
		}
		select {
		case <-ctx.Done():
			return o, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return o, err
}
