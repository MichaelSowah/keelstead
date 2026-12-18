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

// Preserve existing foreign keys, Docker labels and authenticated secret
// scopes by making each legacy deployment target a production environment.
const environmentSchema = `CREATE TABLE environments(
 id TEXT PRIMARY KEY REFERENCES sites(id),
 application_id TEXT NOT NULL REFERENCES sites(id),
 name TEXT NOT NULL CHECK(name IN ('production','staging')),
 CHECK((name='production')=(id=application_id)),
 UNIQUE(application_id,name)
) STRICT;
INSERT INTO environments SELECT id,id,'production' FROM sites;
PRAGMA user_version=12;`
const uploadSchema = `ALTER TABLE environments ADD COLUMN uploads INTEGER NOT NULL DEFAULT 0 CHECK(uploads IN (0,1));
PRAGMA user_version=13;`
const memorySchema = `ALTER TABLE environments ADD COLUMN memory_mib INTEGER NOT NULL DEFAULT 256 CHECK(memory_mib BETWEEN 128 AND 65536);
PRAGMA user_version=14;`
const migrationSchema = `CREATE TABLE migrations(
 job_id TEXT PRIMARY KEY REFERENCES jobs(id),
 environment_id TEXT NOT NULL REFERENCES environments(id),
 database_id TEXT NOT NULL REFERENCES databases(id),
 name TEXT NOT NULL, image TEXT NOT NULL, config INTEGER NOT NULL, fingerprint BLOB NOT NULL,
 UNIQUE(environment_id,database_id,name)
) STRICT;
PRAGMA user_version=15;`
const localImageSchema = `CREATE TABLE local_images(job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),image_id TEXT NOT NULL);
INSERT INTO local_images SELECT c.job_id,r.image_id FROM candidates c JOIN releases r ON r.id=c.release_id;
PRAGMA user_version=16;`

// Ordinary deployment operations retain v0.1.6 compatibility.
const deploymentVersion = 16

func upgrade(tx *sql.Tx, v int) error {
	steps := [...]string{"", "", candidateSchema, routeSchema, powerSchema, presetSchema, settingsSchema, databaseSchema, archiveSchema, directSchema, ciSchema, environmentSchema, uploadSchema, memorySchema, migrationSchema, localImageSchema}
	for ; v < deploymentVersion; v++ {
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
	if v >= 16 && c.ReleaseID != "" && c.Image != "" {
		if err = s.db.QueryRow("SELECT image_id FROM local_images WHERE job_id=?", c.ID).Scan(&c.ImageID); err != nil {
			return err
		}
	}
	if v >= 7 {
		return s.db.QueryRow("SELECT runtime,config FROM candidates WHERE job_id=?", c.ID).Scan(&c.Runtime, &c.Config)
	}
	return s.db.QueryRow("SELECT runtime FROM candidates WHERE job_id=?", c.ID).Scan(&c.Runtime)
}
