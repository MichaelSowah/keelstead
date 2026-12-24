// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"

	"github.com/keelstead/keelstead/internal/site"
)

const SetupSchemaVersion = 29

// newestVersion is the last schema this build can read or write.
const newestVersion = SetupSchemaVersion

// A missing row keeps what earlier releases and sites have today. A plan
// holds the approved stages of one setup or update. Its options are choices
// such as a worker count or the name of a variable, never a value.
const setupSchema = `
CREATE TABLE release_details(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 label TEXT NOT NULL CHECK(length(label)<=128),
 names INTEGER NOT NULL CHECK(names IN (0,1)),
 CHECK(label<>'' OR names=1)
) STRICT;
CREATE TABLE private_sites(
 site_id TEXT PRIMARY KEY REFERENCES sites(id)
) STRICT;
CREATE TABLE address_changes(
 site_id TEXT PRIMARY KEY REFERENCES sites(id),
 job_id TEXT UNIQUE NOT NULL REFERENCES jobs(id),
 previous TEXT NOT NULL, domain TEXT NOT NULL
) STRICT;
CREATE TABLE planned_changes(
 id TEXT PRIMARY KEY, site_id TEXT NOT NULL REFERENCES sites(id),
 kind TEXT NOT NULL CHECK(kind IN ('setup','update')),
 image TEXT NOT NULL, options TEXT NOT NULL,
 plan_sha256 TEXT NOT NULL CHECK(length(plan_sha256)=64),
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, finished_at TEXT
) STRICT;
CREATE UNIQUE INDEX open_change ON planned_changes(site_id) WHERE finished_at IS NULL;
CREATE TABLE planned_stages(
 change_id TEXT NOT NULL REFERENCES planned_changes(id),
 ordinal INTEGER NOT NULL CHECK(ordinal>=0),
 stage TEXT NOT NULL CHECK(stage IN ('register','repository','backup','database','variables','check','migrate','online','workers','schedule')),
 state TEXT NOT NULL CHECK(state IN ('planned','started','done','failed')),
 request_id TEXT NOT NULL,
 PRIMARY KEY(change_id,ordinal), UNIQUE(change_id,stage)
) STRICT;
PRAGMA user_version=29;`

// UpgradeSetupSchema runs under the same admission as schema 27.
func (s *Store) UpgradeSetupSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, SetupSchemaVersion, archive, nil)
}

// SetupsReady reports whether this inventory can save labels and plans.
func (s *Store) SetupsReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= SetupSchemaVersion, err
}

func checkDetails(tx *sql.Tx, r site.Release) error {
	if r.Label != "" && !site.ValidLabel(r.Label) {
		return errors.New("expected a release label on one line, up to 128 characters")
	}
	if r.Label == "" && !r.Names {
		return nil
	}
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v < SetupSchemaVersion {
		return site.SetupUpgrade
	}
	return nil
}

// Save the choices in the transaction that creates their candidate.
func saveDetails(tx *sql.Tx, id string, r site.Release) error {
	if err := checkDetails(tx, r); err != nil || r.Label == "" && !r.Names {
		return err
	}
	return change(tx, "INSERT INTO release_details(job_id,label,names) VALUES(?,?,?)", id, r.Label, r.Names)
}

func (s *Store) loadDetails(c *site.Candidate) error {
	v, err := s.schemaVersion()
	if err != nil || v < SetupSchemaVersion {
		return err
	}
	err = s.db.QueryRow("SELECT label,names FROM release_details WHERE job_id=?", c.ID).Scan(&c.Label, &c.Names)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil && c.Label != "" && !site.ValidLabel(c.Label) {
		return errors.New("invalid release label record")
	}
	return err
}

// CheckSetupChoice refuses a restored site this inventory cannot describe,
// before anything on the host changes.
func (s *Store) CheckSetupChoice(source site.Site) error {
	if !source.Private && source.Active.Label == "" && !source.Active.Names {
		return nil
	}
	ready, err := s.SetupsReady()
	if err == nil && !ready {
		err = site.SetupUpgrade
	}
	return err
}

func (s *Store) loadPrivate(item *site.Site, version int) error {
	if version < SetupSchemaVersion {
		return nil
	}
	return s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM private_sites WHERE site_id=?)", item.ID).Scan(&item.Private)
}
