// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// The two kinds of access secrets.
const (
	AccessGitHub   = "github"
	AccessComposer = "composer"
)

// AccessOK is the result of a token that GitHub accepted. Any other result is
// the code of its refusal.
const AccessOK = "ok"

// AccessSecret is what is saved for an owner at GitHub or a host of Composer
// packages, without its user name and token. A host without a token only
// permits downloads.
type AccessSecret struct {
	ID, Kind, Name, Saved string
	Token                 bool
	// Checked and Result are empty until somebody asked GitHub. Nobody can ask
	// a package host.
	Checked, Result string
	// Sites needed this package host for their last finished check.
	Sites []string
}

// AccessSecrets lists them. An older inventory has none.
func (s *Store) AccessSecrets(ctx context.Context) ([]AccessSecret, error) {
	if ready, err := s.FilesReady(); err != nil || !ready {
		return nil, err
	}
	at := AccessScope("")
	rows, err := s.db.QueryContext(ctx, `SELECT id,kind,name,saved_at,COALESCE(checked_at,''),COALESCE(result,''),
 COALESCE((SELECT group_concat(site_id,' ') FROM access_uses WHERE access_id=a.id),''),
 EXISTS(SELECT 1 FROM secrets WHERE site=? AND environment=a.id AND name=?) FROM access_secrets a ORDER BY kind DESC,name`, at.Site, at.Name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []AccessSecret
	for rows.Next() {
		var a AccessSecret
		var sites string
		if err = rows.Scan(&a.ID, &a.Kind, &a.Name, &a.Saved, &a.Checked, &a.Result, &sites, &a.Token); err != nil {
			return nil, err
		}
		a.Sites = strings.Fields(sites)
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

// AccessLogin decrypts the user name and the token of an access secret that has
// one. The caller clears the token.
func (s *Store) AccessLogin(key []byte, id string) (user string, token []byte, err error) {
	raw, err := s.Secret(key, AccessScope(id))
	if err != nil {
		return "", nil, err
	}
	name, token, ok := bytes.Cut(raw, []byte("\n"))
	if !ok || len(token) == 0 {
		clear(raw)
		return "", nil, errors.New("invalid access secret")
	}
	return string(name), token, nil
}

// AddAccess saves a new one. The token is empty for a host that is only allowed.
// GitHub has accepted its token before.
func (s *Store) AddAccess(ctx context.Context, key []byte, a AccessSecret, user string, token []byte) error {
	return s.changeAccess(ctx, func(tx *sql.Tx) error {
		var taken bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM access_secrets WHERE kind=? AND name=?)", a.Kind, a.Name).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return site.ErrConflict
		}
		if err := change(tx, "INSERT INTO access_secrets(id,kind,name) VALUES(?,?,?)", a.ID, a.Kind, a.Name); err != nil {
			return err
		}
		return newAccess(tx, key, a.ID, user, token)
	})
}

// ReplaceAccess keeps the owner or host, so that a new token can never go to
// another place.
func (s *Store) ReplaceAccess(ctx context.Context, key []byte, id, user string, token []byte) error {
	return s.changeAccess(ctx, func(tx *sql.Tx) error {
		if err := dropAccess(tx, id); err != nil {
			return err
		}
		return newAccess(tx, key, id, user, token)
	})
}

// newAccess starts a row anew. What was known about an earlier token is gone.
func newAccess(tx *sql.Tx, key []byte, id, user string, token []byte) error {
	if err := oneCredential(tx.Exec(`UPDATE access_secrets SET saved_at=CURRENT_TIMESTAMP,
 checked_at=CASE kind WHEN 'github' THEN CURRENT_TIMESTAMP END,result=CASE kind WHEN 'github' THEN ? END WHERE id=?`, AccessOK, id)); err != nil {
		return err
	}
	if strings.Contains(user, "\n") || user != "" && len(token) == 0 {
		return errors.New("invalid access secret")
	}
	if len(token) == 0 {
		return nil
	}
	both := append([]byte(user+"\n"), token...)
	defer clear(both)
	return sealToken(tx, key, AccessScope(id), id, both)
}

// RemoveAccess takes the token with it.
func (s *Store) RemoveAccess(ctx context.Context, id string) error {
	return s.changeAccess(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM access_uses WHERE access_id=?", id); err != nil {
			return err
		}
		if err := oneCredential(tx.Exec("DELETE FROM access_secrets WHERE id=?", id)); err != nil {
			return err
		}
		return dropAccess(tx, id)
	})
}

// CheckedAccess notes what GitHub said about the token of a, unless somebody
// has replaced it since a was read. A date only a few minutes old stays, so
// that looking at commits writes nothing.
func (s *Store) CheckedAccess(ctx context.Context, a AccessSecret, result string) error {
	if ready, err := s.FilesReady(); err != nil || !ready {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE access_secrets SET checked_at=CURRENT_TIMESTAMP,result=?1
 WHERE id=?2 AND saved_at=?3 AND (result IS NOT ?1 OR checked_at<datetime('now','-5 minutes'))`, result, a.ID, a.Saved)
	return err
}

// useAccess replaces the list of package hosts that a site needed.
func useAccess(tx *sql.Tx, siteID string, ids []string) error {
	if _, err := tx.Exec("DELETE FROM access_uses WHERE site_id=?", siteID); err != nil {
		return err
	}
	for _, id := range ids {
		// It can be removed since the check used it.
		if _, err := tx.Exec("INSERT OR IGNORE INTO access_uses(site_id,access_id) SELECT ?,id FROM access_secrets WHERE id=?", siteID, id); err != nil {
			return err
		}
	}
	return nil
}

func dropAccess(tx *sql.Tx, id string) error {
	at := AccessScope(id)
	_, err := tx.Exec("DELETE FROM secrets WHERE site=? AND environment=? AND name=?", at.Site, at.Environment, at.Name)
	return err
}

func (s *Store) changeAccess(ctx context.Context, run func(*sql.Tx) error) error {
	if ready, err := s.FilesReady(); err != nil {
		return err
	} else if !ready {
		return site.FilesUpgrade
	}
	return s.changeCredential(ctx, run)
}
