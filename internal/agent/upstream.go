// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type upstreamHost interface {
	CheckUpstream(context.Context, management.UpstreamInput) (management.UpstreamCheck, error)
}

// A form checks an address each time somebody changes it. More than this is a
// program that looks for open ports.
const (
	upstreamChecks = 30
	upstreamPeriod = time.Minute
)

// checkUpstream asks the service of a reverse proxy before anything is saved.
// Only a signed-in operator can, and like a lookup it leaves connections free.
func (a *authenticator) checkUpstream(ctx context.Context, r management.Request) (management.Response, error) {
	var empty management.Response
	_, _, err := a.authenticated(ctx, digest(r.Session), true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	in, ok := management.UpstreamBody(r.Body)
	if !ok || r.Target != "" || r.Key != "" || r.Cursor != "" || r.Revision != nil || len(r.Password) != 0 {
		return a.deny(ctx, "invalid"), nil
	}
	host, ok := a.queue.host.(upstreamHost)
	if !ok {
		return empty, errors.New("upstream check unavailable")
	}
	if wait := a.upstreamWait(); wait > 0 {
		res := a.deny(ctx, "throttled")
		res.Retry = int(wait/time.Second) + 1
		return res, nil
	}
	defer a.lookups.Add(-1)
	if a.lookups.Add(1) > 2 {
		res := a.deny(ctx, "busy")
		res.Retry = 1
		return res, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	found, err := host.CheckUpstream(ctx, in)
	if err != nil {
		res := a.deny(ctx, planError(err))
		res.Field = site.RefusedField(err)
		return res, nil
	}
	return management.Response{Code: management.UpstreamCheckAction, Upstream: &found}, nil
}

// upstreamWait counts one check, or says how long the next one has to wait.
func (a *authenticator) upstreamWait() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	a.checks = slices.DeleteFunc(a.checks, func(t time.Time) bool { return now.Sub(t) >= upstreamPeriod })
	if len(a.checks) >= upstreamChecks {
		return upstreamPeriod - now.Sub(a.checks[0])
	}
	a.checks = append(a.checks, now)
	return 0
}
