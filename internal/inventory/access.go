// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// The two kinds of access secrets.
const (
	AccessGitHub   = "github"
	AccessComposer = "composer"
)

// AccessSecret is what is saved for an owner at GitHub or a host of Composer
// packages, without its token. A host without one only permits downloads.
type AccessSecret struct {
	ID, Kind, Name, Username, Saved string
	Token                           bool
}

// AccessSecrets lists them. An older inventory has none.
func (s *Store) AccessSecrets(ctx context.Context) ([]AccessSecret, error) {
	if ready, err := s.FilesReady(); err != nil || !ready {
		return nil, err
	}
	at := AccessScope("")
	rows, err := s.db.QueryContext(ctx, `SELECT id,kind,name,username,saved_at,
 EXISTS(SELECT 1 FROM secrets WHERE site=? AND environment=a.id AND name=?) FROM access_secrets a ORDER BY kind DESC,name`, at.Site, at.Name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []AccessSecret
	for rows.Next() {
		var a AccessSecret
		if err = rows.Scan(&a.ID, &a.Kind, &a.Name, &a.Username, &a.Saved, &a.Token); err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

// AccessFor finds the secret of an owner or a host. GitHub does not tell
// capital letters of an owner apart, and neither does a host name.
func AccessFor(list []AccessSecret, kind, name string) (found AccessSecret) {
	for _, a := range list {
		if a.Kind == kind && strings.EqualFold(a.Name, name) {
			return a
		}
	}
	return
}

// AddAccess saves a new one. The token is empty for a host that is only allowed.
func (s *Store) AddAccess(ctx context.Context, key []byte, a AccessSecret, token []byte) error {
	return s.changeAccess(ctx, func(tx *sql.Tx) error {
		var taken bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM access_secrets WHERE kind=? AND name=?)", a.Kind, a.Name).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return site.ErrConflict
		}
		if err := change(tx, "INSERT INTO access_secrets(id,kind,name,username) VALUES(?,?,?,?)", a.ID, a.Kind, a.Name, a.Username); err != nil {
			return err
		}
		return sealAccess(tx, key, a.ID, token)
	})
}

// ReplaceAccess keeps the owner or host, so that a new token can never go to
// another place.
func (s *Store) ReplaceAccess(ctx context.Context, key []byte, id, username string, token []byte) error {
	return s.changeAccess(ctx, func(tx *sql.Tx) error {
		if err := oneCredential(tx.Exec("UPDATE access_secrets SET username=?,saved_at=CURRENT_TIMESTAMP WHERE id=?", username, id)); err != nil {
			return err
		}
		if err := dropAccess(tx, id); err != nil {
			return err
		}
		return sealAccess(tx, key, id, token)
	})
}

// RemoveAccess takes the token with it.
func (s *Store) RemoveAccess(ctx context.Context, id string) error {
	return s.changeAccess(ctx, func(tx *sql.Tx) error {
		if err := oneCredential(tx.Exec("DELETE FROM access_secrets WHERE id=?", id)); err != nil {
			return err
		}
		return dropAccess(tx, id)
	})
}

func dropAccess(tx *sql.Tx, id string) error {
	at := AccessScope(id)
	_, err := tx.Exec("DELETE FROM secrets WHERE site=? AND environment=? AND name=?", at.Site, at.Environment, at.Name)
	return err
}

func sealAccess(tx *sql.Tx, key []byte, id string, token []byte) error {
	if len(token) == 0 {
		return nil
	}
	return sealToken(tx, key, AccessScope(id), id, token)
}

func (s *Store) changeAccess(ctx context.Context, run func(*sql.Tx) error) error {
	if ready, err := s.FilesReady(); err != nil {
		return err
	} else if !ready {
		return site.FilesUpgrade
	}
	return s.changeCredential(ctx, run)
}
