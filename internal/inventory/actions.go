// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"errors"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

func (s *Store) Published(siteID string, revision int64) (string, error) {
	r, e := s.releases(context.Background(), "r.site_id=? AND r.revision=?", siteID, revision)
	if e != nil {
		return "", e
	}
	if len(r) != 1 {
		return "", errors.New("missing published revision")
	}
	return r[0].Published.UTC().Format(time.RFC3339), nil
}

const takenSQL = `SELECT EXISTS(SELECT 1 FROM sites WHERE domain=?1 UNION ALL
 SELECT 1 FROM origins o JOIN environments e ON e.id=o.site_id
 WHERE e.name='staging' AND e.retired=0 AND o.url='https://'||?1)`

func (s *Store) DomainTaken(ctx context.Context, domain string) (bool, error) {
	var taken bool
	e := s.db.QueryRowContext(ctx, takenSQL, domain).Scan(&taken)
	return taken, e
}

// Unlike CLI registration, an identical existing site is never success.
// Link the creation job and prove the production identity before commit.
func (s *Store) RegisterRequest(server string, spec site.Spec) (string, error) {
	if e := spec.Validate(); e != nil {
		return "", e
	}
	tx, e := s.db.Begin()
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	var v int
	if e = tx.QueryRow("PRAGMA user_version").Scan(&v); e != nil || v != PurgeSchemaVersion || s.request == "" {
		return "", errors.New("expected a schema 27 registration request")
	}
	var taken bool
	if e = tx.QueryRow(takenSQL, spec.Domain).Scan(&taken); e != nil {
		return "", e
	}
	if taken {
		return "", site.ErrConflict
	}
	item, e := registerTx(tx, v, server, spec, "")
	if e != nil {
		return "", e
	}
	if e = change(tx, `UPDATE jobs SET request_id=? WHERE target=? AND operation='site.create' AND request_id IS NULL`, s.request, item.ID); e != nil {
		return "", e
	}
	if e = change(tx, `UPDATE request_journal SET target=? WHERE id=? AND operation='register' AND state='started'`, item.ID, s.request); e != nil {
		return "", e
	}
	id, e := registeredRequest(tx, s.request)
	if e != nil {
		return "", e
	}
	return id, tx.Commit()
}

func (s *Store) RegisteredRequest(request string) (string, error) {
	return registeredRequest(s.db, request)
}
func registeredRequest(q rowReader, request string) (string, error) {
	var id string
	err := q.QueryRow(`SELECT e.id FROM jobs j JOIN environments e ON j.target=e.id
 JOIN request_journal r ON r.id=j.request_id AND r.operation='register' AND r.target=e.id
 WHERE j.request_id=? AND j.operation='site.create' AND j.step='complete' AND j.finished_at IS NOT NULL
 AND e.name='production' AND e.application_id=e.id
 AND (SELECT count(*) FROM jobs WHERE request_id=j.request_id)=1`, request).Scan(&id)
	return id, err
}

// Registration changes the journal target from host to environment and
// links the creation job in the same transaction as the site. Only an
// intact, unadvanced intent proves the transaction did not commit.
func (s *Store) RegistrationUncommitted(id string) bool {
	var unchanged bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM request_journal
 WHERE id=?1 AND operation='register' AND state='started'
 AND target=(SELECT id FROM server WHERE singleton=1)
 AND NOT EXISTS (SELECT 1 FROM jobs WHERE request_id=?1))`, id).Scan(&unchanged)
	return err == nil && unchanged
}
