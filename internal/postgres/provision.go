// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
)

// ProvisionManaged accepts only a new reservation or an exact prefix of
// provisioning. A name collision alone never allows a password reset.
func ProvisionManaged(ctx context.Context, d site.Database, app, ddl string) error {
	if err := InspectManaged(ctx, d, false); err != nil {
		return err
	}
	if err := Provision(ctx, d, app, ddl); err != nil {
		return err
	}
	return InspectManaged(ctx, d, true)
}

func InspectManaged(ctx context.Context, d site.Database, ready bool) error {
	if err := d.Validate(); err != nil {
		return err
	}
	fail := errors.New("cannot verify managed database ownership and grants")
	raw, err := inspect.Read(hba, 4<<20)
	if err != nil {
		return err
	}
	block := retiredRules(string(raw), d)
	if !block && (ready || strings.Contains(string(raw), d.ID) || strings.Contains(strings.ToLower(string(raw)), d.Physical())) {
		return fail
	}
	query := fmt.Sprintf(`BEGIN READ ONLY;
 WITH roles AS (SELECT * FROM pg_roles WHERE rolname IN ('%[1]s','%[2]s')),
 db AS (SELECT * FROM pg_database WHERE datname='%[3]s')
 SELECT CASE
 WHEN current_setting('hba_file')<>'%[4]s' OR EXISTS(SELECT FROM pg_hba_file_rules WHERE error IS NOT NULL) THEN 'invalid'
 WHEN EXISTS(SELECT FROM roles WHERE rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls
   OR shobj_description(oid,'pg_authid') IS DISTINCT FROM 'Keelstead %[5]s')
 OR EXISTS(SELECT FROM pg_auth_members WHERE member IN (SELECT oid FROM roles) OR roleid IN (SELECT oid FROM roles) OR grantor IN (SELECT oid FROM roles))
 OR EXISTS(SELECT FROM pg_shdepend WHERE refclassid='pg_authid'::regclass AND refobjid IN (SELECT oid FROM roles)
   AND NOT EXISTS (SELECT FROM db WHERE dbid=db.oid OR dbid=0 AND classid='pg_database'::regclass AND objid=db.oid)) THEN 'invalid'
 WHEN NOT EXISTS(SELECT FROM db) AND NOT EXISTS(SELECT FROM roles WHERE rolcanlogin)
   AND ((SELECT count(*) FROM roles)=0 OR EXISTS(SELECT FROM roles WHERE rolname='%[1]s')) THEN
   CASE WHEN EXISTS(SELECT FROM roles) THEN 'roles' ELSE 'new' END
 WHEN (SELECT count(*) FROM roles)=2 AND (SELECT datdba FROM db)=(SELECT oid FROM roles WHERE rolname='%[2]s') THEN
   CASE WHEN NOT EXISTS(SELECT FROM roles WHERE rolcanlogin) AND (SELECT datacl IS NULL FROM db) THEN 'created'
   WHEN NOT EXISTS(SELECT FROM roles WHERE NOT rolcanlogin)
     AND NOT EXISTS(SELECT FROM db,aclexplode(datacl) WHERE grantee<>datdba AND
         (grantee<>(SELECT oid FROM roles WHERE rolname='%[1]s') OR privilege_type<>'CONNECT' OR is_grantable))
     AND EXISTS(SELECT FROM db,aclexplode(datacl) WHERE grantee=(SELECT oid FROM roles WHERE rolname='%[1]s') AND privilege_type='CONNECT') THEN 'ready'
   ELSE 'invalid' END
 ELSE 'invalid' END;
 ROLLBACK;`, d.Role(false), d.Role(true), d.Physical(), hba, d.ID)
	state, err := sql(ctx, "postgres", "postgres", "", query)
	if err != nil || state == "invalid" || ready && state != "ready" || !block && state != "new" {
		return fail
	}
	switch state {
	case "new", "roles":
		return nil
	case "created", "ready":
	default:
		return fail
	}
	query = fmt.Sprintf(`BEGIN READ ONLY;
 SELECT NOT EXISTS(SELECT FROM pg_namespace n,aclexplode(nspacl) WHERE nspname='public'
  AND grantee<>nspowner AND (grantee<>'%[1]s'::regrole OR privilege_type<>'USAGE' OR is_grantable))
  AND NOT EXISTS(SELECT FROM pg_default_acl a,aclexplode(defaclacl) WHERE defaclrole='%[2]s'::regrole AND
   (defaclnamespace<>'public'::regnamespace OR grantee<>'%[1]s'::regrole OR is_grantable OR
    NOT (defaclobjtype='r' AND privilege_type IN ('SELECT','INSERT','UPDATE','DELETE') OR defaclobjtype='S' AND privilege_type IN ('SELECT','USAGE'))))
  AND has_schema_privilege('%[1]s','public','USAGE') AND NOT has_schema_privilege('%[1]s','public','CREATE')
  AND has_schema_privilege('%[2]s','public','CREATE');
 ROLLBACK;`, d.Role(false), d.Role(true))
	if state == "created" {
		// A bare CREATE DATABASE still has the template's PUBLIC USAGE.
		query = `BEGIN READ ONLY; SELECT NOT EXISTS(SELECT FROM pg_namespace,aclexplode(nspacl) WHERE nspname='public' AND grantee<>nspowner AND (grantee<>0 OR privilege_type<>'USAGE' OR is_grantable)) AND NOT EXISTS(SELECT FROM pg_default_acl); ROLLBACK;`
	}
	out, e := sql(ctx, d.Physical(), "postgres", "", query)
	if e != nil || out != "t" {
		return fail
	}
	return nil
}

// Empty reports that no table, view or sequence exists in a managed
// database. Only then can a first migration not touch anyone's data.
func Empty(ctx context.Context, d site.Database) (bool, error) {
	if err := d.Validate(); err != nil {
		return false, err
	}
	out, err := sql(ctx, d.Physical(), "postgres", "", `BEGIN READ ONLY; SELECT NOT EXISTS(SELECT FROM pg_catalog.pg_class c
 JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname NOT IN ('pg_catalog','information_schema','pg_toast')); ROLLBACK;`)
	if err != nil {
		return false, err
	}
	if out != "t" && out != "f" {
		return false, errors.New("cannot read the managed database")
	}
	return out == "t", nil
}
