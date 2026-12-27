// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package activity

import (
	"database/sql"
	"errors"
	"time"
)

// Output is the end of what a command printed. The caller has already masked
// secrets. Cut is set when an earlier part was left out.
type Output struct {
	Body  []byte
	Cut   bool
	Saved time.Time
}

// SaveOutput keeps the output of a run or of a command of a deployment under
// the ID of its job. A repeated save after an interruption replaces the first.
func (s *Store) SaveOutput(id, site string, o Output, now time.Time) error {
	if len(o.Body) > MaxOutput {
		o.Body, o.Cut = o.Body[len(o.Body)-MaxOutput:], true
	}
	if o.Body == nil {
		o.Body = []byte{}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM outputs WHERE saved<?", now.Add(-Kept).Unix()); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO outputs(id,site_id,body,cut,saved) VALUES(?,?,?,?,?)", id, site, o.Body, o.Cut, now.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// Output reports false when nothing is kept. An old one counts as gone, also
// before the next save removes it.
func (s *Store) Output(id, site string, now time.Time) (o Output, found bool, err error) {
	var saved int64
	err = s.db.QueryRow("SELECT body,cut,saved FROM outputs WHERE id=? AND site_id=? AND saved>=?", id, site, now.Add(-Kept).Unix()).Scan(&o.Body, &o.Cut, &saved)
	if errors.Is(err, sql.ErrNoRows) {
		return Output{}, false, nil
	}
	o.Saved = time.Unix(saved, 0).UTC()
	return o, err == nil, err
}
