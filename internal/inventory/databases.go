// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import "context"

const DatabasesSchemaVersion = 30

// NewestVersion is the last schema this build can read or write.
const NewestVersion = DatabasesSchemaVersion

// The first database of a site stays in databases, which migrations refer to.
// A database without a row in database_names keeps the names made from its ID.
// A name stays taken until its site is removed for good. A password is never
// here, and a visible value is known by the exact revision that saved it.
const databasesSchema = `
CREATE TABLE further_databases(
 id TEXT PRIMARY KEY REFERENCES jobs(id),
 site_id TEXT NOT NULL REFERENCES sites(id),
 name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 31),
 config INTEGER NOT NULL,
 removal TEXT UNIQUE REFERENCES jobs(id),
 UNIQUE(site_id,name)
) STRICT;
CREATE TABLE database_names(
 database_id TEXT PRIMARY KEY REFERENCES jobs(id),
 site_id TEXT NOT NULL REFERENCES sites(id),
 engine TEXT NOT NULL CHECK(engine IN ('postgresql','mysql')),
 name TEXT UNIQUE NOT NULL CHECK(length(name) BETWEEN 1 AND 63)
) STRICT;
CREATE TABLE database_accounts(
 name TEXT PRIMARY KEY CHECK(length(name) BETWEEN 1 AND 63),
 database_id TEXT NOT NULL REFERENCES jobs(id),
 site_id TEXT NOT NULL REFERENCES sites(id),
 job_id TEXT NOT NULL REFERENCES jobs(id),
 role TEXT NOT NULL CHECK(role IN ('owner','application','second','read','write','migration'))
) STRICT;
CREATE UNIQUE INDEX own_account ON database_accounts(database_id,role) WHERE role IN ('owner','application','second');
CREATE TABLE visible_settings(
 site_id TEXT NOT NULL, name TEXT NOT NULL, revision INTEGER NOT NULL,
 PRIMARY KEY(site_id,name,revision),
 FOREIGN KEY(site_id,name,revision) REFERENCES settings(site_id,name,revision)
) STRICT;
PRAGMA user_version=30;`

// UpgradeDatabasesSchema runs under the same admission as schema 27.
func (s *Store) UpgradeDatabasesSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, DatabasesSchemaVersion, archive, nil)
}
