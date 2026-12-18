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

// Deliberately test-only until Node.js hosting. Keep the original column
// order, collation, defaults and rowids, including holes left by old rows.
const nodeRebuild = `CREATE TABLE sites_next (
 id TEXT PRIMARY KEY, server_id TEXT NOT NULL REFERENCES server(id),
 domain TEXT NOT NULL UNIQUE COLLATE NOCASE,
 health TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
, config INTEGER NOT NULL DEFAULT 0, type TEXT NOT NULL DEFAULT 'docker' CHECK(type IN ('php','go','docker','static','proxy','node')), port INTEGER CHECK(port BETWEEN 1 AND 65535), spa INTEGER NOT NULL DEFAULT 0 CHECK(spa IN (0,1))) STRICT;
INSERT INTO sites_next(rowid,id,server_id,domain,health,created_at,config,type,port,spa)
 SELECT rowid,id,server_id,domain,health,created_at,config,type,port,spa FROM sites;
DROP TABLE sites;
ALTER TABLE sites_next RENAME TO sites;`

func rebuildSites(tx *sql.Tx) error {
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
	if _, err := tx.Exec(nodeRebuild); err != nil {
		return err
	}
	for _, ddl := range definitions {
		if _, err := tx.Exec(ddl); err != nil {
			return err
		}
	}
	_, err = tx.Exec("PRAGMA user_version=26")
	return err
}

// Pin both connection-local pragmas across BEGIN and COMMIT/ROLLBACK.
// Legacy rename leaves existing views and child references to sites alone
// during the gap between dropping sites and renaming its replacement.
func prepareNodeSchema(ctx context.Context, db *sql.DB, beforeCommit func() error) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer func() {
		cleanup := context.WithoutCancel(ctx)
		_, reset := conn.ExecContext(cleanup, "PRAGMA legacy_alter_table=OFF; PRAGMA foreign_keys=ON")
		var enabled bool
		if reset == nil {
			reset = conn.QueryRowContext(cleanup, "PRAGMA foreign_keys").Scan(&enabled)
		}
		if reset != nil || !enabled {
			// Never return a connection with unverified enforcement to the pool.
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			err = errors.Join(err, reset, errors.New("failed to restore SQLite foreign keys"))
		}
	}()
	if _, err = conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF; PRAGMA legacy_alter_table=ON"); err != nil {
		return err
	}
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
	if v < 1 || v > workerGroupVersion {
		return fmt.Errorf("unexpected source schema %d", v)
	}
	if v < workerGroupVersion {
		if err = upgradeWorkerTables(tx, v); err != nil {
			return err
		}
	}
	if err = rebuildSites(tx); err != nil {
		return err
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
