// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package activity

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrDraftChanged means that the draft was saved or discarded somewhere else,
// such as in a second browser tab.
var ErrDraftChanged = errors.New("draft_changed")

type Draft struct {
	// Number changes with every save and is never used twice for a site. It is
	// zero when the site never had a draft.
	Number   int64
	Document []byte
	Saved    time.Time
}

// Draft has no document when there is nothing to continue.
func (s *Store) Draft(site string) (Draft, error) {
	var d Draft
	var saved int64
	err := s.db.QueryRow("SELECT number,document,saved FROM drafts WHERE site_id=?", site).Scan(&d.Number, &d.Document, &saved)
	if errors.Is(err, sql.ErrNoRows) {
		return Draft{}, nil
	}
	d.Saved = time.Unix(saved, 0).UTC()
	return d, err
}

// SaveDraft replaces the draft with this number, and only that one. An empty
// document discards it. The new number starts from the clock, so a tab from
// before a lost file cannot match a new draft.
func (s *Store) SaveDraft(site string, number int64, document []byte, now time.Time) (int64, error) {
	if len(document) > MaxDraft {
		return 0, fmt.Errorf("a draft has at most %d bytes", MaxDraft)
	}
	if len(document) == 0 {
		document = nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var current int64
	err = tx.QueryRow("SELECT number FROM drafts WHERE site_id=?", site).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if current != number {
		return 0, ErrDraftChanged
	}
	next := max(current+1, now.UnixMilli())
	if _, err = tx.Exec(`INSERT INTO drafts(site_id,number,document,saved) VALUES(?,?,?,?)
 ON CONFLICT(site_id) DO UPDATE SET number=excluded.number,document=excluded.document,saved=excluded.saved`, site, next, document, now.Unix()); err != nil {
		return 0, err
	}
	return next, tx.Commit()
}
