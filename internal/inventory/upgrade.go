// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"

	"github.com/keelstead/keelstead/internal/site"
)

// The original type column describes the container engine. The preset
// selects extra checks for a PHP or Go application on that engine.
const presetSchema = `ALTER TABLE sites ADD COLUMN preset TEXT NOT NULL DEFAULT 'docker' CHECK(preset IN ('docker','go','php'));
 ALTER TABLE candidates ADD COLUMN runtime TEXT NOT NULL DEFAULT '';
 PRAGMA user_version=6;`
const ciSchema = `CREATE TABLE ci_requests(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 actor TEXT NOT NULL, mode TEXT NOT NULL CHECK(mode IN ('local','public'))
) STRICT;
PRAGMA user_version=11;`
const latest = 11

func upgrade(tx *sql.Tx, v int) error {
	steps := [...]string{"", "", candidateSchema, routeSchema, powerSchema, presetSchema, settingsSchema, databaseSchema, archiveSchema, directSchema, ciSchema}
	for ; v < latest; v++ {
		if _, err := tx.Exec(steps[v]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) candidateDetails(c *site.Candidate) error {
	if c.ID == "" {
		return nil
	}
	v, err := s.schemaVersion()
	if err != nil || v < 6 {
		return err
	}
	if v >= 7 {
		return s.db.QueryRow("SELECT runtime,config FROM candidates WHERE job_id=?", c.ID).Scan(&c.Runtime, &c.Config)
	}
	return s.db.QueryRow("SELECT runtime FROM candidates WHERE job_id=?", c.ID).Scan(&c.Runtime)
}
