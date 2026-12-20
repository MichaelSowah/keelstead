// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"time"
)

type verificationGrant struct {
	management.Verification
	generation int64
	key        string
	until      time.Time
}

func (a *authenticator) reauth(ctx context.Context, r management.Request, id string) (management.Response, error) {
	d := digest(r.Session)
	if _, _, e := a.authenticated(ctx, d, true); e != nil {
		if errors.Is(e, sql.ErrNoRows) {
			return a.deny(ctx, "session"), nil
		}
		return management.Response{}, e
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	if !backup.ValidID(r.Key) || r.Verification == nil || !r.Verification.Valid() || len(r.Body) > 0 || r.Target != "" || r.Revision != nil || r.Cursor != "" {
		return a.deny(ctx, "invalid"), nil
	}
	a.mu.Lock()
	delete(a.grants, d)
	a.mu.Unlock()
	return a.login(ctx, r, id)
}

// The hash finishes outside a transaction. Verify the same session still exists
// inside the transaction that resets the login throttle and records success.
func (a *authenticator) authorize(ctx context.Context, tx *sql.Tx, r management.Request, generation int64, actor, id string, now time.Time) (management.Response, error) {
	d := digest(r.Session)
	var issued int64
	err := tx.QueryRowContext(ctx, "SELECT issued FROM sessions WHERE digest=? AND issued>? AND seen>?", d[:], now.Add(-maxLife).Unix(), now.Add(-idleLife).Unix()).Scan(&issued)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return management.Response{}, err
	}
	if err = record(ctx, tx, actor, "session.verified", id); err != nil {
		return management.Response{}, err
	}
	if err = tx.Commit(); err != nil {
		return management.Response{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.grants == nil {
		a.grants = make(map[[32]byte]verificationGrant)
	}
	for k, g := range a.grants {
		if !now.Before(g.until) {
			delete(a.grants, k)
		}
	}
	until := now.Add(120 * time.Second)
	if limit := time.Unix(issued, 0).Add(maxLife); limit.Before(until) {
		until = limit
	}
	a.grants[d] = verificationGrant{*r.Verification, generation, r.Key, until}
	return management.Response{Code: "verified"}, nil
}
func (a *authenticator) useGrant(d [32]byte, generation int64, key, op, target, plan string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	g, ok := a.grants[d]
	delete(a.grants, d)
	return ok && g.generation == generation && a.now().Before(g.until) && g.key == key && g.Operation == op && g.Environment == target && g.Plan == plan
}
