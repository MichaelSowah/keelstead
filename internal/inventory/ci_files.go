// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
)

// States of files from CI.
const (
	CIFilesRunning = "running"
	CIFilesDone    = "done"
	CIFilesFailed  = "failed"
)

// CIFiles are files that CI sent completely. Expected is the revision of the
// site that the sender saw, Revision the commit it names, and Job the version
// that was made from them.
type CIFiles struct {
	ID, SiteID, Fingerprint string
	Expected                int64
	Revision, SHA256        string
	State, Reason, Job      string
}

// BeginCIFiles records them, unless the key was stopped meanwhile.
func (s *Store) BeginCIFiles(v CIFiles) error {
	return s.changeCI(func(tx *sql.Tx) error {
		if err := useCIKey(tx, v.SiteID, v.Fingerprint); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM ci_files WHERE site_id=? AND fingerprint=? AND job_id IS NULL", v.SiteID, v.Fingerprint); err != nil {
			return err
		}
		return change(tx, "INSERT INTO ci_files(id,site_id,fingerprint,expected_revision,revision,sha256,state) VALUES(?,?,?,?,?,?,'running')",
			v.ID, v.SiteID, v.Fingerprint, v.Expected, v.Revision, v.SHA256)
	})
}

// EndCIFiles records the version that is online now, or the reason why there is
// none. If the site was deleted meanwhile, there is nothing to record.
func (s *Store) EndCIFiles(id, job, reason string) error {
	return s.changeCI(func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE ci_files SET state=CASE ?3 WHEN '' THEN 'done' ELSE 'failed' END,reason=?3,job_id=COALESCE(NULLIF(?2,''),job_id) WHERE id=?1`, id, job, reason)
		return err
	})
}

// LastCIFiles returns the newest of one key, or nothing.
func (s *Store) LastCIFiles(siteID, fingerprint string) (v CIFiles, err error) {
	if ready, e := s.CIReady(); e != nil || !ready {
		return v, e
	}
	err = s.db.QueryRow(`SELECT id,site_id,fingerprint,expected_revision,revision,sha256,state,reason,COALESCE(job_id,'') FROM ci_files
 WHERE site_id=? AND fingerprint=? ORDER BY rowid DESC LIMIT 1`, siteID, fingerprint).Scan(&v.ID, &v.SiteID, &v.Fingerprint, &v.Expected, &v.Revision, &v.SHA256, &v.State, &v.Reason, &v.Job)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

// CIFilesOf returns the SHA-256 of what CI sent for a version, or nothing.
func (s *Store) CIFilesOf(job string) (sum string, err error) {
	if ready, e := s.CIReady(); e != nil || !ready {
		return "", e
	}
	err = s.db.QueryRow("SELECT COALESCE((SELECT sha256 FROM ci_files WHERE job_id=?),'')", job).Scan(&sum)
	return sum, err
}
