-- SPDX-License-Identifier: AGPL-3.0-only
-- What keelstead init created up to v0.3.14. Never change it: tests and labs
-- build existing servers from it.
CREATE TABLE jobs (
 id TEXT PRIMARY KEY, operation TEXT NOT NULL, target TEXT NOT NULL,
 step TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 1,
 started_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, finished_at TEXT
) STRICT;
CREATE TABLE server (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 id TEXT UNIQUE NOT NULL, os TEXT NOT NULL, architecture TEXT NOT NULL,
 init_job TEXT NOT NULL REFERENCES jobs(id), recipient TEXT NOT NULL,
 recovery_dir TEXT NOT NULL, pending_export BLOB
) STRICT;
CREATE TABLE secrets (
 site TEXT NOT NULL, environment TEXT NOT NULL, name TEXT NOT NULL,
 key_version INTEGER NOT NULL, nonce BLOB NOT NULL, ciphertext BLOB NOT NULL,
 PRIMARY KEY(site,environment,name)
) STRICT;
PRAGMA user_version=1;
