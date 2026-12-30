// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

// The states of a file in the trash. Arriving and leaving are only there while
// it moves, see protectionSchema.
const (
	TrashArriving = "arriving"
	TrashKept     = "kept"
	TrashLeaving  = "leaving"
)

// Trashed is one file or folder in the trash of a site. Its name there is ID.
type Trashed struct {
	ID, Site, Place string
	Path            string // Any bytes.
	Directory       bool
	Size            int64
	Reason, State   string
	Deleted         time.Time
}

const trashTime = "2006-01-02 15:04:05"

// Trash lists the trash of a site, the last one first.
func (s *Store) Trash(ctx context.Context, id string) (out []Trashed, err error) {
	if ready, e := s.ProtectionReady(); e != nil || !ready {
		return nil, e
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,site_id,place,path,directory,size,reason,state,deleted_at FROM trash WHERE site_id=? ORDER BY deleted_at DESC,id", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t Trashed
		var path []byte
		var at string
		if err = rows.Scan(&t.ID, &t.Site, &t.Place, &path, &t.Directory, &t.Size, &t.Reason, &t.State, &at); err != nil {
			return nil, err
		}
		if t.Deleted, err = time.Parse(trashTime, at); err != nil {
			return nil, err
		}
		t.Path = string(path)
		out = append(out, t)
	}
	return out, rows.Err()
}

// AddTrash records files that are about to move there. A retired site gets none.
func (s *Store) AddTrash(ctx context.Context, item site.Site, list []Trashed) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = protectionReady(tx); err != nil {
		return err
	}
	var online bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sites WHERE id=? AND domain NOT LIKE '@%')", item.ID).Scan(&online); err != nil {
		return err
	}
	if !online {
		return site.ErrMissing
	}
	for _, t := range list {
		if err = change(tx, "INSERT INTO trash(id,site_id,place,path,directory,size,reason,state) VALUES(?,?,?,?,?,?,?,'arriving')", t.ID, item.ID, t.Place, []byte(t.Path), t.Directory, t.Size, t.Reason); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MarkTrash says how far files are on their way.
func (s *Store) MarkTrash(ctx context.Context, state string, ids ...string) error {
	return s.eachTrash(ctx, ids, "UPDATE trash SET state=?2 WHERE id=?1", state)
}

// ForgetTrash removes the rows of files that are gone.
func (s *Store) ForgetTrash(ctx context.Context, ids ...string) error {
	return s.eachTrash(ctx, ids, "DELETE FROM trash WHERE id=?1")
}

func (s *Store) eachTrash(ctx context.Context, ids []string, query string, more ...any) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err = tx.Exec(query, append([]any{id}, more...)...); err != nil {
			return err
		}
	}
	return tx.Commit()
}
