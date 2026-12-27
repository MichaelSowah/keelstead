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
)

type routingHost interface {
	ManagementRouting(context.Context, string) (management.RoutingState, error)
	ManagementRoutingVersion(context.Context, string, int64) (management.RoutingVersionDetail, error)
	ManagementRoutingDraft(context.Context, string, management.RoutingSave) (management.RoutingDraft, error)
}

func (a *authenticator) routingHost() (routingHost, error) {
	host, ok := a.queue.host.(routingHost)
	if !ok {
		return nil, errors.New("routing settings unavailable")
	}
	return host, nil
}

// routingRead reads the tab, or one version of its history. The caller has
// checked the session and checks it again after.
func (a *authenticator) routingRead(ctx context.Context, r management.Request) (res management.Response, err error) {
	host, err := a.routingHost()
	if err != nil {
		return res, err
	}
	if r.Action == "routing" {
		var state management.RoutingState
		state, err = host.ManagementRouting(ctx, r.Target)
		res.Routing = &state
		return res, err
	}
	var version management.RoutingVersionDetail
	version, err = host.ManagementRoutingVersion(ctx, r.Target, *r.Revision)
	res.RoutingVersion = &version
	return res, err
}

// saveRouting keeps the draft of the Routing tab. Nothing on the server
// changes, so there is no job and no line in the audit log.
func (a *authenticator) saveRouting(ctx context.Context, r management.Request) (management.Response, error) {
	var empty management.Response
	d := digest(r.Session)
	actor, _, err := a.authenticated(ctx, d, true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	if !backup.ValidID(actor) || !backup.ValidID(r.Target) || r.Key != "" || r.Cursor != "" || r.Revision != nil || len(r.Password) != 0 {
		return a.deny(ctx, "invalid"), nil
	}
	in, code := management.ParseRoutingSave(r.Body)
	if code != "" {
		return a.deny(ctx, code), nil
	}
	host, err := a.routingHost()
	if err != nil {
		return empty, err
	}
	draft, err := host.ManagementRoutingDraft(ctx, r.Target, in)
	if err != nil {
		res := a.deny(ctx, planError(err))
		res.Problem = management.ProblemOf(err)
		return res, nil
	}
	return management.Response{Code: "routing_draft", RoutingDraft: &draft}, nil
}
