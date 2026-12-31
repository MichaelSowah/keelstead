// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

const candidateSchema = `
CREATE TABLE site_policies (
 site_id TEXT PRIMARY KEY REFERENCES sites(id), repository TEXT NOT NULL,
 active_revision INTEGER NOT NULL DEFAULT 0, latest_job TEXT REFERENCES jobs(id)
) STRICT;
CREATE TABLE releases (
 id TEXT PRIMARY KEY, image TEXT NOT NULL, platform TEXT NOT NULL,
 image_id TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 UNIQUE(image,platform)
) STRICT;
CREATE TABLE candidates (
 job_id TEXT PRIMARY KEY REFERENCES jobs(id),
 site_id TEXT NOT NULL REFERENCES sites(id), expected_revision INTEGER NOT NULL,
 image TEXT NOT NULL, release_id TEXT REFERENCES releases(id),
 container_id TEXT, port INTEGER CHECK(port BETWEEN 1 AND 65535), failure TEXT
) STRICT;
PRAGMA user_version=3;`

func (s *Store) Authorize(item site.Site, repository string) error {
	if err := site.Repository(repository); err != nil {
		return err
	}
	version, err := s.schemaVersion()
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if version == 2 {
		if _, err = tx.Exec(candidateSchema); err != nil {
			return err
		}
	}
	var previous string
	err = tx.QueryRow("SELECT repository FROM site_policies WHERE site_id=?", item.ID).Scan(&previous)
	if err == nil {
		if previous == repository {
			return nil
		}
		return errors.New("site already bound to another repository")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err = tx.Exec("INSERT INTO site_policies(site_id,repository) VALUES(?,?)", item.ID, repository); err != nil {
		return err
	}
	id := uuid.NewString()
	if _, err = tx.Exec(`INSERT INTO jobs(id,operation,target,step,finished_at)
        VALUES(?,'site.authorize',?,'complete',CURRENT_TIMESTAMP)`, id, item.ID); err != nil {
		return err
	}
	if err = s.linkJob(tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

func change(tx *sql.Tx, query string, args ...any) error {
	res, err := tx.Exec(query, args...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("deployment state changed; inspect site status")
	}
	return nil
}

// BeginCandidate commits intent before contacting Docker. The latest job and
// active revision are both checked, even while holding the machine writer lock.
func (s *Store) BeginCandidate(item site.Site, image, folder string, expected int64) (site.Candidate, error) {
	return s.BeginRelease(item, site.Release{Image: image, Folder: folder}, expected)
}

// BeginRelease also records what the operator chose besides the image.
func (s *Store) BeginRelease(item site.Site, r site.Release, expected int64) (site.Candidate, error) {
	if err := s.Upgrade(); err != nil {
		return site.Candidate{}, err
	}
	return s.beginCandidate(item, r, expected, "", "", "", nil)
}

// BeginCI keeps the active folder and variables. A CI key cannot choose them.
func (s *Store) BeginCI(item site.Site, image, actor, mode string) (site.Candidate, error) {
	if actor == "" {
		return site.Candidate{}, errors.New("missing CI identity")
	}
	if err := s.Upgrade(); err != nil {
		return site.Candidate{}, err
	}
	return s.beginCandidate(item, site.Release{Image: image, Folder: item.Active.Folder, Names: item.Active.Names}, item.Revision, actor, mode, "", nil)
}

// recordPush names the key that sent a version. The switch asks for it again, see
// keyStillWorks.
func (s *Store) recordPush(tx *sql.Tx, siteID, job, actor, mode string) error {
	if _, err := tx.Exec("INSERT INTO ci_requests(job_id,actor,mode) VALUES(?,?,?)", job, actor, mode); err != nil {
		return err
	}
	if err := useCIKey(tx, siteID, actor); err != nil || s.request == "" {
		return err
	}
	// Only a job of the agent has a request. It is what CI sent.
	return change(tx, "UPDATE ci_files SET job_id=? WHERE id=? AND site_id=? AND fingerprint=? AND state='running'", job, s.request, siteID, actor)
}

// A release made for one switch names that switch in only. No other operation
// may publish it.
func (s *Store) beginCandidate(item site.Site, r site.Release, expected int64, actor, mode, only string, promotion *Promotion) (site.Candidate, error) {
	var c site.Candidate
	image := r.Image
	if err := item.Allows(image); err != nil {
		return c, err
	}
	if item.Candidate.Open() || item.Revision != expected {
		return c, errors.New("candidate exists or revision changed")
	}
	names, err := s.UsesNames(item)
	if err != nil {
		return c, err
	}
	r.Names = r.Names || names
	r = item.Inherit(r)
	if r, err = s.NextRelease(item, r); err != nil {
		return c, err
	}
	if r.Serving, err = s.serve(item, r.Serving); err != nil {
		return c, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	if err = availableForCandidate(tx, item.ID, image); err != nil {
		return c, err
	}
	id := uuid.NewString()
	if _, err = tx.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?,?,?,'pulling')", id, candidateOp(only), item.ID); err != nil {
		return c, err
	}
	if err = s.linkJob(tx, id); err != nil {
		return c, err
	}
	if _, err = tx.Exec("INSERT INTO candidates(job_id,site_id,expected_revision,image) VALUES(?,?,?,?)", id, item.ID, expected, image); err != nil {
		return c, err
	}
	c = site.Candidate{ID: id, Image: image, Step: "pulling", Config: item.Config, Folder: r.Folder, Label: r.Label, Names: r.Names, Serving: r.Serving, Tree: r.Tree.Choice()}
	if err = saveFolder(tx, item, id, c); err != nil {
		return site.Candidate{}, err
	}
	if err = saveTree(tx, item, c, r); err != nil {
		return site.Candidate{}, err
	}
	if err = saveDetails(tx, id, r); err != nil {
		return site.Candidate{}, err
	}
	if err = saveServing(tx, id, r.Serving); err != nil {
		return site.Candidate{}, err
	}
	if actor != "" {
		if err = s.recordPush(tx, item.ID, id, actor, mode); err != nil {
			return c, err
		}
	}
	if item.Config > 0 {
		if err = change(tx, "UPDATE candidates SET config=? WHERE job_id=?", item.Config, id); err != nil {
			return c, err
		}
	}
	if err = change(tx, `UPDATE site_policies SET latest_job=?
        WHERE site_id=? AND repository=? AND active_revision=? AND COALESCE(latest_job,'')=?`,
		id, item.ID, item.Repository, expected, item.Candidate.ID); err != nil {
		return c, err
	}
	if err = recordPromotion(tx, item, id, promotion); err != nil {
		return c, err
	}
	if only != "" {
		// It repeats the running release under another name.
		if err = keepVersion(tx, item.Active.ID, id); err != nil {
			return c, err
		}
	}
	return c, tx.Commit()
}

func candidateOp(only string) string {
	if only == "" {
		return "site.private"
	}
	return only + prepareSuffix
}

// AdvanceCandidate commits each observed result and its job step together.
// A ready candidate remains private and never increments active_revision.
func (s *Store) AdvanceCandidate(c *site.Candidate, next, platform, imageID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	release := c.ReleaseID
	switch next {
	case "creating":
		if c.Step != "pulling" || imageID == "" || platform == "" {
			return errors.New("missing verified image")
		}
		if err = availableForCandidate(tx, "", c.Image); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO releases(id,image,platform,image_id) VALUES(?,?,?,?)
            ON CONFLICT(image,platform) DO NOTHING`, uuid.NewString(), c.Image, platform, imageID); err != nil {
			return err
		}
		if err = tx.QueryRow("SELECT id FROM releases WHERE image=? AND platform=?", c.Image, platform).Scan(&release); err != nil {
			return err
		}
		if err = change(tx, "INSERT INTO local_images(job_id,image_id) VALUES(?,?)", c.ID, imageID); err != nil {
			return err
		}
	case "starting":
		if c.Step != "creating" || c.ContainerID == "" {
			return errors.New("missing container")
		}
	case "probing":
		if c.Step != "starting" || c.Port == 0 {
			return errors.New("missing binding")
		}
	case "ready":
		if c.Step != "probing" {
			return errors.New("candidate has not been probed")
		}
	case "removing":
		if !c.Open() {
			return errors.New("no candidate to remove")
		}
	case "failed", "discarded":
		if c.Step != "removing" {
			return errors.New("cleanup required")
		}
	default:
		return errors.New("invalid candidate step")
	}
	if err = change(tx, `UPDATE candidates SET release_id=NULLIF(?,''),container_id=NULLIF(?,''),port=NULLIF(?,0),failure=?
        WHERE job_id=? AND image=? AND EXISTS(SELECT 1 FROM site_policies p WHERE p.latest_job=candidates.job_id AND p.active_revision=candidates.expected_revision)`,
		release, c.ContainerID, c.Port, c.Failure, c.ID, c.Image); err != nil {
		return err
	}
	if next == "ready" && c.Runtime != "" {
		if err = change(tx, "UPDATE candidates SET runtime=? WHERE job_id=?", c.Runtime, c.ID); err != nil {
			return err
		}
	}
	if err = change(tx, `UPDATE jobs SET step=?,finished_at=CASE WHEN ? IN ('ready','failed','discarded') THEN CURRENT_TIMESTAMP END
        WHERE id=? AND operation IN ('site.private','site.cutover.prepare','site.publish.prepare','site.runtime.prepare','site.domain.prepare') AND step=?`, next, next, c.ID, c.Step); err != nil {
		return err
	}
	if next == "discarded" {
		if err = s.recordDiscard(tx, c.ID); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	c.Step, c.ReleaseID = next, release
	if next == "creating" {
		c.ImageID = imageID
	}
	return nil
}
