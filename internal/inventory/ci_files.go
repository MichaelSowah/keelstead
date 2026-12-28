// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"

	"github.com/keelstead/keelstead/internal/site"
)

// States of files from CI.
const (
	CIFilesRunning = "running"
	CIFilesDone    = "done"
	CIFilesFailed  = "failed"
)

// keptCIFiles is how many of a site stay that never got a version.
const keptCIFiles = 25

// CIFiles is what CI sent: complete files with the commit that the sender names
// as Revision, or an Image for a job of the agent. Expected is the revision of
// the site that the sender saw, and Job the version that was made from it.
type CIFiles struct {
	ID, SiteID, Fingerprint string
	Expected                int64
	Revision, SHA256, Image string
	State, Reason, Job      string
	Code, Command, Created  string
	// Handed says that the agent may have a job for it.
	Handed bool
	// Copy says that the site is a staging copy, also after its deletion.
	Copy bool
}

// CIEnd is what became of it. Without a Reason, Job is the version online.
type CIEnd struct{ Job, Reason, Code, Command string }

// BeginCIFiles records it, unless the key was stopped meanwhile. What this key
// sent before has no process and no job any more.
func (s *Store) BeginCIFiles(v CIFiles) error {
	return s.changeCI(func(tx *sql.Tx) error {
		if err := useCIKey(tx, v.SiteID, v.Fingerprint); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE ci_files SET state='failed',reason='interrupted' WHERE site_id=? AND fingerprint=? AND state='running'", v.SiteID, v.Fingerprint); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM ci_files WHERE site_id=?1 AND job_id IS NULL AND state='failed' AND rowid NOT IN (
 SELECT rowid FROM ci_files WHERE site_id=?1 AND job_id IS NULL AND state='failed' ORDER BY rowid DESC LIMIT ?2)`, v.SiteID, keptCIFiles); err != nil {
			return err
		}
		return change(tx, "INSERT INTO ci_files(id,site_id,fingerprint,expected_revision,revision,sha256,image,state) VALUES(?,?,?,?,?,?,?,'running')",
			v.ID, v.SiteID, v.Fingerprint, v.Expected, v.Revision, v.SHA256, v.Image)
	})
}

// HandCIFiles records that the agent is asked for its job now. The sender may
// lose the answer, and then only the agent knows.
func (s *Store) HandCIFiles(id string) error {
	return s.changeCI(func(tx *sql.Tx) error {
		return change(tx, "UPDATE ci_files SET handed=1 WHERE id=? AND state='running'", id)
	})
}

// EndCIFiles records the end once. If the site was deleted meanwhile, there is
// nothing to record.
func (s *Store) EndCIFiles(id string, e CIEnd) error {
	_, err := s.endCIFiles(id, e, "")
	return err
}

// DropCIFiles records it only if no job began with this, and reports if it did
// so. Its job refuses from then on, should it still come.
func (s *Store) DropCIFiles(id string, e CIEnd) (bool, error) {
	return s.endCIFiles(id, e, " AND NOT EXISTS(SELECT 1 FROM request_journal WHERE id=?1)")
}

func (s *Store) endCIFiles(id string, e CIEnd, unless string) (done bool, err error) {
	err = s.changeCI(func(tx *sql.Tx) error {
		r, err := tx.Exec(`UPDATE ci_files SET state=CASE ?3 WHEN '' THEN 'done' ELSE 'failed' END,reason=?3,job_id=COALESCE(NULLIF(?2,''),job_id),code=?4,command=?5
 WHERE id=?1 AND state='running'`+unless, id, e.Job, e.Reason, e.Code, e.Command)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		done = n > 0
		return err
	})
	return done && err == nil, err
}

// BeginCIRelease is BeginRelease for a job of CI. The request of the job is what
// CI sent, so status finds the version of it, also after a kill.
func (s *Store) BeginCIRelease(item site.Site, r site.Release, expected int64, actor, mode string) (site.Candidate, error) {
	if err := s.Upgrade(); err != nil {
		return site.Candidate{}, err
	}
	if actor == "" || s.request == "" {
		return site.Candidate{}, errors.New("missing CI identity")
	}
	return s.beginCandidate(item, r, expected, actor, mode, "", nil)
}

const ciFilesColumns = `SELECT id,site_id,fingerprint,expected_revision,revision,sha256,image,state,reason,COALESCE(job_id,''),code,command,created_at,handed,
 EXISTS(SELECT 1 FROM environments e WHERE e.id=ci_files.site_id AND e.name='staging') FROM ci_files`

func (s *Store) sentByCI(where string, args ...any) (list []CIFiles, err error) {
	if ready, e := s.CIReady(); e != nil || !ready {
		return nil, e
	}
	rows, err := s.db.Query(ciFilesColumns+" WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v CIFiles
		if err = rows.Scan(&v.ID, &v.SiteID, &v.Fingerprint, &v.Expected, &v.Revision, &v.SHA256, &v.Image, &v.State, &v.Reason, &v.Job, &v.Code, &v.Command, &v.Created, &v.Handed, &v.Copy); err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}

func (s *Store) oneSentByCI(where string, args ...any) (v CIFiles, err error) {
	list, err := s.sentByCI(where, args...)
	if len(list) > 0 {
		v = list[0]
	}
	return v, err
}

// LastCIFiles returns the newest of one key, or nothing.
func (s *Store) LastCIFiles(siteID, fingerprint string) (CIFiles, error) {
	return s.oneSentByCI("site_id=? AND fingerprint=? ORDER BY rowid DESC LIMIT 1", siteID, fingerprint)
}

// NewestCIFiles returns the newest of all keys of a site, or nothing.
func (s *Store) NewestCIFiles(siteID string) (CIFiles, error) {
	return s.oneSentByCI("site_id=? ORDER BY rowid DESC LIMIT 1", siteID)
}

// SentByCI finds what belongs to a job of the agent, or nothing.
func (s *Store) SentByCI(id string) (CIFiles, error) { return s.oneSentByCI("id=?", id) }

// RunningCIFiles are those of a site without a recorded end, the oldest first.
func (s *Store) RunningCIFiles(siteID string) ([]CIFiles, error) {
	return s.sentByCI("site_id=? AND state='running' ORDER BY rowid", siteID)
}

// CIFilesOf returns the SHA-256 of what CI sent for a version, or nothing. New
// settings, a restart or a promotion make another version of the same files. It
// has the same commit, and its files came to this site or its staging copy.
func (s *Store) CIFilesOf(job string) (sum string, err error) {
	if ready, e := s.CIReady(); e != nil || !ready {
		return "", e
	}
	err = s.db.QueryRow(`SELECT COALESCE((SELECT sha256 FROM ci_files WHERE job_id=?1),(
 SELECT f.sha256 FROM release_files v JOIN candidates c ON c.job_id=v.job_id JOIN environments e ON e.id=c.site_id
 JOIN release_files r ON r.files=v.files AND r.origin=v.origin AND r.revision=v.revision
 JOIN ci_files f ON f.job_id=r.job_id JOIN environments o ON o.id=f.site_id AND o.application_id=e.application_id
 WHERE v.job_id=?1 ORDER BY f.rowid DESC LIMIT 1),'')`, job).Scan(&sum)
	return sum, err
}
