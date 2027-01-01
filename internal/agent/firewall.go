// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/keelstead/keelstead/internal/management"
)

type firewallHost interface {
	ManagementFirewall(context.Context) (management.FirewallState, error)
	// ManagementFirewallCheck finds a refusal without changing anything, so that
	// a wrong port does not use up a code.
	ManagementFirewallCheck(context.Context, management.FirewallInput) error
	ManagementFirewallChange(context.Context, management.FirewallInput) error
	ManagementFirewallSettle(ctx context.Context, keep bool) error
	// ManagementFirewallUndone says once when the server itself took back a
	// change that nobody confirmed.
	ManagementFirewallUndone() (time.Time, bool)
}

func (a *authenticator) firewallHost() (firewallHost, error) {
	host, ok := a.queue.host.(firewallHost)
	if !ok {
		return nil, errors.New("firewall unavailable")
	}
	return host, nil
}

// firewallRead does not disturb a change that is still being made.
func (a *authenticator) firewallRead(ctx context.Context) (res management.Response, err error) {
	host, err := a.firewallHost()
	if err != nil {
		return res, err
	}
	state := management.FirewallState{Busy: true}
	doing, failed, _ := a.tools.state()
	if doing != management.FirewallRead {
		if state, err = host.ManagementFirewall(ctx); err != nil {
			return res, err
		}
		state.Failed = failed
		if at, ok := host.ManagementFirewallUndone(); ok {
			if _, err = a.s.db.ExecContext(context.WithoutCancel(ctx), "INSERT INTO audit(at,actor,event,outcome) VALUES(?,?,'firewall.undo','success')", at.Unix(), OwnActor); err != nil {
				return res, err
			}
		}
	}
	return management.Response{Code: management.FirewallRead, Firewall: &state}, nil
}

// firewallNow checks password and code and makes one change.
func (a *authenticator) firewallNow(ctx context.Context, r management.Request, id string) (management.Response, error) {
	var empty management.Response
	if res, err := a.signedIn(ctx, r); err != nil || res.Code != "" {
		return res, err
	}
	in, ok := management.ParseFirewall(r.Body)
	if !ok || !bareTool(r) {
		return a.deny(ctx, "invalid"), nil
	}
	host, err := a.firewallHost()
	if err != nil {
		return empty, err
	}
	if doing, _, _ := a.tools.state(); doing != "" {
		return a.deny(ctx, "tool_busy"), nil
	}
	if err = host.ManagementFirewallCheck(ctx, in); err != nil {
		return a.deny(ctx, planError(err)), nil
	}
	if res, err := a.login(ctx, r, id); err != nil || res.Code != "verified" {
		return res, err
	}
	return a.firewallWork(ctx, r, "firewall."+in.Action, id, func(ctx context.Context) error { return host.ManagementFirewallChange(ctx, in) })
}

// firewallSettle keeps or takes back the change that waits. A signed-in
// administrator needs nothing more.
func (a *authenticator) firewallSettle(ctx context.Context, r management.Request, id string) (management.Response, error) {
	if res, err := a.signedIn(ctx, r); err != nil || res.Code != "" {
		return res, err
	}
	keep, ok := management.ParseSettle(r.Body)
	if !ok || !bareTool(r) || len(r.Password) != 0 {
		return a.deny(ctx, "invalid"), nil
	}
	host, err := a.firewallHost()
	if err != nil {
		return management.Response{}, err
	}
	event := "firewall.undo"
	if keep {
		event = "firewall.keep"
	}
	return a.firewallWork(ctx, r, event, id, func(ctx context.Context) error { return host.ManagementFirewallSettle(ctx, keep) })
}

// firewallWork does not stop halfway when the page closes. Where UFW needs
// longer than a request may take, the answer says busy and the page asks again.
func (a *authenticator) firewallWork(ctx context.Context, r management.Request, event, id string, work func(context.Context) error) (management.Response, error) {
	var empty management.Response
	actor, _, err := a.authenticated(ctx, digest(r.Session), true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if !a.tools.begin(management.FirewallRead) {
		return a.deny(ctx, "tool_busy"), nil
	}
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		defer cancel()
		err := work(ctx)
		if err == nil {
			err = record(ctx, a.s.db, actor, event, id)
		}
		a.tools.end(err)
		done <- err
	}()
	wait := answerTime
	if until, ok := ctx.Deadline(); ok {
		// The last read needs about a second.
		wait = max(0, min(wait, time.Until(until)-1500*time.Millisecond))
	}
	select {
	case err = <-done:
		if err != nil {
			return a.deny(ctx, planError(err)), nil
		}
	case <-time.After(wait):
	}
	return a.firewallRead(ctx)
}

// confirmed ends the check of password and code for one change that follows at
// once in the same request.
func (a *authenticator) confirmed(ctx context.Context, tx *sql.Tx, r management.Request, now time.Time) (management.Response, error) {
	if _, err := liveSession(ctx, tx, digest(r.Session), now); errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	} else if err != nil {
		return management.Response{}, err
	}
	return management.Response{Code: "verified"}, tx.Commit()
}
