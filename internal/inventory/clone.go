// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

// Keep schema 16 usable for ordinary deployments. Only the first successful
// preparation opts this host into schema 17, in the same transaction as the job.
const cloneVersion = 17
const baselineColumns = `CREATE TABLE clone_baselines (
 job_id TEXT PRIMARY KEY REFERENCES jobs(id),
 production_id TEXT NOT NULL REFERENCES environments(id),
 target TEXT NOT NULL COLLATE NOCASE,
 revision INTEGER NOT NULL CHECK(revision>0),
 deployment_id TEXT NOT NULL REFERENCES candidates(job_id),
 release_id TEXT NOT NULL, digest TEXT NOT NULL CHECK(length(digest)=64),
 config INTEGER NOT NULL CHECK(config>=0)`
const cloneSchema = baselineColumns + `,
 UNIQUE(production_id,target,revision)
) STRICT;
PRAGMA user_version=17;`

// CloneBaseline runs under the host writer lock. A retry for the same source
// revision returns the original job. A check never advances the saved baseline.
func (s *Store) CloneBaseline(prod site.Site, target string, expected int64, checkID string) (site.CloneBaseline, error) {
	return s.clone(prod, target, expected, checkID, false, nil)
}

func (s *Store) clone(prod site.Site, target string, expected int64, checkID string, allocate bool, key []byte) (site.CloneBaseline, error) {
	var b site.CloneBaseline
	if err := site.CheckCustomerDomain(target); err != nil {
		return b, err
	}
	if name, err := site.Domain(target); err != nil || name != target || name == prod.Domain {
		return b, errors.New("choose a different staging domain")
	}
	if prod.EnvironmentName != "production" || prod.ApplicationID != prod.ID || prod.Stopped || prod.Revision == 0 {
		return b, errors.New("requires an active production deployment")
	}
	if prod.Config != prod.Active.Config {
		return b, errors.New("production settings changed since deployment; deploy them before cloning")
	}
	if checkID == "" && (expected <= 0 || prod.Revision != expected) {
		return b, fmt.Errorf("expected production revision %d, found %d", expected, prod.Revision)
	}
	if checkID != "" && (expected != 0 || uuid.Validate(checkID) != nil) {
		return b, errors.New("invalid clone check")
	}
	v, err := s.schemaVersion()
	if err != nil {
		return b, err
	}
	if checkID != "" && v < cloneVersion {
		return b, errors.New("no clone baseline recorded")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return b, err
	}
	defer tx.Rollback()
	if v < cloneVersion {
		if err = upgrade(tx, v); err != nil {
			return b, err
		}
		if _, err = tx.Exec(cloneSchema); err != nil {
			return b, err
		}
	}
	if allocate && v < stagingVersion {
		if _, err = tx.Exec(stagingSchema); err != nil {
			return b, err
		}
		v = stagingVersion
	}
	var bound string
	if bound, err = targetBinding(tx, v, prod.ID, target); err != nil {
		return b, err
	}

	// Re-read the committed route inside the transaction. Never capture a
	// private candidate, pending settings or a failed switch at the same revision.
	b.Target = target
	err = tx.QueryRow(`SELECT s.id, r.revision, c.job_id, COALESCE(l.id,a.digest),
    CASE WHEN s.type IN ('static','proxy') THEN a.digest ELSE substr(l.image,-64) END, c.config
    FROM sites s JOIN environments e ON e.id=s.id AND e.name='production'
    JOIN site_policies p ON p.site_id=s.id AND p.stopped=0
    JOIN route_changes r ON r.site_id=s.id AND r.revision=p.active_revision AND r.committed=1
    JOIN candidates c ON c.job_id=r.candidate_id AND c.site_id=s.id AND c.config=s.config
    LEFT JOIN releases l ON l.id=c.release_id AND l.image=c.image
    LEFT JOIN route_artifacts a ON a.job_id=c.job_id
    WHERE s.id=? AND s.domain=? AND p.active_revision=? AND c.job_id=? AND c.config=?`,
		prod.ID, prod.Domain, prod.Revision, prod.Active.ID, prod.Config).
		Scan(&b.SourceID, &b.Revision, &b.DeploymentID, &b.ReleaseID, &b.Digest, &b.Config)
	if errors.Is(err, sql.ErrNoRows) {
		return b, errors.New("production deployment or settings changed")
	}
	if err != nil {
		return b, err
	}
	if b.ReleaseID != prod.Active.ReleaseID || !sha.MatchString(b.Digest) ||
		(prod.Direct() && b.Digest != prod.Active.Digest) ||
		(!prod.Direct() && prod.Active.Image != prod.Repository+"@sha256:"+b.Digest) {
		return b, errors.New("invalid production release")
	}
	previous := site.CloneBaseline{SourceID: prod.ID, Target: target}
	query := `SELECT job_id,revision,deployment_id,release_id,digest,config
 FROM clone_baselines WHERE production_id=? AND target=?
 AND ((?='' AND revision=?) OR job_id=?)`
	if v >= stagingVersion {
		query += " AND retired=0"
	}
	err = tx.QueryRow(query, prod.ID, target, checkID, b.Revision, checkID).
		Scan(&previous.ID, &previous.Revision, &previous.DeploymentID, &previous.ReleaseID, &previous.Digest, &previous.Config)
	if err == nil {
		b.ID = previous.ID
		if b != previous {
			return b, fmt.Errorf("stale clone baseline at revision %d; production is at revision %d, prepare and retest a fresh copy", previous.Revision, b.Revision)
		}
		if bound != "" && bound != b.ID {
			return b, site.ErrConflict
		}
		if allocate && bound == "" {
			if err = s.bindStaging(tx, v, prod, b, key); err != nil {
				return b, err
			}
			return b, tx.Commit()
		}
		if s.request != "" && checkID == "" {
			if err = change(tx, "INSERT INTO jobs(id,operation,target,step,finished_at,request_id) VALUES(?,'site.clone.prepare',?,'complete',CURRENT_TIMESTAMP,?)", uuid.NewString(), prod.ID, s.request); err != nil {
				return b, err
			}
			return b, tx.Commit()
		}
		return b, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return b, err
	}
	if checkID != "" {
		return b, errors.New("no matching clone baseline for this production site and target")
	}
	if bound != "" {
		return b, site.ErrConflict
	}
	b.ID = uuid.NewString()
	if _, err = tx.Exec(`INSERT INTO jobs(id,operation,target,step,finished_at)
 VALUES(?,'site.clone.prepare',?,'complete',CURRENT_TIMESTAMP)`, b.ID, b.SourceID); err != nil {
		return b, err
	}
	if err = s.linkJob(tx, b.ID); err != nil {
		return b, err
	}
	if _, err = tx.Exec(`INSERT INTO clone_baselines(job_id,production_id,target,revision,deployment_id,release_id,digest,config)
 VALUES(?,?,?,?,?,?,?,?)`, b.ID, b.SourceID, b.Target, b.Revision, b.DeploymentID, b.ReleaseID, b.Digest, b.Config); err != nil {
		return b, err
	}
	return b, tx.Commit()
}
