// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
)

// Keep only the latest protected review for a session. A preview carries no
// authority. Its digest comes from the host, never from the reauth POST.
type reviewedAction struct {
	draft *reviewDraft
	management.Verification
	until time.Time
}

func (a *authenticator) reviewed(d [32]byte, target, op, plan string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.reviews == nil {
		a.reviews = make(map[[32]byte]reviewedAction)
	}
	now := a.now()
	for k, v := range a.reviews {
		if !now.Before(v.until) {
			a.dropReviewLocked(k)
		}
	}
	v := management.Verification{Environment: target, Operation: op, Plan: plan}
	if a.reviews[d].Verification != v {
		a.forgetGrantLocked(d, a.now())
	}
	life := reviewLife
	if op == "stage-promote" {
		life = 2 * time.Minute
	}
	a.dropReviewLocked(d)
	a.reviews[d] = reviewedAction{Verification: v, until: now.Add(life)}
}

type verificationGrant struct {
	management.Verification
	generation int64
	key        string
	// code says that a code was given with the password.
	code  bool
	until time.Time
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
	a.forgetGrantLocked(d, a.now())
	review := a.reviews[d]
	a.mu.Unlock()
	if review.Verification != *r.Verification || !a.now().Before(review.until) {
		return a.deny(ctx, "stale_plan"), nil
	}
	return a.login(ctx, r, id)
}

// The hash finishes outside a transaction. Verify the same session still exists
// inside the transaction that resets the login throttle and records success.
func (a *authenticator) authorize(ctx context.Context, tx *sql.Tx, r management.Request, generation int64, coded bool, actor, id string, now time.Time) (management.Response, error) {
	d := digest(r.Session)
	issued, err := liveSession(ctx, tx, d, now)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return management.Response{}, err
	}
	// Serialise a replacement review or logout with the end of hashing.
	a.mu.Lock()
	defer a.mu.Unlock()
	review := a.reviews[d]
	if review.Verification != *r.Verification || !now.Before(review.until) {
		return a.deny(ctx, "stale_plan"), nil
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit(actor,event,target,request,outcome)
       VALUES(?,'reauth.verified',?,?,?)`, actor, review.Environment, id, strings.ReplaceAll(review.Operation, "-", "_"))
	if err != nil {
		return management.Response{}, err
	}
	if err = tx.Commit(); err != nil {
		return management.Response{}, err
	}
	if a.grants == nil {
		a.grants = make(map[[32]byte]verificationGrant)
	}
	for k, g := range a.grants {
		if !now.Before(g.until) {
			a.forgetGrantLocked(k, now)
		}
	}
	until := now.Add(120 * time.Second)
	if review.until.Before(until) {
		until = review.until
	}
	if limit := time.Unix(issued, 0).Add(maxLife); limit.Before(until) {
		until = limit
	}
	a.grants[d] = verificationGrant{*r.Verification, generation, r.Key, coded, until}
	return management.Response{Code: "verified"}, nil
}
func (a *authenticator) forgetGrantLocked(d [32]byte, now time.Time) {
	if g, ok := a.grants[d]; ok && !now.Before(g.until) {
		a.s.denied.addAt("reauth_expired", now)
	}
	delete(a.grants, d)
}

// validGrantLocked checks what the operator confirmed. An action that asks for
// a code is refused with a grant for the password alone.
func (a *authenticator) validGrantLocked(d [32]byte, generation int64, code bool, key, op, target, plan string) bool {
	g, ok := a.grants[d]
	if now := a.now(); ok && !now.Before(g.until) {
		a.forgetGrantLocked(d, now)
		return false
	}
	return ok && (g.code || !code) && g.generation == generation && g.key == key && g.Operation == op && g.Environment == target && g.Plan == plan
}
