// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"strings"
)

const TypesSchemaVersion = 38

// NewestVersion is the last schema this build can read or write.
const NewestVersion = TypesSchemaVersion

// The rebuilt table sites also takes Python. SQLite cannot change its list of
// types in place.
//
// go_clients are the Go sites from files. Their database address and its names
// are written for the usual clients of Go. Every other Go site keeps what it
// always had. A Python site needs no row: none is older than this schema.
//
// package_groups are the extras and groups of its own packages that a Python
// site wants, for the next time that Keelstead installs them.
const typesSchema = `
CREATE TABLE go_clients(
 site_id TEXT PRIMARY KEY REFERENCES sites(id)
) STRICT;
CREATE TABLE package_groups(
 site_id TEXT PRIMARY KEY REFERENCES sites(id),
 names TEXT NOT NULL CHECK(json_valid(names) AND length(CAST(names AS BLOB)) BETWEEN 2 AND 4096)
) STRICT;
PRAGMA user_version=38;`

// sitesColumns is the definition of the table sites from schema 25 on.
func sitesColumns(version int) string {
	switch {
	case version == workerGroupVersion:
		return strings.Replace(nodeColumns, ",'node'", "", 1)
	case version >= TypesSchemaVersion:
		return strings.Replace(nodeColumns, ",'node'", ",'node','python'", 1)
	}
	return nodeColumns
}

// UpgradeTypesSchema runs under the same admission as schema 27.
func (s *Store) UpgradeTypesSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, TypesSchemaVersion, archive, nil)
}

type beginner interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

// applySchema runs the changes of one schema. Only 38 replaces a table, so its
// caller has to use rebuilding.
func applySchema(ctx context.Context, tx *sql.Tx, target int) error {
	if target == TypesSchemaVersion {
		if err := rebuildSites(tx, target); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, additiveSchemas[target])
	return err
}
