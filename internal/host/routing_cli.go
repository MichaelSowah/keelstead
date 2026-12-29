// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"slices"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// The terminal can look at the routing settings and go back to an earlier
// version, also when the dashboard cannot be reached. Everything else is
// edited there.

// Routing reads the settings, the draft and the history of a site.
func (m SiteManager) Routing(ctx context.Context, domain string) (management.RoutingState, error) {
	s, err := m.recorded(domain)
	if err != nil {
		return management.RoutingState{}, err
	}
	return m.ManagementRouting(ctx, s.ID)
}

// RoutingRevert is the review of going back to one version. Names and
// certificates are not part of a version and stay as they are.
type RoutingRevert struct {
	Domain         string
	Active, Number int64
	Changes, Lines []string
	// Loosens says how that version lets in visitors who are kept out now. The
	// dashboard asks for the password then. Root in a terminal needs none.
	Loosens []string
	Reload  bool
	// Token confirms exactly this change.
	Token string
}

var errSameRouting = errors.New("these settings are already in use")

type revertChange struct {
	RoutingRevert
	route *site.Route
	code  int
}

func revertTo(db *inventory.Store, s site.Site, number int64) (c revertChange, err error) {
	r, err := readRouting(db, s)
	if err != nil {
		return c, err
	}
	if !r.ready {
		return c, db.TooOld(inventory.ErrRoutingSchema)
	}
	if s.Recovery {
		return c, errors.New("put the restored site online first")
	}
	versions, err := db.RoutingVersions(s.ID)
	if err != nil {
		return c, err
	}
	at := slices.IndexFunc(versions, func(v inventory.RoutingVersion) bool { return v.Number == number })
	if at < 0 {
		return c, errors.New("no such routing version; see keelstead site routing history " + s.Domain)
	}
	// The health path can have changed since, so the version is checked again.
	d := management.RoutingOf(versions[at].Rules, r.code, s.Type)
	if c.Changes = management.RoutingChanges(r.active, d); len(c.Changes) == 0 {
		return c, errSameRouting
	}
	if c.route, c.code, err = r.checked(d); err != nil {
		return c, err
	}
	c.Domain, c.Number, c.Loosens = s.Domain, number, r.loosened(c.route)
	for _, v := range versions {
		if v.Active {
			c.Active = v.Number
		}
	}
	if c.Lines, err = r.lines(c.route); err != nil {
		return c, err
	}
	next := s
	next.Route = c.route
	before, after, err := renderChange(db, next)
	if err != nil {
		return c, err
	}
	c.Reload = string(before.File) != string(after.File)
	c.Token = planHash("routing-revert/v1", s.ID, s.Spec, s.Mode, s.Private, s.Route, c.Active, number, c.route, c.code)
	return c, nil
}

// PreviewRoutingRevert changes nothing. A draft of the dashboard stays.
func (m SiteManager) PreviewRoutingRevert(domain string, number int64) (out RoutingRevert, err error) {
	s, err := m.recorded(domain)
	if err != nil {
		return out, err
	}
	err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		c, e := revertTo(db, s, number)
		out = c.RoutingRevert
		return e
	})
	return out, err
}

// RevertRouting puts one version into use as the newest one.
func (m SiteManager) RevertRouting(ctx context.Context, domain string, number int64, token string) error {
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		c, err := revertTo(db, s, number)
		if err != nil {
			return err
		}
		if c.Token != token {
			return errors.New("site changed or confirmation incorrect; preview the revert again")
		}
		return m.applySettings(ctx, db, s, c.route, c.code)
	})
}
