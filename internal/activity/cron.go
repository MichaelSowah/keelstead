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
func (s *Store) SiteRuns(site string, since, until time.Time, limit int) ([]Run, error) {
	return s.runs(runColumns+" WHERE site_id=? AND started>=? AND started<? ORDER BY started DESC,rowid DESC LIMIT ?", site, since.Unix(), until.Unix(), limit)
}
