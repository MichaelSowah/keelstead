// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"

	"github.com/keelstead/keelstead/internal/inspect"
)

const PurgeSchemaVersion = 27

// Historical IDs intentionally have no FK into removable payload. Local
// evidence is scoped to both server and inventory, including after Rebind.
const purgeSchema = `
CREATE TABLE purge_coverage(
 server_id TEXT NOT NULL, inventory_id TEXT NOT NULL, archive_id TEXT NOT NULL,
 environment_id TEXT NOT NULL, retirement_job TEXT NOT NULL,
 completed TEXT NOT NULL, key_version INTEGER NOT NULL CHECK(key_version>0),
 archive_size INTEGER NOT NULL CHECK(archive_size>0),
 archive_sha256 TEXT NOT NULL CHECK(length(archive_sha256)=64),
 coverage_sha256 TEXT NOT NULL CHECK(length(coverage_sha256)=64),
 fingerprint TEXT NOT NULL CHECK(length(fingerprint)=64),
 tag BLOB NOT NULL CHECK(length(tag)=32),
 PRIMARY KEY(inventory_id,archive_id,environment_id)
) STRICT;
CREATE TABLE purge_intents(
 id TEXT PRIMARY KEY, server_id TEXT NOT NULL, inventory_id TEXT NOT NULL,
 environment_id TEXT NOT NULL, retirement_job TEXT NOT NULL,
 plan_sha256 TEXT NOT NULL CHECK(length(plan_sha256)=64),
 archive_id TEXT, waived INTEGER NOT NULL CHECK(waived IN (0,1)),
 CHECK((archive_id IS NULL)=waived),
 FOREIGN KEY(inventory_id,archive_id,environment_id)
 REFERENCES purge_coverage(inventory_id,archive_id,environment_id),
 UNIQUE(inventory_id,environment_id), UNIQUE(inventory_id,plan_sha256)
) STRICT;
CREATE TABLE purge_resources(
 operation_id TEXT NOT NULL REFERENCES purge_intents(id),
 ordinal INTEGER NOT NULL CHECK(ordinal>=0),
 kind TEXT NOT NULL CHECK(kind IN ('uploads','static','database','role','hba','schedule','inventory')),
 identity_sha256 TEXT NOT NULL CHECK(length(identity_sha256)=64),
 state TEXT NOT NULL CHECK(state IN ('planned','started','verified')),
 PRIMARY KEY(operation_id,ordinal), UNIQUE(operation_id,kind,identity_sha256)
) STRICT;
CREATE TABLE purge_completions(
 operation_id TEXT PRIMARY KEY, server_id TEXT NOT NULL, inventory_id TEXT NOT NULL,
 environment_id TEXT NOT NULL, finished TEXT NOT NULL, resource_count INTEGER NOT NULL CHECK(resource_count>0),
 UNIQUE(inventory_id,environment_id)
) STRICT;
` + purgeAuditSchema + `
PRAGMA user_version=27;`

const purgeAuditSchema = `CREATE TABLE purge_audit(
 sequence INTEGER PRIMARY KEY, at_utc TEXT NOT NULL, actor_uid INTEGER NOT NULL CHECK(actor_uid>=0),
 server_id TEXT NOT NULL, inventory_id TEXT NOT NULL, operation_id TEXT NOT NULL,
 environment_id TEXT, phase TEXT NOT NULL CHECK(phase IN ('upgrade','intent','started','verified','blocked','completed','abandoned')),
 ordinal INTEGER, archive_id TEXT, waived INTEGER NOT NULL CHECK(waived IN (0,1)),
 reason TEXT NOT NULL CHECK(reason IN ('schema27','recorded','identity','storage','external','complete')),
 CHECK((phase='upgrade')=(environment_id IS NULL))
) STRICT;`

// Fingerprints of the released schema and its additive successor. Include
// indexes, view bodies, trigger SQL, constraints and exact column order.
// Do not accept a database merely because user_version was set by hand.
const schema26Hash = "420b08d4f64bef2c2843fc3814437350f0d0cf856dd30fa3d0db9364e81c20bc"
const schema27Hash = "64a73d42fbd5cd527525fbb98b17dcd63295ba1a3f5f88b8fc037eef314c8e4e"
const original27Hash = "5c3f06bb7ef235c4e9b791ff9fd7b3ab1736e7f7b5d169fd4d65033f6d009650"

func checkPurgeLayout(ctx context.Context, q inspect.Reader, v int) error {
	want := schema26Hash
	switch v {
	case NodeSchemaVersion:
	case PurgeSchemaVersion:
		want = schema27Hash
	default:
		return fmt.Errorf("expected schema 26 before upgrading to 27, found %d", v)
	}
	rows, err := q.QueryContext(ctx, `SELECT type,name,tbl_name,coalesce(sql,'') FROM sqlite_schema
 WHERE name NOT GLOB 'sqlite_stat*' ORDER BY type,name`)
	if err != nil {
		return err
	}
	defer rows.Close()
	h := sha256.New()
	for rows.Next() {
		var typ, name, table, ddl string
		if err = rows.Scan(&typ, &name, &table, &ddl); err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00", typ, name, table, ddl)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want && !(v == PurgeSchemaVersion && got == original27Hash) {
		return fmt.Errorf("unrecognized inventory schema %d layout (%s)", v, got)
	}
	return nil
}

func (s *Store) PurgeUpgradeState(ctx context.Context) (int, error) {
	v, err := s.schemaVersion()
	if err != nil {
		return 0, err
	}
	return v, checkPurgeLayout(ctx, inspect.Queries(s.db), v)
}

// The caller holds exclusive admission after rechecking the recovery set.
func (s *Store) UpgradePurgeSchema(ctx context.Context, archive string) error {
	return s.upgradePurge(ctx, archive, nil)
}

func (s *Store) upgradePurge(ctx context.Context, archive string, checkpoint func(*sql.Tx, string) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var v int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	q := inspect.Queries(tx)
	if err = checkPurgeLayout(ctx, q, v); err != nil || v == PurgeSchemaVersion {
		return err
	}
	if !canonicalID(archive) {
		return errors.New("verified host archive ID required")
	}
	var safe bool
	if err = tx.QueryRow(`SELECT (SELECT foreign_keys FROM pragma_foreign_keys)=1
 AND NOT EXISTS(SELECT 1 FROM jobs WHERE finished_at IS NULL)
 AND NOT EXISTS(SELECT 1 FROM request_journal WHERE state='started')`).Scan(&safe); err != nil {
		return err
	}
	if !safe {
		return errors.New("foreign keys disabled or unfinished inventory work")
	}
	if _, err = retirementSchema(ctx, q, v); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, purgeSchema); err != nil {
		return err
	}
	if checkpoint != nil {
		if err = checkpoint(tx, "schema"); err != nil {
			return err
		}
	}
	if err = recordUpgrade(tx, archive); err != nil {
		return err
	}
	if err = validatePurgeSchema(ctx, q); err != nil {
		return err
	}
	if checkpoint != nil {
		if err = checkpoint(tx, "before commit"); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if checkpoint != nil {
		if err = checkpoint(tx, "after commit"); err != nil {
			return err
		}
	}
	return validatePurgeSchema(ctx, inspect.Queries(s.db))
}

func validatePurgeSchema(ctx context.Context, q inspect.Reader) error {
	var v int
	if err := q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil || v != PurgeSchemaVersion {
		return errors.New("schema 27 not installed")
	}
	if err := checkPurgeLayout(ctx, q, v); err != nil {
		return err
	}
	if _, err := retirementSchema(ctx, q, v); err != nil {
		return err
	}
	var result string
	if err := q.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New("schema 27 integrity check failed")
	}
	return nil
}

// Only explicit abandonment can widen the original dev.3 audit CHECK.
// Both layouts have exact fingerprints. Copy sequence numbers verbatim
// in the same transaction as the new event, never on open or preview.
func allowAbandon(ctx context.Context, tx *sql.Tx) error {
	q := inspect.Queries(tx)
	if err := checkPurgeLayout(ctx, q, PurgeSchemaVersion); err != nil {
		return err
	}
	var supported bool
	if err := tx.QueryRowContext(ctx, "SELECT instr(sql,'abandoned')>0 FROM sqlite_schema WHERE name='purge_audit'").Scan(&supported); err != nil || supported {
		return err
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE purge_audit RENAME TO prior_purge_audit;
`+purgeAuditSchema+`
INSERT INTO purge_audit SELECT * FROM prior_purge_audit;
DROP TABLE prior_purge_audit;`); err != nil {
		return err
	}
	return checkPurgeLayout(ctx, q, PurgeSchemaVersion)
}
