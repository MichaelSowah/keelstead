// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"regexp"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// Preserve the sites table and its foreign keys while removing the legacy
// docker-only type and mandatory port. Direct routes have no bound ports.
const directSchema = `
ALTER TABLE sites DROP COLUMN type;
ALTER TABLE sites ADD COLUMN type TEXT NOT NULL DEFAULT 'docker' CHECK(type IN ('php','go','docker','static','proxy'));
UPDATE sites SET type=preset;
ALTER TABLE sites DROP COLUMN preset;
ALTER TABLE sites RENAME COLUMN port TO old_port;
ALTER TABLE sites ADD COLUMN port INTEGER CHECK(port BETWEEN 1 AND 65535);
UPDATE sites SET port=old_port;
ALTER TABLE sites DROP COLUMN old_port;
ALTER TABLE sites ADD COLUMN spa INTEGER NOT NULL DEFAULT 0 CHECK(spa IN (0,1));
CREATE TABLE origins(
 site_id TEXT NOT NULL REFERENCES sites(id),url TEXT NOT NULL,address TEXT NOT NULL,
 PRIMARY KEY(site_id,url)
) STRICT;
CREATE TABLE route_artifacts(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 digest TEXT NOT NULL,index_hash TEXT NOT NULL,upstream TEXT NOT NULL,address TEXT NOT NULL
) STRICT;
PRAGMA user_version=10;`

// The host writer lock serializes approvals, deployments and retirement.
// Keep both the current approvals and previous pins of non-retired sites
// separate. Re-approving DNS must not free an address still used by a route.
func (s *Store) checkOrigin(item site.Site, o site.Origin, restoring bool) error {
	if item.Type != "proxy" || o.Validate(item.Domain) != nil {
		return errors.New("expected a valid proxy origin")
	}
	stage := item.EnvironmentName == "staging"
	// An existing stage normally becomes stale as soon as its release is
	// promoted. Only recovery of that committed route may use its old
	// baseline. New approvals, deployments and promotions still need freshness.
	if stage && restoring {
		var bound bool
		err := s.db.QueryRow(`SELECT EXISTS(
          SELECT 1 FROM environments e JOIN clone_baselines b ON b.job_id=e.baseline_id
          JOIN environments prod ON prod.id=b.production_id
          WHERE e.id=? AND e.application_id=prod.id AND prod.id=? AND b.target=?
          AND e.name='staging' AND prod.name='production'
          AND e.retired=0 AND prod.retired=0 AND b.retired=0)`,
			item.ID, item.ApplicationID, item.Domain).Scan(&bound)
		if err != nil {
			return err
		}
		if !bound {
			return errors.New("missing staging proxy binding")
		}
	} else if stage {
		if _, err := s.StagingSource(item); err != nil {
			return err
		}
	}
	v, err := s.schemaVersion()
	if err != nil || v < stagingVersion {
		return err
	}
	var conflict bool
	err = s.db.QueryRow(`SELECT EXISTS(
 SELECT 1 FROM (
   SELECT site_id,url,address FROM origins
   UNION ALL
   SELECT c.site_id,a.upstream,a.address FROM route_artifacts a JOIN candidates c ON a.job_id=c.job_id
 ) o JOIN environments e ON e.id=o.site_id
 WHERE e.retired=0 AND e.id<>? AND (? OR e.name='staging')
 AND (o.url=? OR o.address=?)
 ) OR (? AND EXISTS(SELECT 1 FROM sites WHERE 'https://'||domain=?))`,
		item.ID, stage, o.URL, o.Address, stage, o.URL).Scan(&conflict)
	if err != nil {
		return err
	}
	if conflict {
		return site.OriginStaging
	}
	return nil
}

func (s *Store) ApproveOrigin(item site.Site, o site.Origin) error {
	if err := s.checkOrigin(item, o, false); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`INSERT INTO origins VALUES(?,?,?) ON CONFLICT(site_id,url) DO UPDATE SET address=excluded.address WHERE address!=excluded.address`, item.ID, o.URL, o.Address)
	if err != nil {
		return err
	}
	if n, e := result.RowsAffected(); e != nil || n == 0 {
		return e
	}
	id := uuid.NewString()
	if _, err = tx.Exec(`INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.authorize',?,'complete',CURRENT_TIMESTAMP)`, id, item.ID); err != nil {
		return err
	}
	if err = s.linkJob(tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Approved(item site.Site, url string) (site.Origin, error) {
	return s.approved(item, url, false)
}

// Approves reports whether a version of this site may use its destination. What
// is online was approved too, also after somebody approved another address for
// a version that then did not go online.
func (s *Store) Approves(item site.Site, c site.Candidate) error {
	if c.Host != "" && item.Revision > 0 && item.Active.Origin == c.Origin {
		return s.checkOrigin(item, c.Origin, false)
	}
	o, err := s.Approved(item, c.Origin.URL)
	if err == nil && o != c.Origin {
		err = errors.New("candidate differs from the approved upstream pin")
	}
	return err
}

// RecoveryOrigin checks only the previously committed endpoint. It cannot
// authorize a different pin or publish a new route.
func (s *Store) RecoveryOrigin(item site.Site) (site.Origin, error) {
	if !item.Recovery || item.Mode != "local" || item.Revision == 0 || !validArtifact(item, item.Active) {
		return site.Origin{}, errors.New("expected committed recovery proxy")
	}
	return s.approved(item, item.Active.Origin.URL, true)
}

func (s *Store) approved(item site.Site, url string, restoring bool) (site.Origin, error) {
	o := site.Origin{URL: url}
	err := s.db.QueryRow("SELECT address FROM origins WHERE site_id=? AND url=?", item.ID, url).Scan(&o.Address)
	if errors.Is(err, sql.ErrNoRows) {
		return o, errors.New("authorize this exact upstream for this site first")
	}
	if err != nil {
		return o, err
	}
	return o, s.checkOrigin(item, o, restoring)
}

var sha = regexp.MustCompile(`^[0-9a-f]{64}$`)

func validArtifact(item site.Site, c site.Candidate) bool {
	if !sha.MatchString(c.Digest) || c.Port != 0 || c.Image != "" || c.ContainerID != "" {
		return false
	}
	switch item.Type {
	case "static":
		return sha.MatchString(c.IndexHash) && c.Origin == (site.Origin{}) && c.Host == "" && staticChoice(item, c) == nil
	case "proxy":
		return c.IndexHash == "" && !c.Static.Chosen() && item.ValidForward(c, item.As(c).Health) == nil
	}
	return false
}

func (s *Store) loadArtifact(item site.Site, c *site.Candidate) error {
	err := s.db.QueryRow(`SELECT a.digest,a.index_hash,a.upstream,a.address FROM route_artifacts a JOIN candidates c ON c.job_id=a.job_id WHERE a.job_id=? AND c.site_id=?`, c.ID, item.ID).Scan(&c.Digest, &c.IndexHash, &c.Origin.URL, &c.Origin.Address)
	if err != nil {
		return err
	}
	if err = s.loadServing(item, c); err != nil {
		return err
	}
	c.ReleaseID = c.Digest
	if err = s.loadFolder(item, c); err != nil {
		return err
	}
	if err = s.loadForward(item, c); err != nil {
		return err
	}
	if err = s.loadStatic(item, c); err != nil {
		return err
	}
	if !validArtifact(item, *c) {
		return errors.New("invalid route artifact")
	}
	return s.loadDetails(c)
}

// A snapshot or probe completes before any route is touched. Publish the
// candidate and its verified artifact atomically under the host writer lock.
func (s *Store) StageArtifact(item site.Site, c site.Candidate) (site.Candidate, error) {
	return s.stageArtifact(item, c, "", nil)
}

// StagePushed is the same for files that a key of CI sent.
func (s *Store) StagePushed(item site.Site, c site.Candidate, actor, mode string) (site.Candidate, error) {
	if actor == "" || item.Type != "static" {
		return c, errors.New("expected files from CI for a static site")
	}
	return s.stagePushed(item, c, "", nil, actor, mode)
}

// BeginStatic repeats the files online with other choices, for one switch.
func (s *Store) BeginStatic(item site.Site, c site.Candidate) (site.Candidate, error) {
	if item.Type != "static" || item.Revision == 0 || item.Stopped || item.Candidate.Open() || c.Digest != item.Active.Digest || c.Folder != item.Active.Folder {
		return c, errors.New("expected the files of a running static site")
	}
	return s.stageArtifact(item, c, RuntimeOp, nil)
}

func (s *Store) stageArtifact(item site.Site, c site.Candidate, only string, promotion *Promotion) (site.Candidate, error) {
	return s.stagePushed(item, c, only, promotion, "", "")
}

func (s *Store) stagePushed(item site.Site, c site.Candidate, only string, promotion *Promotion, actor, mode string) (site.Candidate, error) {
	serving, err := s.serve(item, c.Serving)
	if err != nil {
		return c, err
	}
	c.Serving = serving
	if err := staticChoice(item, c); err != nil {
		return c, err
	}
	if !validArtifact(item, c) {
		return c, errors.New("invalid release")
	}
	if err := s.CheckFolder(item, c); err != nil {
		return c, err
	}
	if item.Type == "proxy" {
		if err := s.Approves(item, c); err != nil {
			return c, err
		}
	}
	if item.Candidate.Open() {
		if item.Candidate.Step == "ready" && item.Candidate.SameRelease(c) {
			return item.Candidate, nil
		}
		return c, Waiting(item)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	c.ID, c.Step, c.ReleaseID = uuid.NewString(), "ready", c.Digest
	if _, err = tx.Exec(`INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,?,?,'ready',CURRENT_TIMESTAMP)`, c.ID, candidateOp(only), item.ID); err != nil {
		return c, err
	}
	if err = s.linkJob(tx, c.ID); err != nil {
		return c, err
	}
	if _, err = tx.Exec(`INSERT INTO candidates(job_id,site_id,expected_revision,image) VALUES(?,?,?,'')`, c.ID, item.ID, item.Revision); err != nil {
		return c, err
	}
	if _, err = tx.Exec(`INSERT INTO route_artifacts VALUES(?,?,?,?,?)`, c.ID, c.Digest, c.IndexHash, c.Origin.URL, c.Origin.Address); err != nil {
		return c, err
	}
	if err = saveFolder(tx, item, c.ID, c); err != nil {
		return c, err
	}
	if err = saveStatic(tx, item, c.ID, c); err != nil {
		return c, err
	}
	if err = saveForward(tx, c.ID, c); err != nil {
		return c, err
	}
	if err = saveDetails(tx, c.ID, site.Release{Label: c.Label}); err != nil {
		return c, err
	}
	if err = keepFiles(tx, item, c.Digest); err != nil {
		return c, err
	}
	if actor != "" {
		if err = s.recordPush(tx, item.ID, c.ID, actor, mode); err != nil {
			return c, err
		}
	}
	if err = saveServing(tx, c.ID, c.Serving); err != nil {
		return c, err
	}
	if err = change(tx, `UPDATE site_policies SET latest_job=? WHERE site_id=? AND active_revision=? AND COALESCE(latest_job,'')=?`, c.ID, item.ID, item.Revision, item.Candidate.ID); err != nil {
		return c, err
	}
	if err = recordPromotion(tx, item, c.ID, promotion); err != nil {
		return c, err
	}
	return c, tx.Commit()
}

func (s *Store) DiscardArtifact(item site.Site) error {
	if !item.Direct() || item.Candidate.Step != "ready" {
		return errors.New("expected ready direct candidate")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, `UPDATE jobs SET step='discarded' WHERE id=? AND target=? AND step='ready' AND id=(SELECT latest_job FROM site_policies WHERE site_id=?)`, item.Candidate.ID, item.ID, item.ID); err != nil {
		return err
	}
	if err = s.recordDiscard(tx, item.Candidate.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// OriginPage lists only current approvals for this active environment. Keep
// old route pins and sibling environments out of the disclosure.
func (s *Store) OriginPage(ctx context.Context, item site.Site) ([]site.Origin, bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT o.url,o.address FROM origins o
 JOIN sites s ON s.id=o.site_id WHERE o.site_id=? AND s.domain=? AND s.server_id=?
 AND s.type='proxy' AND s.domain NOT LIKE '@%' ORDER BY o.url LIMIT 26`, item.ID, item.Domain, item.ServerID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []site.Origin{}
	for rows.Next() {
		if len(out) == 25 {
			return out, true, nil
		}
		var o site.Origin
		if err := rows.Scan(&o.URL, &o.Address); err != nil {
			return nil, false, err
		}
		if err := o.Validate(item.Domain); err != nil {
			return nil, false, err
		}
		out = append(out, o)
	}
	return out, false, rows.Err()
}

// ReviewOrigin checks the same staging exclusions as approval and binds
// the previous value so a concurrent change requires a new confirmation.
func (s *Store) ReviewOrigin(item site.Site, o site.Origin) error {
	return s.checkOrigin(item, o, false)
}

func (s *Store) PreviousOriginAddress(item site.Site, url string) (string, error) {
	var prior string
	e := s.db.QueryRow("SELECT address FROM origins WHERE site_id=? AND url=?", item.ID, url).Scan(&prior)
	if errors.Is(e, sql.ErrNoRows) {
		return "", nil
	}
	return prior, e
}
func (s *Store) AssignedPort(ctx context.Context, port uint16) (bool, error) {
	var held bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM candidates WHERE port=?)", port).Scan(&held)
	return held, err
}
