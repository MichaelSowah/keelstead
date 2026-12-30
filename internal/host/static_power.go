// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// stopsStatic refuses a stop that an earlier Keelstead could not undo. Before
// inventory 37 the owner can still go back to one.
func stopsStatic(db *inventory.Store) error {
	if ready, err := db.StaticFilesReady(); err != nil || ready {
		return err
	}
	return db.TooOld(site.StaticUpgrade)
}

// staticPower stops and starts a static site. Only its route changes: visitors
// get the status 503, and the files stay. Reconciliation can repeat it.
func (m SiteManager) staticPower(ctx context.Context, db *inventory.Store, s site.Site, p inventory.Power, recovering bool) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	next := s
	next.Stopped = p.Operation == "site.stop"
	if !next.Stopped {
		// Before anything changes, so that the site stays stopped otherwise.
		if err := m.checkArtifact(ctx, db, s, s.Active); err != nil && !recovering {
			return err
		}
	}
	if !recovering && next.Stopped == s.Stopped {
		return m.verify(ctx, s)
	}
	before, after, err := renderChange(db, next)
	if err != nil {
		return err
	}
	if !recovering {
		if p, err = db.BeginPower(s, next.Stopped); err != nil {
			return err
		}
	}
	pending := func(e error) error {
		if e == nil {
			return nil
		}
		return fmt.Errorf("lifecycle change incomplete; run keelstead site reconcile: %w", e)
	}
	err = m.router.Install(ctx, before, after, recovering)
	if errors.Is(err, routing.ErrUntouched) && !recovering {
		return errors.Join(err, pending(db.FinishPower(p, s, false)))
	}
	if err == nil {
		err = m.verify(ctx, next)
	}
	if err == nil {
		return pending(db.FinishPower(p, s, true))
	}
	if next.Stopped {
		return pending(err) // The next try stops it. Nothing opens again by itself.
	}
	undo, stop := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	defer stop()
	if e := m.router.Install(undo, after, before, true); e != nil {
		return errors.Join(err, pending(e))
	}
	return errors.Join(err, pending(db.FinishPower(p, s, false)))
}
