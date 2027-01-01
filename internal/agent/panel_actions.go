// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	// panelTime is enough for DNS, a certificate and the way back.
	panelTime = 6 * time.Minute
	// leadsAge is how long it is remembered whether the previews' names lead here.
	leadsAge = time.Minute
)

func (a *authenticator) panelRead(ctx context.Context, r management.Request) (res management.Response, err error) {
	host, err := a.panelHost()
	if err != nil {
		return res, err
	}
	state, err := host.ManagementPanel(ctx)
	if err != nil {
		return res, err
	}
	if err = a.s.db.QueryRowContext(ctx, "SELECT idle_minutes FROM access").Scan(&state.IdleMinutes); err != nil {
		return res, err
	}
	state.MyAddress = r.Address
	state.ShutOut = shutsOut(state.Networks, r.Address)
	a.door.mu.Lock()
	defer a.door.mu.Unlock()
	if a.door.work != nil {
		work := *a.door.work
		state.Work = &work
	}
	return management.Response{Code: management.PanelRead, Panel: &state}, nil
}

// shutsOut reports whether these networks leave out the address that somebody
// uses right now. That is no mistake, but the page says it.
func shutsOut(networks []string, address string) bool {
	mine, err := netip.ParseAddr(address)
	if err != nil || len(networks) == 0 {
		return false
	}
	for _, text := range networks {
		if n, ok := site.ParseNetwork(text); ok && n.Contains(mine) {
			return false
		}
	}
	return true
}

// panelNow makes one change of the public address. Everything that would be
// refused anyway is found before a code is used up.
func (a *authenticator) panelNow(ctx context.Context, r management.Request, id string) (management.Response, error) {
	var empty management.Response
	if res, err := a.signedIn(ctx, r); err != nil || res.Code != "" {
		return res, err
	}
	in, ok := management.ParsePanel(r.Action, r.Body)
	if !ok || !bareTool(r) || len(r.Password) != 0 && !management.PanelAsksPassword(r.Action) {
		return a.deny(ctx, "invalid"), nil
	}
	host, err := a.panelHost()
	if err != nil {
		return empty, err
	}
	if a.panelWorks() {
		return a.deny(ctx, "panel_busy"), nil
	}
	now, err := host.ManagementPanel(ctx)
	if err != nil {
		return empty, err
	}
	switch {
	case now.UpgradeCommand != "":
		res := a.deny(ctx, management.CIUpgradeNeeded)
		res.Command = now.UpgradeCommand
		return res, nil
	case r.Action == management.PanelOn && now.On:
		return a.deny(ctx, "panel_on"), nil
	case r.Action == management.PanelOff && !now.On:
		return a.deny(ctx, "panel_off"), nil
	case r.Action == management.PanelSave:
		return a.savePanel(ctx, r, id, host, in, now)
	}
	if r.Action == management.PanelOn {
		if in.Domain, err = host.PanelName(in.Domain); err != nil {
			return a.deny(ctx, planError(err)), nil
		}
		if res, err := a.login(ctx, r, id); err != nil || res.Code != "confirmed" {
			return res, err
		}
	} else if res, err := a.checkOnlyCode(ctx, r); err != nil || res.Code != "" {
		return res, err
	}
	return a.panelWork(ctx, r, id, host, in.Domain)
}

// savePanel changes what protects the address, and after how many minutes without
// activity everybody signs in again.
func (a *authenticator) savePanel(ctx context.Context, r management.Request, id string, host PanelHost, in management.PanelInput, now management.Panel) (management.Response, error) {
	var empty management.Response
	var hash []byte
	switch {
	case in.BasicPassword != "" && !management.ValidVisitorPassword(in.BasicPassword):
		return a.deny(ctx, "panel_password_short"), nil
	case in.Basic && !now.Basic && in.BasicPassword == "":
		return a.deny(ctx, "panel_password_missing"), nil
	case in.BasicPassword != "":
		var err error
		if hash, err = bcrypt.GenerateFromPassword([]byte(in.BasicPassword), visitorCost); err != nil {
			return empty, err
		}
	}
	res, err := a.login(ctx, r, id)
	if err != nil || res.Code != "confirmed" {
		return res, err
	}
	actor, _, err := a.authenticated(ctx, digest(r.Session), true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	} else if err != nil {
		return empty, err
	}
	err = host.SavePanel(ctx, in.User, hash, in.Networks)
	a.forgetGuard()
	if err != nil {
		return a.deny(ctx, planError(err)), nil
	}
	if _, err = a.s.db.ExecContext(ctx, "UPDATE access SET idle_minutes=?", in.Timeout); err != nil {
		return empty, err
	}
	if err = record(ctx, a.s.db, actor, "panel.save", id); err != nil {
		return empty, err
	}
	return a.panelRead(ctx, r)
}

func (a *authenticator) panelWorks() bool {
	a.door.mu.Lock()
	defer a.door.mu.Unlock()
	return a.door.work != nil && a.door.work.Running
}

// panelWork answers at once and goes on when the page is closed. Whoever turns
// the address off from there gets this answer before it is gone.
func (a *authenticator) panelWork(ctx context.Context, r management.Request, id string, host PanelHost, domain string) (management.Response, error) {
	actor, _, err := a.authenticated(ctx, digest(r.Session), true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return management.Response{}, err
	}
	on := r.Action == management.PanelOn
	work := &management.PanelWork{On: on, Domain: domain, Running: true}
	a.door.mu.Lock()
	if a.door.work != nil && a.door.work.Running {
		a.door.mu.Unlock()
		return a.deny(ctx, "panel_busy"), nil
	}
	a.door.work = work
	a.door.asked = time.Time{}
	a.door.mu.Unlock()
	res, err := a.panelRead(ctx, r)
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), panelTime)
		defer cancel()
		var failed error
		event := "panel.off"
		if on {
			event = "panel.on"
			failed = host.OpenPanel(ctx, domain, func(step string) {
				a.door.mu.Lock()
				defer a.door.mu.Unlock()
				work.Step = step
			})
		} else {
			failed = host.ClosePanel(ctx)
		}
		a.forgetGuard()
		if failed == nil {
			failed = record(ctx, a.s.db, actor, event, id)
		}
		a.door.mu.Lock()
		defer a.door.mu.Unlock()
		work.Running = false
		if failed != nil {
			work.Problem = planError(failed)
		}
	}()
	return res, err
}

// previewsLead reports whether private sites open at the public address too. DNS
// is asked at most once a minute.
func (a *authenticator) previewsLead(ctx context.Context, name string) bool {
	host, err := a.panelHost()
	if err != nil || a.panelOf(name) == "" {
		return false
	}
	d := &a.door
	d.mu.Lock()
	if d.asking || a.now().Sub(d.asked).Abs() < leadsAge {
		defer d.mu.Unlock()
		return d.leads
	}
	d.asking = true
	d.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	leads := host.PanelPreviews(ctx, name)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asking, d.asked, d.leads = false, a.now(), leads
	return leads
}
