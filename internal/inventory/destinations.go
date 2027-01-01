// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"

	"github.com/keelstead/keelstead/internal/site"
)

// ErrServerSchema refuses what an older inventory cannot keep.
var ErrServerSchema = errors.New("destinations, limits and server details need inventory schema 40")

// ErrInUse refuses to remove a destination that a schedule uses.
var ErrInUse = errors.New("a backup schedule uses this destination")

// Destination is a place for backups outside this server. Settings is JSON and
// has no secret. Keep is a number of days, and 0 deletes nothing there.
type Destination struct {
	ID, Name, Kind, Settings string
	Keep                     int
	Changed                  string
}

// Destinations lists them by name. An older inventory has none.
func (s *Store) Destinations() (list []Destination, err error) {
	if ready, err := s.ServerReady(); err != nil || !ready {
		return nil, err
	}
	rows, err := s.db.Query("SELECT id,name,kind,settings,coalesce(keep_days,0),changed_at FROM destinations ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d Destination
		if err = rows.Scan(&d.ID, &d.Name, &d.Kind, &d.Settings, &d.Keep, &d.Changed); err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

// Destination finds one, or says that it is missing.
func (s *Store) Destination(id string) (Destination, error) {
	list, err := s.Destinations()
	if err != nil {
		return Destination{}, err
	}
	for _, d := range list {
		if d.ID == id {
			return d, nil
		}
	}
	return Destination{}, site.ErrMissing
}

func (s *Store) changeServer(ctx context.Context, run func(*sql.Tx) error) error {
	if ready, err := s.ServerReady(); err != nil {
		return err
	} else if !ready {
		return s.TooOld(ErrServerSchema)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = run(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func destinationTaken(tx *sql.Tx, d Destination) error {
	var taken bool
	err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM destinations WHERE name=? AND id<>?)", d.Name, d.ID).Scan(&taken)
	if err == nil && taken {
		err = site.ErrConflict
	}
	return err
}

// AddDestination saves one together with its secret. Without a secret it signs
// in with the key of this server.
func (s *Store) AddDestination(ctx context.Context, key []byte, d Destination, secret []byte) error {
	return s.changeServer(ctx, func(tx *sql.Tx) error {
		if err := destinationTaken(tx, d); err != nil {
			return err
		}
		if err := change(tx, "INSERT INTO destinations(id,name,kind,settings,keep_days) VALUES(?,?,?,?,nullif(?,0))", d.ID, d.Name, d.Kind, d.Settings, d.Keep); err != nil {
			return err
		}
		return sealDestination(tx, key, d.ID, secret)
	})
}

func sealDestination(tx *sql.Tx, key []byte, id string, secret []byte) error {
	if len(secret) == 0 {
		return nil
	}
	return sealToken(tx, key, DestinationScope(id), id, secret)
}

func dropDestination(tx *sql.Tx, id string) error {
	at := DestinationScope(id)
	_, err := tx.Exec("DELETE FROM secrets WHERE site=? AND environment=? AND name=?", at.Site, at.Environment, at.Name)
	return err
}

// ReplaceDestination saves the form again with the secret that goes with it.
// moved says that it is another place now. The copies at the old one stay there,
// and Keelstead forgets them.
func (s *Store) ReplaceDestination(ctx context.Context, key []byte, d Destination, secret []byte, moved bool) error {
	return s.changeServer(ctx, func(tx *sql.Tx) error {
		if err := destinationTaken(tx, d); err != nil {
			return err
		}
		if err := oneCredential(tx.Exec("UPDATE destinations SET name=?,kind=?,settings=?,keep_days=nullif(?,0),changed_at=CURRENT_TIMESTAMP WHERE id=?", d.Name, d.Kind, d.Settings, d.Keep, d.ID)); err != nil {
			return err
		}
		if moved {
			if _, err := tx.Exec("DELETE FROM remote_copies WHERE destination_id=?", d.ID); err != nil {
				return err
			}
		}
		if err := dropDestination(tx, d.ID); err != nil {
			return err
		}
		return sealDestination(tx, key, d.ID, secret)
	})
}

// RemoveDestination takes the secret with it. The copies there stay.
func (s *Store) RemoveDestination(ctx context.Context, id string) error {
	return s.changeServer(ctx, func(tx *sql.Tx) error {
		var used bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM schedule_destinations WHERE destination_id=?)", id).Scan(&used); err != nil {
			return err
		}
		if used {
			return ErrInUse
		}
		if _, err := tx.Exec("DELETE FROM remote_copies WHERE destination_id=?", id); err != nil {
			return err
		}
		if err := oneCredential(tx.Exec("DELETE FROM destinations WHERE id=?", id)); err != nil {
			return err
		}
		return dropDestination(tx, id)
	})
}

// The states of a copy.
const (
	CopySending = "sending"
	CopyKept    = "kept"
	CopyLeaving = "leaving"
)

// RemoteCopy is a backup that Keelstead sent to a saved destination. Sent is in
// UTC as SQLite writes it.
type RemoteCopy struct {
	Destination, Backup, Schedule, Scope string
	Size                                 int64
	State, Upload, Sent                  string
}

// RemoteCopies lists the copies at one destination, the one sent last first, also
// if the clock was wrong in between. Without an ID it lists those of all.
func (s *Store) RemoteCopies(destination string) (list []RemoteCopy, err error) {
	if ready, err := s.ServerReady(); err != nil || !ready {
		return nil, err
	}
	rows, err := s.db.Query("SELECT destination_id,backup_id,schedule_id,scope,size,state,upload,sent_at FROM remote_copies WHERE ?1 IN ('',destination_id) ORDER BY rowid DESC", destination)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c RemoteCopy
		if err = rows.Scan(&c.Destination, &c.Backup, &c.Schedule, &c.Scope, &c.Size, &c.State, &c.Upload, &c.Sent); err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// StartCopy notes a copy before anything is sent. again is true if an earlier
// one did not finish. One that is there already stays as it is.
func (s *Store) StartCopy(ctx context.Context, c RemoteCopy) (again bool, err error) {
	err = s.changeServer(ctx, func(tx *sql.Tx) error {
		var state string
		err := tx.QueryRow("SELECT state FROM remote_copies WHERE destination_id=? AND backup_id=?", c.Destination, c.Backup).Scan(&state)
		if err == nil {
			again = state != CopyKept
			if again {
				_, err = tx.Exec("UPDATE remote_copies SET state='sending' WHERE destination_id=? AND backup_id=?", c.Destination, c.Backup)
			}
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		return change(tx, "INSERT INTO remote_copies(destination_id,backup_id,schedule_id,scope,size,state) VALUES(?,?,?,?,?,'sending')", c.Destination, c.Backup, c.Schedule, c.Scope, c.Size)
	})
	return again, err
}

// NoteUpload keeps the number of an upload in parts until it has ended.
func (s *Store) NoteUpload(ctx context.Context, destination, backup, upload string) error {
	return s.changeServer(ctx, func(tx *sql.Tx) error {
		return change(tx, "UPDATE remote_copies SET upload=? WHERE destination_id=? AND backup_id=?", upload, destination, backup)
	})
}

// KeepCopy notes that every byte was read back.
func (s *Store) KeepCopy(ctx context.Context, destination, backup string) error {
	return s.changeServer(ctx, func(tx *sql.Tx) error {
		return change(tx, `UPDATE remote_copies SET sent_at=CASE state WHEN 'kept' THEN sent_at ELSE CURRENT_TIMESTAMP END,state='kept',upload=''
 WHERE destination_id=? AND backup_id=?`, destination, backup)
	})
}

// LeaveCopies notes what is going to be deleted, before the first request.
func (s *Store) LeaveCopies(ctx context.Context, destination string, backups []string) error {
	return s.changeServer(ctx, func(tx *sql.Tx) error {
		for _, id := range backups {
			if err := change(tx, "UPDATE remote_copies SET state='leaving' WHERE destination_id=? AND backup_id=?", destination, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// ForgetCopy comes after the files are gone.
func (s *Store) ForgetCopy(ctx context.Context, destination, backup string) error {
	return s.changeServer(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM remote_copies WHERE destination_id=? AND backup_id=?", destination, backup)
		return err
	})
}
