// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

const promotionVersion = 19
const promotionSchema = `CREATE TABLE promotions(
 candidate_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 baseline_id TEXT NOT NULL REFERENCES clone_baselines(job_id),
 stage_id TEXT NOT NULL REFERENCES environments(id),
 stage_revision INTEGER NOT NULL,
 stage_deployment TEXT NOT NULL REFERENCES candidates(job_id),
 backup_id TEXT NOT NULL,
 confirmation TEXT NOT NULL,
 schema_policy TEXT NOT NULL
) STRICT;
PRAGMA user_version=19;`

type Promotion struct {
	Stage                          site.Site
	BackupID, Confirmation, Schema string
}

func (s *Store) BeginPromotion(prod site.Site, target site.Candidate, p Promotion) (site.Candidate, error) {
	stage := p.Stage
	if prod.Candidate.Open() || stage.Candidate.Open() || stage.ApplicationID != prod.ID || stage.Type != prod.Type || stage.EnvironmentName != "staging" || prod.EnvironmentName != "production" || uuid.Validate(p.BackupID) != nil || !sha.MatchString(p.Confirmation) {
		return site.Candidate{}, errors.New("invalid promotion binding")
	}
	if prod.Direct() {
		tested := stage.Active
		if prod.Type == "proxy" {
			// Production has its own origin. Its files come from staging.
			tested.Digest = target.Digest
		}
		if !target.SameRelease(tested) {
			return site.Candidate{}, errors.New("untested snapshot")
		}
		return s.stageArtifact(prod, target, "", &p)
	}
	r := stage.Active.Release()
	// A production site keeps its own variables.
	r.Names = prod.Active.Names
	// So are its limits. Port and health path are those staging tested.
	r.Serving = target.Serving
	// And its folders and commands. The files are those of staging.
	r.Tree, r.Saved = target.Tree, target.HasContents()
	if r.Tree.Files != stage.Active.Tree.Files {
		return site.Candidate{}, errors.New("untested files")
	}
	if prod.Type == "python" {
		// The packages of these files are those of staging.
		groups, err := s.PackageGroups(stage.ID)
		if err != nil {
			return site.Candidate{}, err
		}
		r.Groups = append([]string{}, groups...)
	}
	return s.beginCandidate(prod, r, prod.Revision, "", "", "", &p)
}

// Mark the private candidate in the transaction that creates it. A crash
// cannot turn an unverified promotion into an ordinary activatable candidate.
func recordPromotion(tx *sql.Tx, prod site.Site, id string, p *Promotion) error {
	if p == nil {
		return nil
	}
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v == stagingVersion {
		if _, err := tx.Exec(promotionSchema); err != nil {
			return err
		}
	} else if v < promotionVersion {
		return errors.New("promotion requires a bound staging environment")
	}
	st := p.Stage
	return change(tx, `INSERT INTO promotions(candidate_id,baseline_id,stage_id,stage_revision,stage_deployment,backup_id,confirmation,schema_policy)
 SELECT ?,b.job_id,e.id,r.revision,r.candidate_id,?,?,? FROM clone_baselines b
 JOIN environments e ON e.baseline_id=b.job_id AND e.application_id=b.production_id
 JOIN site_policies sp ON sp.site_id=e.id AND sp.stopped=0
 JOIN route_changes r ON r.site_id=e.id AND r.revision=sp.active_revision AND r.committed=1 AND r.mode='local'
 JOIN site_policies pp ON pp.site_id=b.production_id AND pp.active_revision=b.revision AND pp.stopped=0
 WHERE b.job_id=? AND b.production_id=? AND b.deployment_id=? AND b.config=? AND b.retired=0
 AND e.id=? AND e.retired=0 AND r.revision=? AND r.candidate_id=?`,
		id, p.BackupID, p.Confirmation, p.Schema, st.BaselineID, prod.ID, prod.Active.ID, prod.Config, st.ID, st.Revision, st.Active.ID)
}

func (s *Store) IsPromotion(candidate string) (bool, error) {
	v, err := s.schemaVersion()
	if err != nil || v < promotionVersion {
		return false, err
	}
	var found bool
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM promotions WHERE candidate_id=?)", candidate).Scan(&found)
	return found, err
}

// PromotionIntent records the point of no return before any migration,
// static copy or candidate work. The receipt ID identifies this decision.
// It is a completed marker, not another pending operation to reconcile.
func (s *Store) PromotionIntent(target, receipt, step string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO jobs(id,operation,target,step,finished_at)
 VALUES(?,'site.promote.intent',?,?,CURRENT_TIMESTAMP)`, receipt, target, step); err != nil {
		return err
	}
	if err = s.linkJob(tx, receipt); err != nil {
		return err
	}
	return tx.Commit()
}
