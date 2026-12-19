// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

// Keep archived environments and their references intact. Version 12 made
// the staging slot unique forever. Only a live stage should occupy that slot.
// Rebuild both referencing tables inside the same transaction with foreign
// keys enabled. A failed allocation rolls the entire migration back.
const stagingVersion = 18
const stagingSchema = `
ALTER TABLE environments RENAME TO old_environments;
ALTER TABLE migrations RENAME TO old_migrations;
ALTER TABLE clone_baselines RENAME TO old_baselines;
CREATE TABLE environments (
 id TEXT PRIMARY KEY REFERENCES sites(id),
 application_id TEXT NOT NULL REFERENCES sites(id),
 name TEXT NOT NULL CHECK(name IN ('production','staging')),
 uploads INTEGER NOT NULL DEFAULT 0 CHECK(uploads IN (0,1)),
 memory_mib INTEGER NOT NULL DEFAULT 256 CHECK(memory_mib BETWEEN 128 AND 65536),
 retired INTEGER NOT NULL DEFAULT 0 CHECK(retired IN (0,1)),
 CHECK((name='production')=(id=application_id))
) STRICT;
INSERT INTO environments SELECT e.id,e.application_id,e.name,e.uploads,e.memory_mib,
 EXISTS(SELECT 1 FROM archived_sites a WHERE a.site_id=e.id) FROM old_environments e;
CREATE UNIQUE INDEX live_environment ON environments(application_id,name) WHERE retired=0;
` + migrationSchema + `
INSERT INTO migrations SELECT * FROM old_migrations;
` + baselineColumns + `,
 retired INTEGER NOT NULL DEFAULT 0 CHECK(retired IN (0,1))
) STRICT;
INSERT INTO clone_baselines SELECT b.*,0 FROM old_baselines b;
CREATE UNIQUE INDEX live_baseline ON clone_baselines(production_id,target,revision) WHERE retired=0;
ALTER TABLE environments ADD COLUMN baseline_id TEXT REFERENCES clone_baselines(job_id);
CREATE UNIQUE INDEX stage_source ON environments(baseline_id) WHERE baseline_id IS NOT NULL;
DROP TABLE old_baselines;
DROP TABLE old_migrations;
DROP TABLE old_environments;
PRAGMA user_version=18;`

// A registered domain is a valid retry only for this production environment
// and the exact baseline that created the stage. Never adopt another site.
func targetBinding(tx *sql.Tx, version int, source, target string) (string, error) {
	var bound string
	var row *sql.Row
	if version >= stagingVersion {
		row = tx.QueryRow(`SELECT COALESCE(e.baseline_id,'') FROM sites s LEFT JOIN environments e
  ON e.id=s.id AND e.application_id=? AND e.name='staging' AND e.retired=0 WHERE s.domain=?`, source, target)
	} else {
		row = tx.QueryRow("SELECT '' FROM sites WHERE domain=?", target)
	}
	err := row.Scan(&bound)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if bound == "" {
		return "", site.ErrConflict
	}
	return bound, nil
}

func bindStaging(tx *sql.Tx, version int, prod site.Site, b site.CloneBaseline) error {
	var occupied bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM environments WHERE application_id=? AND name='staging' AND retired=0)`, prod.ID).Scan(&occupied); err != nil {
		return err
	}
	if occupied {
		return errors.New("retire the existing staging environment first")
	}
	spec := prod.Spec
	spec.Domain = b.Target
	if err := spec.Validate(); err != nil {
		return err
	}
	stage, err := registerTx(tx, version, prod.ServerID, spec, prod.ID)
	if err != nil {
		return err
	}
	return change(tx, `UPDATE environments SET baseline_id=? WHERE id=? AND application_id=? AND name='staging' AND baseline_id IS NULL`, b.ID, stage.ID, prod.ID)
}

// AllocateStaging binds metadata only. Approval, settings, data and routing
// remain separate from production. The caller holds the host writer lock.
func (s *Store) AllocateStaging(prod site.Site, target, id string) (site.Site, error) {
	if !strings.HasSuffix(target, ".test") || uuid.Validate(id) != nil {
		return site.Site{}, errors.New("staging requires a .test domain and a baseline UUID")
	}
	if _, err := s.clone(prod, target, 0, id, true); err != nil {
		return site.Site{}, err
	}
	stage, err := s.Site(target)
	if err != nil {
		return site.Site{}, err
	}
	if stage.BaselineID != id || stage.ApplicationID != prod.ID || stage.EnvironmentName != "staging" {
		return site.Site{}, site.ErrConflict
	}
	return stage, nil
}

// StagingSource checks the live binding before a repository grant,
// baseline launch or test upstream operation.
func (s *Store) StagingSource(stage site.Site) (site.Site, error) {
	if stage.EnvironmentName != "staging" || stage.BaselineID == "" || !strings.HasSuffix(stage.Domain, ".test") {
		return site.Site{}, errors.New("expected a bound staging environment")
	}
	var domain string
	if err := s.db.QueryRow("SELECT domain FROM sites WHERE id=?", stage.ApplicationID).Scan(&domain); err != nil {
		return site.Site{}, err
	}
	prod, err := s.Site(domain)
	if err != nil {
		return site.Site{}, err
	}
	if prod.ServerID != stage.ServerID || prod.ID != stage.ApplicationID || prod.Type != stage.Type {
		return site.Site{}, site.ErrConflict
	}
	if _, err = s.CloneBaseline(prod, stage.Domain, 0, stage.BaselineID); err != nil {
		return site.Site{}, err
	}
	if prod.Uploads && !stage.Uploads || prod.Database.ID != "" && (prod.Database.State != "complete" || stage.Database.State != "complete" || stage.Database.ID == prod.Database.ID || stage.Database.Name != prod.Database.Name) {
		return site.Site{}, errors.New("staging resources incomplete; retry clone allocation")
	}
	return prod, nil
}

// StagingCopy returns a production environment's active staging copy and
// the production revision it was cloned from. It only reads: a stale
// baseline is reported by the caller, never refused here.
func (s *Store) StagingCopy(ctx context.Context, prod site.Site) (stage site.Site, from int64, ok bool, err error) {
	v, err := s.schemaVersion()
	if err != nil || v < stagingVersion || prod.EnvironmentName != "production" {
		return stage, 0, false, err
	}
	var id string
	err = s.db.QueryRowContext(ctx, `SELECT e.id FROM environments e JOIN sites s ON s.id=e.id
 WHERE e.application_id=? AND e.name='staging' AND e.id<>? AND s.domain NOT LIKE '@%' ORDER BY s.domain LIMIT 1`, prod.ID, prod.ID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return stage, 0, false, nil
	} else if err != nil {
		return stage, 0, false, err
	}
	if stage, err = s.ActiveEnvironment(ctx, id); err != nil {
		return stage, 0, false, err
	}
	if stage.BaselineID != "" {
		if err = s.db.QueryRowContext(ctx, "SELECT revision FROM clone_baselines WHERE job_id=? AND production_id=?", stage.BaselineID, prod.ID).Scan(&from); errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
	}
	return stage, from, err == nil, err
}
