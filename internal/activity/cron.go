// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package activity

import "time"

// SkipStart turns a recorded run whose container was never made into a start
// that did not happen. Its minute stays taken.
func (s *Store) SkipStart(id, reason string, now time.Time) error {
	_, err := s.db.Exec("UPDATE runs SET state='skipped',reason=?,started=NULL,finished=? WHERE id=? AND state='running'", reason, now.Unix(), id)
	return err
}

// DropStart removes such a run, so that the same start can be tried again.
func (s *Store) DropStart(id string) error {
	_, err := s.db.Exec("DELETE FROM runs WHERE id=? AND state='running'", id)
	return err
}

// StopRun writes down that a run is being stopped, and why, before its
// container gets the signal. Whoever sees the end of it reads the reason. It
// reports false if the run is over.
func (s *Store) StopRun(id, reason string) (bool, error) {
	res, err := s.db.Exec("UPDATE runs SET reason=? WHERE id=? AND state='running'", reason, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Run returns one run, or false.
func (s *Store) Run(id string) (Run, bool, error) {
	list, err := s.runs(runColumns+" WHERE id=?", id)
	if err != nil || len(list) == 0 {
		return Run{}, false, err
	}
	return list[0], true, nil
}

// SiteRuns lists the runs of a site that started in a period, the latest
// first.
func (s *Store) SiteRuns(site string, since, until time.Time) ([]Run, error) {
	return s.runs(runColumns+" WHERE site_id=?1 AND coalesce(started,due)>=?2 AND coalesce(started,due)<?3 ORDER BY coalesce(started,due) DESC,rowid DESC", site, since.Unix(), until.Unix())
}

// At is when a run started, or when a skipped one was due.
func (r Run) At() time.Time {
	if r.Started.IsZero() {
		return r.Due.UTC().Truncate(time.Second)
	}
	return r.Started.UTC().Truncate(time.Second)
}

// LastRun returns the latest run of a job, or false.
func (s *Store) LastRun(job string) (Run, bool, error) {
	list, err := s.runs(runColumns+" WHERE job_id=? ORDER BY due DESC,rowid DESC LIMIT 1", job)
	if err != nil || len(list) == 0 {
		return Run{}, false, err
	}
	return list[0], true, nil
}

// Failures is how many failed runs in a row need attention.
const Failures = 3

// FailingJobs lists the jobs whose latest runs all failed. A run that was
// skipped, stopped or interrupted says nothing about the job.
func (s *Store) FailingJobs() (map[string]bool, error) {
	list, err := s.words(`SELECT job_id FROM (SELECT job_id,state,row_number() OVER (PARTITION BY job_id ORDER BY due DESC,rowid DESC) n
 FROM runs WHERE state IN ('ok','failed','timed_out')) WHERE n<=?1 GROUP BY job_id HAVING count(*)=?1 AND sum(state='ok')=0`, Failures)
	out := map[string]bool{}
	for _, id := range list {
		out[id] = true
	}
	return out, err
}

// Jobs lists the jobs of a site that have a history.
func (s *Store) Jobs(site string) ([]string, error) {
	return s.words("SELECT DISTINCT job_id FROM runs WHERE site_id=?", site)
}

func (s *Store) words(query string, args ...any) (out []string, err error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var word string
		if err = rows.Scan(&word); err != nil {
			return nil, err
		}
		out = append(out, word)
	}
	return out, rows.Err()
}
