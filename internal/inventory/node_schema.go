// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
)

const NodeSchemaVersion = 26

var ErrNodeSchema = errors.New("Node.js requires inventory schema 26; run keelstead inventory upgrade --to=26 first")

// Keep the original column
// order, collation, defaults and rowids, including holes left by old rows.
const nodeColumns = `(
 id TEXT PRIMARY KEY, server_id TEXT NOT NULL REFERENCES server(id),
 domain TEXT NOT NULL UNIQUE COLLATE NOCASE,
 health TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
, config INTEGER NOT NULL DEFAULT 0, type TEXT NOT NULL DEFAULT 'docker' CHECK(type IN ('php','go','docker','static','proxy','node')), port INTEGER CHECK(port BETWEEN 1 AND 65535), spa INTEGER NOT NULL DEFAULT 0 CHECK(spa IN (0,1))) STRICT`

// siteRows moves every row to a table with the definition of another schema.
const siteRows = `INSERT INTO sites_next(rowid,id,server_id,domain,health,created_at,config,type,port,spa)
 SELECT rowid,id,server_id,domain,health,created_at,config,type,port,spa FROM sites;
DROP TABLE sites;
ALTER TABLE sites_next RENAME TO sites;`

// rebuildSites replaces the table sites by that of a schema, inside rebuilding.
func rebuildSites(tx *sql.Tx, version int) error {
	// SQLite removes the table's own indexes and triggers on DROP.
	// Unique constraints recreate their implicit indexes automatically.
	rows, err := tx.Query(`SELECT sql FROM sqlite_schema WHERE tbl_name='sites'
 AND type IN ('index','trigger') AND sql IS NOT NULL ORDER BY rowid`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var definitions []string
	for rows.Next() {
		var ddl string
		if err := rows.Scan(&ddl); err != nil {
			return err
		}
		definitions = append(definitions, ddl)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := tx.Exec("CREATE TABLE sites_next " + sitesColumns(version) + ";\n" + siteRows); err != nil {
		return err
	}
	for _, ddl := range definitions {
		if _, err := tx.Exec(ddl); err != nil {
			return err
		}
	}
	return nil
}

// Check the stored definition rather than trusting user_version alone.
// SQLite quotes the name of the replacement table during ALTER ... RENAME.
func checkNodeLayout(q interface{ QueryRow(string, ...any) *sql.Row }, version int) error {
	var ddl string
	if err := q.QueryRow("SELECT sql FROM sqlite_schema WHERE type='table' AND name='sites'").Scan(&ddl); err != nil {
		return fmt.Errorf("inventory schema %d: reading sites definition: %w", version, err)
	}
	want := `CREATE TABLE "sites" ` + sitesColumns(version)
	if version == workerGroupVersion {
		want = "CREATE TABLE sites " + sitesColumns(version)
	}
	if ddl != want {
		return fmt.Errorf("inventory schema %d does not match sites definition", version)
	}
	var n int
	if err := q.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE
  (type='table' AND name IN ('worker_groups','worker_replicas','schedulers','suspended_processes','request_journal')) OR
  (type='view' AND name IN ('processes','scheduler_owners'))`).Scan(&n); err != nil {
		return err
	}
	if n != 7 {
		return fmt.Errorf("inventory schema %d is missing worker or request definitions", version)
	}
	return nil
}

// NodeUpgradeState checks prerequisites without writing or upgrading older hosts.
func (s *Store) NodeUpgradeState() (int, error) {
	v, err := s.schemaVersion()
	if err != nil {
		return 0, err
	}
	if v < workerGroupVersion {
		return 0, fmt.Errorf("inventory schema %d: run keelstead site worker --upgrade to reach schema 25 first", v)
	}
	return v, checkNodeLayout(s.db, v)
}

// UpgradeNodeSchema requires exclusive host admission and a confirmed backup.
// No worker migration or site registration is part of this transaction.
func (s *Store) UpgradeNodeSchema(ctx context.Context) error {
	return prepareNodeSchema(ctx, s.db, nil)
}

// rebuilding pins both connection-local pragmas across BEGIN and
// COMMIT/ROLLBACK. Legacy rename leaves existing views and child references to
// sites alone during the gap between dropping sites and renaming its replacement.
// The caller itself checks the foreign keys before it commits.
func rebuilding(ctx context.Context, db *sql.DB, change func(*sql.Conn) error) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer func() {
		cleanup := context.WithoutCancel(ctx)
		_, reset := conn.ExecContext(cleanup, "PRAGMA legacy_alter_table=OFF; PRAGMA foreign_keys=ON")
		var enabled, legacy bool
		if reset == nil {
			reset = conn.QueryRowContext(cleanup, "PRAGMA foreign_keys").Scan(&enabled)
		}
		if reset == nil {
			reset = conn.QueryRowContext(cleanup, "PRAGMA legacy_alter_table").Scan(&legacy)
		}
		if reset != nil || !enabled || legacy {
			// Never return a connection with unverified enforcement to the pool.
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			err = errors.Join(err, reset, errors.New("failed to restore SQLite connection settings"))
		}
	}()
	if _, err = conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF; PRAGMA legacy_alter_table=ON"); err != nil {
		return err
	}
	return change(conn)
}

func prepareNodeSchema(ctx context.Context, db *sql.DB, beforeCommit func() error) error {
	return rebuilding(ctx, db, func(conn *sql.Conn) error { return nodeSchema(ctx, conn, beforeCommit) })
}

func nodeSchema(ctx context.Context, conn *sql.Conn, beforeCommit func() error) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var enabled bool
	if err = tx.QueryRow("PRAGMA foreign_keys").Scan(&enabled); err != nil {
		return err
	}
	if enabled {
		return errors.New("foreign keys still enabled during table rebuild")
	}
	var v int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v != workerGroupVersion && v != NodeSchemaVersion {
		return fmt.Errorf("unexpected source schema %d: expected schema 25", v)
	}
	if err = checkNodeLayout(tx, v); err != nil || v == NodeSchemaVersion {
		return err
	}
	var busy bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs WHERE finished_at IS NULL)
 OR EXISTS(SELECT 1 FROM request_journal WHERE state='started')`).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return errors.New("unfinished inventory work: inspect jobs and reconcile before upgrading")
	}
	if err = rebuildSites(tx, NodeSchemaVersion); err != nil {
		return err
	}
	if _, err = tx.Exec("PRAGMA user_version=26"); err != nil {
		return err
	}
	if err = checkNodeLayout(tx, NodeSchemaVersion); err != nil {
		return err
	}
	var integrity string
	if err = tx.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil {
		return err
	}
	if integrity != "ok" {
		return errors.New("inventory integrity_check failed")
	}
	var violations int
	if err = tx.QueryRow("SELECT count(*) FROM pragma_foreign_key_check").Scan(&violations); err != nil {
		return err
	}
	if violations != 0 {
		return fmt.Errorf("foreign_key_check found %d violations", violations)
	}
	if beforeCommit != nil {
		if err = beforeCommit(); err != nil {
			return err
		}
	}
	return tx.Commit()
}
