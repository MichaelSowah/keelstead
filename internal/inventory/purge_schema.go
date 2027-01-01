// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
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
CREATE TABLE purge_audit(
 sequence INTEGER PRIMARY KEY, at_utc TEXT NOT NULL, actor_uid INTEGER NOT NULL CHECK(actor_uid>=0),
 server_id TEXT NOT NULL, inventory_id TEXT NOT NULL, operation_id TEXT NOT NULL,
 environment_id TEXT, phase TEXT NOT NULL CHECK(phase IN ('upgrade','intent','started','verified','blocked','completed','abandoned')),
 ordinal INTEGER, archive_id TEXT, waived INTEGER NOT NULL CHECK(waived IN (0,1)),
 reason TEXT NOT NULL CHECK(reason IN ('schema27','recorded','identity','storage','external','complete')),
 CHECK((phase='upgrade')=(environment_id IS NULL))
) STRICT;
PRAGMA user_version=27;`

// Fingerprints of the released schema and its additive successor. Include
// indexes, view bodies, trigger SQL, constraints and exact column order.
// Do not accept a database merely because user_version was set by hand.
const schema26Hash = "420b08d4f64bef2c2843fc3814437350f0d0cf856dd30fa3d0db9364e81c20bc"
const schema27Hash = "64a73d42fbd5cd527525fbb98b17dcd63295ba1a3f5f88b8fc037eef314c8e4e"
const schema28Hash = "bb715c9285a7e56b4397d7e8ef985e5f9d02c50ccde6cd3c18ccb2956ec89e0b"
const schema29Hash = "721247a3c39c1beb212e5205a42591c873888ca7fbfcc48c87f103d2a835f732"
const schema30Hash = "b50ebd96f104c95b05ecd41da92bf72e55d2a07d0126aec9917ee9ca71db04e3"
const schema31Hash = "adaf7c8f1cc7a418bac302000a2cdb92a0f8b9ccf331f99e770889df0dcf9044"
const schema32Hash = "41d3f73541a5a13ced975491819f15c8b5e0128db2946d9176374db705bf41be"
const schema33Hash = "b599ed2dcb14774cdc71bd2955636e5c04988847302ddb70e615aeff46ff99de"
const schema34Hash = "0f9eb1d4084fa079c7647d6a2c74fc894384fe640fa7bcdd36141bb77860a473"
const schema35Hash = "73f8df85d322832570aa8f559264855265babd2fc83cd0742f8b3aeccca708af"
const schema36Hash = "0fd74969793ba6a0d809cfbe2d2a2e69f2289e05287124186e7d042c25722772"
const schema37Hash = "3622088c300ed5fdd7579422d13b83e5eb60de996bd3cc8a28b41f2b10df290a"
const schema38Hash = "feaee9629019e89f134d00f144bb8af9ffe5054101c2aae1ab71f029bd90260d"
const schema39Hash = "11f105bff1e2c1e08d880090d2444b0c902a33f8fa5beaebe990b58f75024f45"
const schema40Hash = "411e9fa58f53e9be285dbe7da66a479226d816007fe8d5393206036fdeeee29f"

var layoutHashes = map[int]string{NodeSchemaVersion: schema26Hash, PurgeSchemaVersion: schema27Hash, FolderSchemaVersion: schema28Hash, SetupSchemaVersion: schema29Hash, DatabasesSchemaVersion: schema30Hash, ServingSchemaVersion: schema31Hash, RoutingSchemaVersion: schema32Hash, FilesSchemaVersion: schema33Hash, CISchemaVersion: schema34Hash, ProtectionSchemaVersion: schema35Hash, NodeFilesSchemaVersion: schema36Hash, StaticFilesSchemaVersion: schema37Hash, TypesSchemaVersion: schema38Hash, AppsSchemaVersion: schema39Hash, ServerSchemaVersion: schema40Hash}

func checkPurgeLayout(ctx context.Context, q inspect.Reader, v int) error {
	got, err := inspect.LayoutHash(ctx, q)
	if err != nil {
		return err
	}
	if v < NodeSchemaVersion || v > NewestVersion {
		return fmt.Errorf("expected schema 26 before upgrading to 27, found %d", v)
	}
	return checkLayoutHash(v, got)
}

// CheckRecoveryLayout accepts only the reviewed upgrade-boundary layouts.
func CheckRecoveryLayout(v int, got string) error {
	if v < NodeSchemaVersion || v > NewestVersion {
		return fmt.Errorf("unsupported inventory schema %d for recovery", v)
	}
	return checkLayoutHash(v, got)
}

func checkLayoutHash(v int, got string) error {
	want := layoutHashes[v]
	if want == "" || got != want {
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
	return s.upgradeAdditive(ctx, PurgeSchemaVersion, archive, nil)
}

var additiveSchemas = map[int]string{PurgeSchemaVersion: purgeSchema, FolderSchemaVersion: folderSchema, SetupSchemaVersion: setupSchema, DatabasesSchemaVersion: databasesSchema, ServingSchemaVersion: servingSchema, RoutingSchemaVersion: routingSchema, FilesSchemaVersion: filesSchema + fileRunsSchema, CISchemaVersion: ciKeysSchema, ProtectionSchemaVersion: protectionSchema, NodeFilesSchemaVersion: nodeFilesSchema, StaticFilesSchemaVersion: staticFilesSchema, TypesSchemaVersion: typesSchema, AppsSchemaVersion: appsSchema, ServerSchemaVersion: serverSchema}

// These opt-in upgrades add tables, then record the archive that can undo
// them. Each accepts exactly the schema before it. Schema 38 also replaces the
// table sites, which needs a connection of its own.
func (s *Store) upgradeAdditive(ctx context.Context, target int, archive string, checkpoint func(*sql.Tx, string) error) error {
	if additiveSchemas[target] == "" {
		return errors.New("unsupported inventory upgrade")
	}
	var err error
	if target == TypesSchemaVersion {
		// Both settings are for this connection, so look at the usual one first.
		var enforced bool
		if err = s.db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&enforced); err != nil {
			return err
		}
		if !enforced {
			return errors.New("foreign keys disabled")
		}
		err = rebuilding(ctx, s.db, func(conn *sql.Conn) error { return s.upgradeOn(ctx, conn, target, archive, false, checkpoint) })
	} else {
		err = s.upgradeOn(ctx, s.db, target, archive, true, checkpoint)
	}
	if err != nil {
		return err
	}
	return validateUpgrade(ctx, inspect.Queries(s.db), target)
}

func (s *Store) upgradeOn(ctx context.Context, db beginner, target int, archive string, enforced bool, checkpoint func(*sql.Tx, string) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var v int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	q := inspect.Queries(tx)
	if err = checkPurgeLayout(ctx, q, v); err != nil || v == target {
		return err
	}
	if v != target-1 {
		return fmt.Errorf("expected schema %d before upgrading to %d, found %d", target-1, target, v)
	}
	if !canonicalID(archive) {
		return errors.New("verified host archive ID required")
	}
	var safe bool
	if err = tx.QueryRow(`SELECT (SELECT foreign_keys FROM pragma_foreign_keys)=?1
 AND NOT EXISTS(SELECT 1 FROM jobs WHERE finished_at IS NULL)
 AND NOT EXISTS(SELECT 1 FROM request_journal WHERE state='started')`, enforced).Scan(&safe); err != nil {
		return err
	}
	if !safe {
		return errors.New("foreign keys disabled or unfinished inventory work")
	}
	if _, err = retirementSchema(ctx, q, v); err != nil {
		return err
	}
	if err = applySchema(ctx, tx, target); err != nil {
		return err
	}
	if checkpoint != nil {
		if err = checkpoint(tx, "schema"); err != nil {
			return err
		}
	}
	if err = recordUpgrade(tx, target, archive); err != nil {
		return err
	}
	if err = validateUpgrade(ctx, q, target); err != nil {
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
		return checkpoint(tx, "after commit")
	}
	return nil
}

func validateUpgrade(ctx context.Context, q inspect.Reader, target int) error {
	var v int
	if err := q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil || v != target {
		return fmt.Errorf("schema %d not installed", target)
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
		return fmt.Errorf("schema %d integrity check failed", target)
	}
	return nil
}
