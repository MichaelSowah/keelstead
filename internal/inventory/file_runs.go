// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// file_command_runs holds what the commands that create files did. They are no
// commands of a deployment, which run once and can change data: these run again
// whenever the folders per version are made anew. id names the container. job_id
// is the start of the version, or a job of its own, see BeginFiles. folders is
// the key of the folders per version that they filled.
const fileRunsSchema = `
CREATE TABLE file_command_runs(
 id TEXT PRIMARY KEY,
 job_id TEXT NOT NULL REFERENCES jobs(id),
 site_id TEXT NOT NULL REFERENCES sites(id),
 folders TEXT NOT NULL CHECK(length(folders)=64),
 number INTEGER NOT NULL CHECK(number BETWEEN 1 AND 10),
 command TEXT NOT NULL CHECK(length(CAST(command AS BLOB)) BETWEEN 1 AND 4096),
 state TEXT NOT NULL CHECK(state IN ('planned','started','ok','failed','timed_out','program_missing','unknown','skipped')),
 exit_code INTEGER CHECK(exit_code BETWEEN 0 AND 255),
 started_at TEXT, finished_at TEXT,
 output TEXT NOT NULL DEFAULT '' CHECK(length(CAST(output AS BLOB))<=65536),
 cut INTEGER NOT NULL DEFAULT 0 CHECK(cut IN (0,1)),
 UNIQUE(job_id,number),
 CHECK((state IN ('planned','skipped'))=(started_at IS NULL)),
 CHECK((state IN ('planned','started','skipped'))=(finished_at IS NULL))
) STRICT;
CREATE INDEX file_command_site ON file_command_runs(site_id);
`

const maxFileOutput = 64 << 10

// clearFileOutput drops the output of every run of a site but the newest one that
// failed, and one that is still open. The states and exit codes stay.
const clearFileOutput = `UPDATE file_command_runs SET output='',cut=0 WHERE site_id=?1 AND output<>'' AND job_id<>
 COALESCE((SELECT job_id FROM file_command_runs WHERE site_id=?1 AND state NOT IN ('planned','started','ok','skipped') ORDER BY rowid DESC LIMIT 1),'')
 AND NOT EXISTS(SELECT 1 FROM file_command_runs o JOIN jobs j ON j.id=o.job_id
  WHERE o.job_id=file_command_runs.job_id AND o.state IN ('planned','started') AND j.finished_at IS NULL)`

// FileRun is one command that creates files, in one run of all of them. States
// are those of a command step, and StepMissing. Exit is nil without a status.
type FileRun struct {
	Job, Folders, Command, State string
	Number                       int
	Exit                         *int
	Started, Finished            string
	Output                       string
	Cut                          bool
}

// PlanFileRuns records all commands of an open job before the first one starts.
func (s *Store) PlanFileRuns(siteID, job, folders string, list []site.NumberedCommand) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, c := range list {
		if err = change(tx, `INSERT INTO file_command_runs(id,job_id,site_id,folders,number,command,state)
 SELECT ?,id,target,?,?,?,'planned' FROM jobs WHERE id=? AND target=? AND finished_at IS NULL`, uuid.NewString(), folders, c.Number, c.Text, job, siteID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// BeginFileRun commits that a command starts, before its container exists, and
// returns the ID of that container. Each one needs all before it to end well.
func (s *Store) BeginFileRun(job string, number int) (id string, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if err = change(tx, `UPDATE file_command_runs SET state='started',started_at=CURRENT_TIMESTAMP WHERE job_id=?1 AND number=?2 AND state='planned'
 AND EXISTS(SELECT 1 FROM jobs WHERE id=?1 AND finished_at IS NULL)
 AND NOT EXISTS(SELECT 1 FROM file_command_runs o WHERE o.job_id=?1 AND o.number<?2 AND o.state<>'ok')`, job, number); err != nil {
		return "", errStepOrder
	}
	if err = tx.QueryRow("SELECT id FROM file_command_runs WHERE job_id=? AND number=?", job, number).Scan(&id); err != nil {
		return "", err
	}
	return id, tx.Commit()
}

// FinishFileRun records the end of a command with its output. Exit is -1 when it
// is not known. After an end that is not good the others are skipped.
func (s *Store) FinishFileRun(id, state string, exit int, output string, cut bool) error {
	output = strings.ToValidUTF8(output, "?")
	if len(output) > maxFileOutput {
		from := len(output) - maxFileOutput
		for !utf8.RuneStart(output[from]) {
			from++
		}
		output, cut = output[from:], true
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, "UPDATE file_command_runs SET state=?,exit_code=?,output=?,cut=?,finished_at=CURRENT_TIMESTAMP WHERE id=? AND state='started'",
		state, sql.NullInt64{Int64: int64(exit), Valid: exit >= 0}, output, cut, id); err != nil {
		return errors.Join(errStepOpen, err)
	}
	if state != StepOK {
		if _, err = tx.Exec("UPDATE file_command_runs SET state='skipped' WHERE state='planned' AND job_id=(SELECT job_id FROM file_command_runs WHERE id=?)", id); err != nil {
			return err
		}
	}
	var siteID string
	if err = tx.QueryRow("SELECT site_id FROM file_command_runs WHERE id=?", id).Scan(&siteID); err != nil {
		return err
	}
	if _, err = tx.Exec(clearFileOutput, siteID); err != nil {
		return err
	}
	return tx.Commit()
}

// FailedFolders returns the key of the folders whose commands did not all end
// well in the newest run of the site, if that run was for these files and this
// image. Otherwise it is empty. A job of its own does not say what it was for,
// but the key does: it is made of all that.
func (s *Store) FailedFolders(siteID string, c site.Candidate) (key string, err error) {
	if ready, err := s.FilesReady(); err != nil || !ready {
		return "", err
	}
	err = s.db.QueryRow(`SELECT r.folders FROM file_command_runs r JOIN jobs j ON j.id=r.job_id
 LEFT JOIN release_files f ON f.job_id=r.job_id LEFT JOIN candidates c ON c.job_id=r.job_id
 WHERE r.job_id=(SELECT job_id FROM file_command_runs WHERE site_id=?1 ORDER BY rowid DESC LIMIT 1)
 AND j.finished_at IS NOT NULL AND r.state<>'ok'
 AND (j.operation=?5 OR f.files=?2 AND f.commands=?3 AND c.image=?4) LIMIT 1`,
		siteID, c.Tree.Files, c.Tree.Commands, c.Image, filesOp).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

// FileRuns returns the commands of a job in their order. What a stopped program
// left open has no known end.
func (s *Store) FileRuns(job string) ([]FileRun, error) {
	return s.fileRuns("r.job_id=?", job)
}

// RequestFileRuns returns those of all jobs of a request, the oldest first.
func (s *Store) RequestFileRuns(request string) ([]FileRun, error) {
	return s.fileRuns("j.request_id=?", request)
}

func (s *Store) fileRuns(where, id string) (list []FileRun, err error) {
	if ready, err := s.FilesReady(); err != nil || !ready {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT r.job_id,r.folders,r.command,CASE WHEN j.finished_at IS NULL THEN r.state WHEN r.state='started' THEN 'unknown' WHEN r.state='planned' THEN 'skipped' ELSE r.state END,
 r.number,r.exit_code,COALESCE(r.started_at,''),COALESCE(r.finished_at,''),r.output,r.cut
 FROM file_command_runs r JOIN jobs j ON j.id=r.job_id WHERE `+where+` ORDER BY r.rowid`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r FileRun
		if err = rows.Scan(&r.Job, &r.Folders, &r.Command, &r.State, &r.Number, &r.Exit, &r.Started, &r.Finished, &r.Output, &r.Cut); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}
