// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

// Credential is a saved registry login without its token.
type Credential struct {
	ID, Registry, Path, Username string
	Created, Changed             string
	Checked, Result              string
}

// The registry accepted the login at its last use, or it did not.
const (
	CredentialOK      = "ok"
	CredentialRefused = "refused"
)

// Credentials lists them. An older inventory has none.
func (s *Store) Credentials(ctx context.Context) ([]Credential, error) {
	v, err := s.schemaVersion()
	if err != nil || v < ServingSchemaVersion {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,registry,path,username,created_at,changed_at,COALESCE(checked_at,''),COALESCE(result,'') FROM credentials ORDER BY registry,path")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Credential
	for rows.Next() {
		var c Credential
		if err = rows.Scan(&c.ID, &c.Registry, &c.Path, &c.Username, &c.Created, &c.Changed, &c.Checked, &c.Result); err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// CredentialFor picks the one with the longest path that covers the image.
func CredentialFor(list []Credential, repository string) (found Credential) {
	for _, c := range list {
		if site.RegistryCovers(c.Registry, c.Path, repository) && (found.ID == "" || len(c.Path) > len(found.Path)) {
			found = c
		}
	}
	return
}

// AddCredential saves a login that the registry just accepted.
func (s *Store) AddCredential(ctx context.Context, key []byte, c Credential, token string) error {
	return s.changeCredential(ctx, func(tx *sql.Tx) error {
		var taken bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM credentials WHERE registry=? AND path=?)", c.Registry, c.Path).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return site.ErrConflict
		}
		if err := change(tx, "INSERT INTO credentials(id,registry,path,username,checked_at,result) VALUES(?,?,?,?,CURRENT_TIMESTAMP,?)", c.ID, c.Registry, c.Path, c.Username, CredentialOK); err != nil {
			return err
		}
		return sealToken(tx, key, CredentialScope(c.ID), c.ID, []byte(token))
	})
}

// ReplaceCredential keeps the registry and path, so that a new token can never
// move to another server.
func (s *Store) ReplaceCredential(ctx context.Context, key []byte, id, username, token string) error {
	return s.changeCredential(ctx, func(tx *sql.Tx) error {
		if err := oneCredential(tx.Exec("UPDATE credentials SET username=?,changed_at=CURRENT_TIMESTAMP,checked_at=CURRENT_TIMESTAMP,result=? WHERE id=?", username, CredentialOK, id)); err != nil {
			return err
		}
		return sealToken(tx, key, CredentialScope(id), id, []byte(token))
	})
}

// RemoveCredential takes the token with it.
func (s *Store) RemoveCredential(ctx context.Context, id string) error {
	return s.changeCredential(ctx, func(tx *sql.Tx) error {
		if err := oneCredential(tx.Exec("DELETE FROM credentials WHERE id=?", id)); err != nil {
			return err
		}
		scope := CredentialScope(id)
		return change(tx, "DELETE FROM secrets WHERE site=? AND environment=? AND name=?", scope.Site, scope.Environment, scope.Name)
	})
}

func oneCredential(r sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return errors.Join(site.ErrMissing, err)
	}
	return nil
}

func sealToken(tx *sql.Tx, key []byte, scope vault.Scope, id string, token []byte) error {
	if uuid.Validate(id) != nil || len(token) == 0 {
		return errors.New("invalid credential")
	}
	r, err := seal(tx, key, scope, token)
	if err != nil {
		return err
	}
	return put(tx, scope, r)
}

// changeCredential commits the change and the answer to its request together.
// A request found unfinished therefore changed nothing.
func (s *Store) changeCredential(ctx context.Context, run func(*sql.Tx) error) error {
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	if v < ServingSchemaVersion {
		return errors.New("credentials need inventory 31")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = run(tx); err != nil {
		return err
	}
	if s.request != "" {
		if err = change(tx, "UPDATE request_journal SET state='succeeded',result='complete',finished_at=CURRENT_TIMESTAMP WHERE id=? AND state='started'", s.request); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CheckedCredential notes what the registry thought of the login. A date only
// a few minutes old stays, so that searching for images writes nothing.
func (s *Store) CheckedCredential(ctx context.Context, id string, works bool) error {
	v, err := s.schemaVersion()
	if err != nil || v < ServingSchemaVersion {
		return err
	}
	result := CredentialRefused
	if works {
		result = CredentialOK
	}
	_, err = s.db.ExecContext(ctx, `UPDATE credentials SET checked_at=CURRENT_TIMESTAMP,result=?1
 WHERE id=?2 AND (result IS NOT ?1 OR checked_at<datetime('now','-5 minutes'))`, result, id)
	return err
}
