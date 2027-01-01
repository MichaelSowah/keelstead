// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// Only verified changes become revisions. A failed switch can retry the same
// candidate at the same revision without losing the earlier attempt.
const routeSchema = `CREATE TABLE route_changes (
 job_id TEXT PRIMARY KEY REFERENCES jobs(id),
 site_id TEXT NOT NULL REFERENCES sites(id),
 revision INTEGER NOT NULL CHECK(revision>0),
 candidate_id TEXT NOT NULL REFERENCES candidates(job_id),
 mode TEXT NOT NULL CHECK(mode IN ('local','public')),
 committed INTEGER NOT NULL DEFAULT 0 CHECK(committed IN (0,1))
) STRICT;
CREATE UNIQUE INDEX published_revision ON route_changes(site_id,revision) WHERE committed=1;
PRAGMA user_version=4;`

type Change struct {
	ID, Domain, CandidateID, Mode, Step string
	// The temporary address a private site is leaving and its public name.
	Previous, Address string
	Revision          int64
}

func (s *Store) PendingRoute() (Change, error) {
	var p Change
	v, err := s.schemaVersion()
	if err != nil || v < 4 {
		return p, err
	}
	err = s.db.QueryRow(`SELECT j.id,s.domain,r.candidate_id,r.mode,j.step,r.revision
        FROM route_changes r JOIN jobs j ON j.id=r.job_id JOIN sites s ON s.id=r.site_id
        WHERE j.finished_at IS NULL LIMIT 1`).Scan(&p.ID, &p.Domain, &p.CandidateID, &p.Mode, &p.Step, &p.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return Change{}, nil
	}
	if err != nil || v < SetupSchemaVersion {
		return p, err
	}
	if err = s.db.QueryRow("SELECT previous,domain FROM address_changes WHERE job_id=?", p.ID).Scan(&p.Previous, &p.Address); errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return p, err
}

func (s *Store) Deployment(item site.Site, revision int64) (site.Candidate, string, error) {
	var c site.Candidate
	var mode string
	if item.Direct() {
		err := s.db.QueryRow(`SELECT candidate_id,mode FROM route_changes WHERE site_id=? AND revision=? AND committed=1`, item.ID, revision).Scan(&c.ID, &mode)
		if err != nil {
			return c, "", err
		}
		err = s.loadArtifact(item, &c)
		return c, mode, err
	}
	err := s.db.QueryRow(`SELECT c.job_id,c.image,c.container_id,c.port,c.release_id,r.image_id,d.mode
        FROM route_changes d JOIN candidates c ON c.job_id=d.candidate_id AND c.site_id=d.site_id
        JOIN releases r ON r.id=c.release_id AND r.image=c.image
        WHERE d.site_id=? AND d.revision=? AND d.committed=1`, item.ID, revision).
		Scan(&c.ID, &c.Image, &c.ContainerID, &c.Port, &c.ReleaseID, &c.ImageID, &mode)
	if err != nil {
		return c, "", err
	}
	if uuid.Validate(c.ID) != nil || item.Allows(c.Image) != nil || c.Port == 0 || c.ContainerID == "" || c.ImageID == "" {
		return c, "", errors.New("invalid deployment record")
	}
	if err = s.candidateDetails(&c); err != nil {
		return c, "", err
	}
	if err = s.loadFolder(item, &c); err != nil {
		return c, "", err
	}
	if err = s.loadDetails(&c); err != nil {
		return c, "", err
	}
	if err = s.loadServing(item, &c); err != nil {
		return c, "", err
	}
	if !item.ValidRuntime(c.Runtime) {
		return c, "", errors.New("invalid deployment runtime of a " + item.Type + " site")
	}
	return c, mode, nil
}

func (s *Store) loadActive(item *site.Site) error {
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	if v >= restoreVersion {
		if err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM restored_sites WHERE site_id=?)", item.ID).Scan(&item.Recovery); err != nil {
			return err
		}
	}
	if err = s.loadPrivate(item, v); err != nil {
		return err
	}
	if err = s.loadRoute(item, v); err != nil {
		return err
	}
	if v >= 12 {
		if err = loadEnvironment(s.db, item, v); err != nil {
			return err
		}
	}
	if v >= 7 {
		if err = s.db.QueryRow("SELECT config FROM sites WHERE id=?", item.ID).Scan(&item.Config); err != nil {
			return err
		}
	}
	if v >= 8 {
		if err = s.loadDatabase(item); err != nil {
			return err
		}
	}
	if item.Direct() && item.Candidate.ID != "" {
		if err := s.loadArtifact(*item, &item.Candidate); err != nil {
			return err
		}
	}
	if err := s.candidateDetails(&item.Candidate); err != nil {
		return err
	}
	if !item.Direct() && item.Candidate.ID != "" {
		if err := s.loadFolder(*item, &item.Candidate); err != nil {
			return err
		}
		if err := s.loadDetails(&item.Candidate); err != nil {
			return err
		}
		if err := s.loadServing(*item, &item.Candidate); err != nil {
			return err
		}
	}
	if item.Revision == 0 {
		return nil
	}
	if item.Active, item.Mode, err = s.Deployment(*item, item.Revision); err != nil || !item.Direct() || v < FolderSchemaVersion {
		return err
	}
	if item.Type == "proxy" {
		if err = s.loadForwards(item); err != nil {
			return err
		}
	}
	const published = " JOIN route_changes r ON r.candidate_id=v.job_id WHERE r.site_id=? AND r.committed=1)"
	if err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM release_folders v"+published, item.ID).Scan(&item.Rooted); err != nil || v < StaticFilesSchemaVersion {
		return err
	}
	return s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM release_static v"+published, item.ID).Scan(&item.Chosen)
}

func (s *Store) BeginRoute(item site.Site, mode, operation string) (Change, error) {
	if item.Private && mode != "local" || operation == publishOp || operation == mainNameOp {
		return Change{}, site.ErrPrivate
	}
	return s.beginRoute(item, "", mode, operation, nil)
}

func (s *Store) beginRoute(item site.Site, address, mode, operation string, with func(tx *sql.Tx, job string) error) (Change, error) {
	var p Change
	held, err := s.SetupHolds(item)
	if err != nil {
		return p, err
	}
	if held {
		return p, site.ErrSetupOpen
	}
	v, err := s.schemaVersion()
	if err != nil {
		return p, err
	}
	only, err := s.preparedFor(item.Candidate.ID)
	if err != nil {
		return p, err
	}
	if only != "" && only != operation || only == "" && (operation == RuntimeOp || operation == mainNameOp || !item.Direct() && (operation == cutoverOp || operation == publishOp)) {
		return p, errors.New("interrupted cutover; run site reconcile")
	}
	promoting, err := s.IsPromotion(item.Candidate.ID)
	if err != nil {
		return p, err
	}
	if promoting != (operation == "site.promote") {
		return p, errors.New("interrupted promotion candidate; run site reconcile and review a fresh promotion")
	}
	if done, known, e := s.VersionDone(item.Candidate.ID); e != nil {
		return p, e
	} else if known && !done {
		return p, ErrCommandsOpen
	}
	tx, err := s.db.Begin()
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	if v == 3 {
		if _, err = tx.Exec(routeSchema); err != nil {
			return p, err
		}
	}
	p = Change{ID: uuid.NewString(), Domain: item.Domain, CandidateID: item.Candidate.ID, Mode: mode, Step: "switching", Address: address, Revision: item.Revision + 1}
	if err = change(tx, `INSERT INTO jobs(id,operation,target,step)
        SELECT ?,?,p.site_id,'switching' FROM site_policies p
        JOIN candidates c ON c.site_id=p.site_id AND c.job_id=p.latest_job
        JOIN jobs j ON j.id=c.job_id
        WHERE p.site_id=? AND p.latest_job=? AND p.active_revision=? AND c.expected_revision=p.active_revision AND j.step='ready'
        AND NOT EXISTS(SELECT 1 FROM route_changes r JOIN jobs a ON a.id=r.job_id WHERE a.finished_at IS NULL)`,
		p.ID, operation, item.ID, p.CandidateID, item.Revision); err != nil {
		return Change{}, err
	}
	if err = s.linkJob(tx, p.ID); err != nil {
		return Change{}, err
	}
	if _, err = tx.Exec("INSERT INTO route_changes(job_id,site_id,revision,candidate_id,mode) VALUES(?,?,?,?,?)", p.ID, item.ID, p.Revision, p.CandidateID, p.Mode); err != nil {
		return Change{}, err
	}
	if err = keyStillWorks(tx, p.ID, p.CandidateID); err != nil {
		return Change{}, err
	}
	if err = ownFolders(tx, item.ID, item.Candidate); err != nil {
		return Change{}, err
	}
	if address != "" {
		p.Previous = item.Domain
		// Repairs need the new name before the site has it.
		if _, err = tx.Exec("INSERT INTO address_changes(site_id,job_id,previous,domain) VALUES(?,?,?,?)", item.ID, p.ID, item.Domain, address); err != nil {
			return Change{}, err
		}
	}
	if with != nil {
		if err = with(tx, p.ID); err != nil {
			return Change{}, err
		}
	}
	return p, s.commitOperation(tx, p.ID)
}

func (s *Store) CommitRoute(p Change) error { return s.commitRoute(p, nil) }

func (s *Store) commitRoute(p Change, with func(*sql.Tx, string) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, `UPDATE route_changes SET committed=1 WHERE job_id=? AND candidate_id=? AND revision=? AND committed=0`, p.ID, p.CandidateID, p.Revision); err != nil {
		return err
	}
	if err = keyStillWorks(tx, p.ID, p.CandidateID); err != nil {
		return err
	}
	if err = change(tx, `UPDATE site_policies SET latest_job=NULL,active_revision=?
        WHERE site_id=(SELECT site_id FROM route_changes WHERE job_id=?) AND latest_job=? AND active_revision=?`,
		p.Revision, p.ID, p.CandidateID, p.Revision-1); err != nil {
		return err
	}
	var op, target string
	if err = tx.QueryRow("SELECT operation,target FROM jobs WHERE id=?", p.ID).Scan(&op, &target); err != nil {
		return err
	}
	if (op == publishOp || op == mainNameOp) != (with != nil) {
		return errors.New("a release for a new name goes online with that name")
	}
	if with != nil {
		if err = with(tx, target); err != nil {
			return err
		}
	}
	if err = commitServing(tx, target, p.CandidateID); err != nil {
		return err
	}
	if err = followWordPress(tx, target, p.CandidateID); err != nil {
		return err
	}
	if err = stopPrivateKeys(tx, p, target); err != nil {
		return err
	}
	if op == cutoverOp {
		if err = change(tx, `UPDATE sites SET domain=(SELECT original_domain FROM restored_sites WHERE site_id=sites.id)
    WHERE id=? AND domain=? AND EXISTS(SELECT 1 FROM environments WHERE id=sites.id AND name='production' AND retired=0)`, target, p.Domain); err != nil {
			return err
		}
		if err = change(tx, "UPDATE site_policies SET stopped=0 WHERE site_id=?", target); err != nil {
			return err
		}
		if err = change(tx, "DELETE FROM restored_sites WHERE site_id=?", target); err != nil {
			return err
		}
	}
	if err = change(tx, "UPDATE jobs SET step='draining' WHERE id=? AND step='switching'", p.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FinishRoute(id string, committed bool) error {
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	from, to := "switching", "failed"
	if committed {
		from, to = "draining", "complete"
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, `UPDATE jobs SET step=?,finished_at=CURRENT_TIMESTAMP WHERE id=? AND step=?
        AND EXISTS(SELECT 1 FROM route_changes WHERE job_id=? AND committed=?)`, to, id, from, id, committed); err != nil {
		return err
	}
	if !committed && v >= SetupSchemaVersion {
		if _, err = tx.Exec("DELETE FROM address_changes WHERE job_id=?", id); err != nil {
			return err
		}
	}
	if !committed && v >= RoutingSchemaVersion {
		if _, err = tx.Exec("UPDATE route_edits SET finished=1 WHERE job_id=? AND finished=0", id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
