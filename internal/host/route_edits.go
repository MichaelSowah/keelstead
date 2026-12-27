// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// nameRouter also checks what only a site with settings of its own has.
type nameRouter interface {
	router
	VerifyName(context.Context, site.Site, string) error
	VerifyRules(context.Context, site.Site) error
}

// routeEdit is one change of names, certificates or settings.
type routeEdit struct {
	operation string
	route     *site.Route
	// begin and commit add rows to the two transactions, such as a certificate
	// with its key. commit runs after the tables hold the new route.
	begin  func(tx *sql.Tx, job string) error
	commit func(*sql.Tx) error
}

// applyRoute changes the route of a site with one reload and checks every name.
// It returns the names that still wait for a certificate. Nobody goes back for
// those, because that would be a second reload. After any other failure the old
// routes return, and nothing is saved.
//
// Files that the new route needs, such as a certificate, must exist before, and
// those of the old route until this returns.
func (m SiteManager) applyRoute(ctx context.Context, db *inventory.Store, s site.Site, edit routeEdit) (waiting []string, err error) {
	names, ok := m.router.(nameRouter)
	if !ok {
		return nil, errors.New("this router cannot check further names")
	}
	next := s
	next.Route = edit.route.Clean()
	before, after, err := renderChange(db, next)
	if err != nil {
		return nil, err
	}
	e, err := db.BeginRouteEdit(s, edit.operation, next.Route, edit.begin)
	if err != nil {
		return nil, err
	}
	if err = m.router.Install(ctx, before, after, false); errors.Is(err, routing.ErrUntouched) {
		return nil, errors.Join(err, db.AbortRouteEdit(e.ID))
	}
	if err == nil {
		waiting, err = m.verifyRoute(ctx, names, s, next)
	}
	if err != nil {
		return nil, errors.Join(err, m.undoRouteEdit(db, e, s, before, after))
	}
	// As in publishAs: after an uncertain commit only the inventory knows.
	if err = db.CommitRouteEdit(e, edit.commit); err != nil {
		return nil, fmt.Errorf("commit outcome uncertain; run keelstead site reconcile: %w", err)
	}
	return waiting, nil
}

// verifyRoute checks the main name, one redirect and every further name.
func (m SiteManager) verifyRoute(ctx context.Context, names nameRouter, old, s site.Site) (waiting []string, err error) {
	if s.Revision == 0 {
		return nil, nil // The first deployment brings the route online.
	}
	if err = m.verify(ctx, s); err != nil || s.Private {
		return nil, err
	}
	if err = names.VerifyRules(ctx, s); err != nil {
		return nil, err
	}
	start := time.Now()
	left := append(s.Route.Serving(s.Domain)[1:], s.Route.Redirecting()...)
	for {
		var again []string
		for _, name := range left {
			err = names.VerifyName(ctx, s, name)
			switch {
			case err == nil:
			case ctx.Err() != nil:
				return nil, ctx.Err()
			case time.Since(start) < nameTimeout(old, s, name):
				again = append(again, name)
			case errors.Is(err, routing.ErrCertificate):
				waiting = append(waiting, name)
			default:
				return nil, fmt.Errorf("%s does not answer correctly: %w", name, err)
			}
		}
		if left = again; len(left) == 0 {
			slices.Sort(waiting)
			return waiting, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(350 * time.Millisecond):
		}
	}
}

// nameTimeout gives a public name time for its first certificate. One that was
// there before had that already, and must not hold up every later change.
func nameTimeout(old, s site.Site, name string) time.Duration {
	before, _ := old.Route.Certificate(name)
	after, _ := s.Route.Certificate(name)
	had := slices.Contains(append(old.Route.Serving(old.Domain), old.Route.Redirecting()...), name) && before.ID == after.ID
	if s.Mode == "public" && !had {
		return certificateWait
	}
	return nameWait
}

// Variables, so that a test need not wait.
var certificateWait, nameWait = 90 * time.Second, 12 * time.Second

func (m SiteManager) undoRouteEdit(db *inventory.Store, e inventory.RouteEdit, s site.Site, before, after routing.Config) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if s.Revision > 0 { // Otherwise there is no route yet.
		if err := m.router.Restore(ctx, after, before, s); err != nil {
			return fmt.Errorf("route recovery incomplete; run keelstead site reconcile: %w", err)
		}
	}
	return db.AbortRouteEdit(e.ID)
}

// editedSite is the site of an open change as visitors last had it.
func editedSite(db *inventory.Store, e inventory.RouteEdit) (site.Site, error) {
	s, err := db.Site(e.Before.Domain)
	if err == nil && s.ID != e.SiteID {
		err = errors.New("inconsistent route journal")
	}
	return s, err
}

// repairRouteEdit undoes a change that was cut off. The tables get the new
// route only at its end, so an open one was never committed.
func (m SiteManager) repairRouteEdit(ctx context.Context, db *inventory.Store, h inventory.Server, e inventory.RouteEdit, busy ticketScope) error {
	s, err := editedSite(db, e)
	if err != nil {
		return err
	}
	if s.ServerID != h.ID {
		return errors.New("foreign route change")
	}
	if busy.has(s.Domain) {
		return errors.New("route reserved for capture")
	}
	if e.Before.Domain != e.After.Domain {
		return errors.New("a new main name was cut off; this version cannot repair it")
	}
	next := s
	next.Route = e.After.Route
	before, after, err := renderChange(db, next)
	if err != nil {
		return err
	}
	return m.undoRouteEdit(db, e, s, before, after)
}
