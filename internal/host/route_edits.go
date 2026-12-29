// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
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
	// files writes what only the new route needs. It runs when the journal
	// knows about the change, so a repair can find and delete them.
	files func() error
	// visitors is a change of who may enter with a password. commit saves it.
	visitors *inventory.VisitorChange
	// certified are names that must have their certificate at the end. Without
	// it the old route returns.
	certified []string
}

// applyRoute changes the route of a site with one reload and checks every name.
// Only a return to automatic HTTPS can need a second one. See awaitAutomatic.
// It returns the names that still wait for a certificate. Nobody goes back for
// those, because that would be a second reload. After any other failure the old
// routes return, and nothing is saved.
//
// The files of certificates that nobody uses afterwards are deleted here.
func (m SiteManager) applyRoute(ctx context.Context, db *inventory.Store, s site.Site, edit routeEdit) (waiting []string, err error) {
	names, ok := m.router.(nameRouter)
	if !ok {
		return nil, errors.New("this router cannot check further names")
	}
	next := s
	next.Route = edit.route.Clean()
	visitors := inventory.VisitorChange{All: true}
	if edit.visitors != nil {
		visitors = *edit.visitors
	}
	if p, err := m.protectionOf(db, next, visitors); err != nil {
		return nil, err // Before anything is written.
	} else {
		p.Clear()
	}
	before, after, err := renderChange(db, next)
	if err != nil {
		return nil, err
	}
	// Names that return to automatic HTTPS keep the imported certificate until
	// Caddy has the other one.
	back := returningNames(s, next)
	fetch := !m.stored(s, back)
	from, steps := before, []routing.Config{after}
	if fetch {
		if from, err = renderReturning(db, back); err != nil {
			return nil, err
		}
		steps = append(steps, from)
	}
	e, err := db.BeginRouteEdit(s, edit.operation, next.Route, edit.begin)
	if err != nil {
		return nil, err
	}
	// A key that cannot be deleted now goes at the next repair.
	defer func() { _ = m.sweepRouteFiles(db) }()
	if edit.files != nil {
		if err = edit.files(); err != nil {
			return nil, errors.Join(err, db.AbortRouteEdit(e.ID))
		}
	}
	// The files keep their names, so Caddy can have to load them although the
	// Caddyfile is the same.
	reload, err := m.protect(db, next, visitors, true)
	if err != nil {
		return nil, errors.Join(err, m.undoRouteEdit(db, e, s, before, before))
	}
	if fetch {
		if err = m.router.Install(ctx, before, from, false); errors.Is(err, routing.ErrUntouched) {
			return nil, errors.Join(err, m.dropRouteEdit(db, e, s))
		}
		if err == nil {
			err = m.awaitAutomatic(ctx, s, back)
		}
	}
	if err == nil {
		if err = m.router.Install(ctx, from, after, false); errors.Is(err, routing.ErrUntouched) && !fetch {
			return nil, errors.Join(err, m.dropRouteEdit(db, e, s))
		}
	}
	if err == nil && reload && bytes.Equal(from.File, after.File) {
		err = m.reloadProtection(ctx)
	}
	if err == nil {
		err = m.answerAutomatic(ctx, s, next, back)
	}
	if err == nil {
		waiting, err = m.verifyRoute(ctx, names, s, next)
	}
	for _, name := range waiting {
		if slices.Contains(edit.certified, name) {
			err = fmt.Errorf("%s did not get its certificate: %w", name, routing.ErrCertificate)
		}
	}
	if err != nil {
		return nil, errors.Join(err, m.undoRouteEdit(db, e, s, before, steps...))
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
	// An imported certificate is there from the start.
	// An automatic one that replaces it has already arrived.
	if s.Mode == "public" && !had && after.ID == "" && before.ID == "" {
		return certificateWait
	}
	return nameWait
}

// Variables, so that a test need not wait.
var certificateWait, nameWait = 90 * time.Second, 12 * time.Second

// dropRouteEdit ends a change that Caddy never saw.
func (m SiteManager) dropRouteEdit(db *inventory.Store, e inventory.RouteEdit, s site.Site) error {
	if _, err := m.protect(db, s, inventory.VisitorChange{All: true}, false); err != nil {
		return err
	}
	return db.AbortRouteEdit(e.ID)
}

// undoRouteEdit brings the old routes back. The startup file is one of steps, or
// already the old one.
func (m SiteManager) undoRouteEdit(db *inventory.Store, e inventory.RouteEdit, s site.Site, before routing.Config, steps ...routing.Config) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	// First the files as they were. The old routes need them.
	if _, err := m.protect(db, s, inventory.VisitorChange{All: true}, false); err != nil {
		return fmt.Errorf("route recovery incomplete; run keelstead site reconcile: %w", err)
	}
	if s.Revision > 0 { // Otherwise there is no route yet.
		var problems []error
		for _, step := range steps {
			err := m.router.Restore(ctx, step, before, s)
			if err == nil {
				return db.AbortRouteEdit(e.ID)
			}
			// It refuses a file that it does not know, and changes nothing then.
			problems = append(problems, err)
		}
		return fmt.Errorf("route recovery incomplete; run keelstead site reconcile: %w", errors.Join(problems...))
	}
	return db.AbortRouteEdit(e.ID)
}

// editedSite is the site of an open change as visitors last had it.
func editedSite(db *inventory.Store, e inventory.RouteEdit) (site.Site, error) {
	now := e.Before
	if e.Committed {
		now = e.After
	}
	s, err := db.Site(now.Domain)
	if err == nil && s.ID != e.SiteID {
		err = errors.New("inconsistent route journal")
	}
	return s, err
}

// repairRouteEdit undoes a change that was cut off. The tables get the new
// route only at its end, so an open one was never committed. Only a new main
// name can also be committed with cleanup left.
func (m SiteManager) repairRouteEdit(ctx context.Context, db *inventory.Store, h inventory.Server, e inventory.RouteEdit, busy ticketScope) error {
	if err := m.repairEdit(ctx, db, h, e, busy); err != nil {
		return err
	}
	return m.sweepRouteFiles(db)
}

func (m SiteManager) repairEdit(ctx context.Context, db *inventory.Store, h inventory.Server, e inventory.RouteEdit, busy ticketScope) error {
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
		return m.repairMainName(ctx, db, e)
	}
	next := s
	next.Route = e.After.Route
	before, after, err := renderChange(db, next)
	if err != nil {
		return err
	}
	steps := []routing.Config{after}
	if back := returningNames(s, next); len(back) > 0 {
		between, err := renderReturning(db, back)
		if err != nil {
			return err
		}
		steps = append(steps, between)
	}
	return m.undoRouteEdit(db, e, s, before, steps...)
}
