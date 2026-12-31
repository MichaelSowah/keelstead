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
	rest, users := cutUsers(string(raw), d)
	block := retiredRules(rest, d)
	if !block && (ready || mentions(rest, d)) {
		return fail
	}
	query := fmt.Sprintf(`BEGIN READ ONLY;
 WITH roles AS (SELECT * FROM pg_roles WHERE rolname IN ('%[1]s','%[2]s')),
 added AS (SELECT oid,rolsuper,rolcreatedb,rolcreaterole,rolreplication,rolbypassrls,
   rolname=ANY('{%[6]s}'::name[]) AS known, substr(shobj_description(oid,'pg_authid'),%[7]d) AS kind
   FROM pg_roles WHERE starts_with(shobj_description(oid,'pg_authid'),'Keelstead %[5]s ')),
 db AS (SELECT * FROM pg_database WHERE datname='%[3]s'),
 -- What a login may be a member of: the role that it acts as.
 allowed AS (SELECT m.oid FROM pg_auth_members m, added a, roles r WHERE m.member=a.oid AND m.roleid=r.oid
   AND NOT m.admin_option AND NOT m.inherit_option AND r.rolname=CASE a.kind WHEN 'migration' THEN '%[2]s' WHEN 'second' THEN '%[8]s' END
  UNION ALL SELECT m.oid FROM pg_auth_members m, roles a, roles r WHERE %[9]t AND m.member=a.oid AND m.roleid=r.oid
   AND NOT m.admin_option AND NOT m.inherit_option AND a.rolname='%[1]s' AND r.rolname='%[2]s'),
 ours AS (SELECT oid FROM roles UNION ALL SELECT oid FROM added)
 SELECT CASE
 WHEN current_setting('hba_file')<>'%[4]s' OR EXISTS(SELECT FROM pg_hba_file_rules WHERE error IS NOT NULL) THEN 'invalid'
 WHEN EXISTS(SELECT FROM roles WHERE rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls
   OR shobj_description(oid,'pg_authid') IS DISTINCT FROM 'Keelstead %[5]s')
 OR EXISTS(SELECT FROM added WHERE rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls OR NOT known
   OR kind NOT IN ('read','write','migration','second'))
 OR EXISTS(SELECT FROM pg_auth_members WHERE oid NOT IN (SELECT oid FROM allowed)
   AND (member IN (SELECT oid FROM ours) OR roleid IN (SELECT oid FROM ours) OR grantor IN (SELECT oid FROM ours)))
 OR EXISTS(SELECT FROM pg_shdepend WHERE refclassid='pg_authid'::regclass AND refobjid IN (SELECT oid FROM ours)
   AND NOT EXISTS (SELECT FROM db WHERE dbid=db.oid OR dbid=0 AND classid='pg_database'::regclass AND objid=db.oid)) THEN 'invalid'
 WHEN NOT EXISTS(SELECT FROM db) AND NOT EXISTS(SELECT FROM roles WHERE rolcanlogin)
   AND ((SELECT count(*) FROM roles)=0 OR EXISTS(SELECT FROM roles WHERE rolname='%[1]s')) THEN
   CASE WHEN EXISTS(SELECT FROM roles) THEN 'roles' ELSE 'new' END
 WHEN (SELECT count(*) FROM roles)=2 AND (SELECT datdba FROM db)=(SELECT oid FROM roles WHERE rolname='%[2]s') THEN
   CASE WHEN NOT EXISTS(SELECT FROM roles WHERE rolcanlogin) AND (SELECT datacl IS NULL FROM db) THEN 'created'
   WHEN NOT EXISTS(SELECT FROM roles WHERE NOT rolcanlogin)
     AND NOT EXISTS(SELECT FROM db,aclexplode(datacl) WHERE grantee<>datdba AND
         (grantee<>(SELECT oid FROM roles WHERE rolname='%[1]s') AND grantee NOT IN (SELECT oid FROM added) OR privilege_type<>'CONNECT' OR is_grantable))
     AND EXISTS(SELECT FROM db,aclexplode(datacl) WHERE grantee=(SELECT oid FROM roles WHERE rolname='%[1]s') AND privilege_type='CONNECT') THEN 'ready'
   ELSE 'invalid' END
 ELSE 'invalid' END;
 ROLLBACK;`, d.Role(false), d.Role(true), d.Physical(), hba, d.ID, strings.Join(users, ","), len(userComment(d, ""))+1, d.Role(d.Owns), d.Owns)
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
 WITH added AS (SELECT oid, substr(shobj_description(oid,'pg_authid'),%[4]d) AS kind
  FROM pg_roles WHERE starts_with(shobj_description(oid,'pg_authid'),'Keelstead %[3]s '))
 SELECT NOT EXISTS(SELECT FROM pg_namespace n,aclexplode(nspacl) WHERE nspname='public'
  AND grantee<>nspowner AND (grantee<>'"%[1]s"'::regrole AND grantee NOT IN (SELECT oid FROM added WHERE kind IN ('read','write')) OR privilege_type<>'USAGE' OR is_grantable))
  AND NOT EXISTS(SELECT FROM pg_default_acl a,aclexplode(defaclacl) WHERE defaclrole='"%[2]s"'::regrole
   AND NOT (defaclnamespace=0 AND (grantee=defaclrole OR EXISTS(SELECT FROM added WHERE added.oid=grantee AND NOT is_grantable AND
     (kind IN ('read','write') AND (defaclobjtype='n' AND privilege_type='USAGE' OR defaclobjtype IN ('r','S') AND privilege_type='SELECT')
      OR kind='write' AND (defaclobjtype='r' AND privilege_type IN ('INSERT','UPDATE','DELETE') OR defaclobjtype='S' AND privilege_type='USAGE'))))) AND
   (defaclnamespace<>'public'::regnamespace OR grantee<>'"%[1]s"'::regrole OR is_grantable OR
    NOT (defaclobjtype='r' AND privilege_type IN ('SELECT','INSERT','UPDATE','DELETE') OR defaclobjtype='S' AND privilege_type IN ('SELECT','USAGE'))))
  AND has_schema_privilege('%[1]s','public','USAGE') AND NOT has_schema_privilege('%[1]s','public','CREATE')
  AND has_schema_privilege('%[2]s','public','CREATE');
 ROLLBACK;`, d.Role(false), d.Role(true), d.ID, len(userComment(d, ""))+1)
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
