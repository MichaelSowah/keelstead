// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package activity

import (
	"database/sql"
	"errors"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// ErrRecorded means that this job already runs, or that this start was already
// recorded. Nothing may be started then.
var ErrRecorded = errors.New("this run is already recorded")

// Run is one run of a scheduled job.
type Run struct {
	ID, Job, Site string
	Due           time.Time
	Manual        bool
	// State is running, ok, failed, timed_out, skipped, stopped or interrupted.
	// Reason is a fixed code, such as why a run was skipped.
	State, Reason string
	// Exit is -1 when there is no exit status.
	Exit              int
	Started, Finished time.Time
}

// BeginRun records a run before its container starts. The table refuses a
// second run of the job, and a second run for the same minute.
func (s *Store) BeginRun(r Run) error {
	return s.addRun(r, "running", "", r.Started.Unix(), nil)
}

// SkipRun records a start that did not happen.
func (s *Store) SkipRun(r Run, reason string, now time.Time) error {
	return s.addRun(r, "skipped", reason, nil, now.Unix())
}

func (s *Store) addRun(r Run, state, reason string, started, finished any) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec("INSERT INTO runs(id,job_id,site_id,due,manual,state,reason,started,finished) VALUES(?,?,?,?,?,?,?,?,?)",
		r.ID, r.Job, r.Site, r.Due.Unix(), r.Manual, state, reason, started, finished)
	var e *sqlite.Error
	if errors.As(err, &e) && (e.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE || e.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY) {
		return ErrRecorded
	}
	if err != nil {
		return err
	}
	// The oldest runs leave with their output. A run in progress always stays.
	const old = "SELECT id FROM runs WHERE job_id=? AND state<>'running'" + latest + " LIMIT -1 OFFSET ?"
	for _, q := range []string{"DELETE FROM outputs WHERE id IN (" + old + ")", "DELETE FROM runs WHERE id IN (" + old + ")"} {
		if _, err = tx.Exec(q, r.Job, Runs); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// EndRun records how a run ended, once. An exit status below zero is unknown.
func (s *Store) EndRun(id, state, reason string, exit int, now time.Time) error {
	var code any
	if exit >= 0 {
		code = exit
	}
	res, err := s.db.Exec("UPDATE runs SET state=?,reason=?,exit_code=?,finished=? WHERE id=? AND state='running'", state, reason, code, now.Unix(), id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("this run is not in progress")
	}
	return nil
}

// latest sorts by the order in which the runs were recorded. The time when a
// run was due does not tell it, because the clock can go back.
const latest = " ORDER BY rowid DESC"

const runColumns = "SELECT id,job_id,site_id,due,manual,state,reason,coalesce(exit_code,-1),started,finished FROM runs"

// OpenRuns lists what was in progress, for a repair after a restart.
func (s *Store) OpenRuns() ([]Run, error) {
	return s.runs(runColumns + " WHERE state='running' ORDER BY due,rowid")
}

// JobRuns lists the kept runs of a job, the latest first.
func (s *Store) JobRuns(job string) ([]Run, error) {
	return s.runs(runColumns+" WHERE job_id=?"+latest, job)
}

func (s *Store) runs(query string, args ...any) ([]Run, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var r Run
		var due int64
		var started, finished sql.NullInt64
		if err = rows.Scan(&r.ID, &r.Job, &r.Site, &due, &r.Manual, &r.State, &r.Reason, &r.Exit, &started, &finished); err != nil {
			return nil, err
		}
		r.Due = time.Unix(due, 0).UTC()
		if started.Valid {
			r.Started = time.Unix(started.Int64, 0).UTC()
		}
		if finished.Valid {
			r.Finished = time.Unix(finished.Int64, 0).UTC()
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ForgetJob removes the history of a scheduled job with the job.
func (s *Store) ForgetJob(job string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{"DELETE FROM outputs WHERE id IN (SELECT id FROM runs WHERE job_id=?)", "DELETE FROM runs WHERE job_id=?"} {
		if _, err = tx.Exec(q, job); err != nil {
			return err
		}
	}
	return tx.Commit()
}
