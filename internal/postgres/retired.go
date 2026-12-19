// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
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

type RetiredDatabase struct {
	Database, App, DDL uint32
	Bytes              int64
}

// RetiredBlock returns only the exact managed rules present in the captured HBA.
func RetiredBlock(raw []byte, d site.Database) string {
	if d.Validate() != nil || !retiredRules(string(raw), d) {
		return ""
	}
	return rules(d)
}

func retiredRules(data string, d site.Database) bool {
	before, after, ok := strings.Cut("\n"+data, "\n"+rules(d))
	if !ok {
		return false
	}
	rest := before + "\n" + after
	return !strings.Contains(rest, d.ID) && !strings.Contains(strings.ToLower(rest), d.Physical())
}

// The generated identifiers contain only a fixed prefix and UUID hex.
// psql's ON_ERROR_STOP closes the connection (aborting the read transaction)
// if a statement fails before ROLLBACK.
func InspectRetired(ctx context.Context, d site.Database) (r RetiredDatabase, err error) {
	if err = d.Validate(); err != nil {
		return
	}
	raw, err := inspect.Read(hba, 4<<20)
	if err != nil || !retiredRules(string(raw), d) {
		return r, errors.New("missing, shared or edited PostgreSQL HBA block")
	}
	query := fmt.Sprintf(`BEGIN READ ONLY;
 SHOW transaction_read_only;
 SELECT d.oid, a.oid, b.oid, pg_database_size(d.oid)
 FROM pg_database d, pg_roles a, pg_roles b
 WHERE current_setting('transaction_read_only')='on'
 AND current_setting('hba_file')='%[1]s'
 AND d.datname='%[2]s' AND a.rolname='%[3]s' AND b.rolname='%[4]s' AND d.datdba=b.oid
 AND NOT EXISTS (SELECT FROM pg_roles WHERE oid IN (a.oid,b.oid)
  AND (rolcanlogin OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls
       OR shobj_description(oid,'pg_authid') IS DISTINCT FROM 'Keelstead %[5]s'))
 AND NOT EXISTS (SELECT FROM pg_auth_members WHERE roleid IN (a.oid,b.oid) OR member IN (a.oid,b.oid) OR grantor IN (a.oid,b.oid))
 AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE datid=d.oid OR usesysid IN (a.oid,b.oid))
 AND NOT EXISTS (SELECT FROM pg_prepared_xacts WHERE database=d.datname OR owner IN (a.rolname,b.rolname))
 AND NOT EXISTS (SELECT FROM pg_shdepend WHERE refclassid='pg_authid'::regclass
   AND refobjid IN (a.oid,b.oid) AND dbid<>d.oid
   AND NOT (dbid=0 AND classid='pg_database'::regclass AND objid=d.oid))
 AND NOT EXISTS (SELECT FROM aclexplode(d.datacl) WHERE grantee<>b.oid)
 AND NOT EXISTS (SELECT FROM pg_hba_file_rules WHERE error IS NOT NULL);
 ROLLBACK;`, hba, d.Physical(), d.Role(false), d.Role(true), d.ID)
	result, err := sql(ctx, "postgres", "postgres", "", query)
	if err != nil {
		return r, err
	}
	line, ok := strings.CutPrefix(result, "on\n")
	if !ok {
		return r, errors.New("cannot confirm retired PostgreSQL ownership, disabled roles, grants, HBA or idle sessions")
	}
	n, err := fmt.Sscanf(line, "%d|%d|%d|%d", &r.Database, &r.App, &r.DDL, &r.Bytes)
	if err != nil || n != 4 || r.Database == 0 || r.App == 0 || r.DDL == 0 || r.Bytes < 0 {
		return r, errors.New("invalid PostgreSQL inspection result")
	}
	return r, nil
}
