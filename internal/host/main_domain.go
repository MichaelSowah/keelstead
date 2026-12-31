// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// ChangeMainName gives a running site one of its further names as the main one.
// The same release starts beside the old one under the new name. The old name
// redirects from then on.
func (m SiteManager) ChangeMainName(ctx context.Context, domain, name string, expected int64) error {
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) (err error) {
		if s.Revision != expected {
			return errors.New("active revision changed")
		}
		if s.Candidate.Open() || s.Active.Config != s.Config {
			return errors.New("resolve the pending deployment or settings before changing the main name")
		}
		next, err := inventory.MainNameTarget(s, name)
		if err != nil {
			return err
		}
		if err = routing.CheckMode(name, s.Mode); err != nil {
			return err
		}
		if !m.certified(ctx, s, name) {
			return errors.New("the new main name has no valid certificate yet")
		}
		if err = m.addressBackup(ctx, db, s); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, moveTime(s))
		defer cancel()
		if s.Direct() {
			if err = m.checkArtifact(ctx, db, s, s.Active); err != nil {
				return err
			}
			if s.Candidate, err = db.BeginMainName(s, name); err != nil {
				return err
			}
			return m.moveOrDrop(ctx, db, s, name, nil)
		}
		if err = m.requireServices(); err != nil {
			return err
		}
		docker, err := m.connect()
		if err != nil {
			return err
		}
		defer docker.Close()
		if err = checkNewRelease(ctx, db, docker, next); err != nil {
			return err
		}
		if next.Candidate, err = db.BeginMainName(s, name); err != nil {
			return err
		}
		defer func() { err = m.endMove(ctx, db, s, err) }()
		next.Candidate.ImageID = s.Active.ImageID
		if s.Candidate, err = m.launchMoved(ctx, db, docker, s, next); err != nil {
			return err
		}
		return m.moveOrDrop(ctx, db, s, name, docker)
	})
}

func (m SiteManager) moveOrDrop(ctx context.Context, db *inventory.Store, s site.Site, name string, docker candidateEngine) error {
	if err := m.moveSite(ctx, db, s, name, docker); err != nil {
		return m.dropSwitch(db, docker, s, err)
	}
	return nil
}

// moveSite is publishAs for a new main name: one reload, both names checked,
// then one commit.
func (m SiteManager) moveSite(ctx context.Context, db *inventory.Store, s site.Site, name string, docker candidateEngine) error {
	names, ok := m.router.(nameRouter)
	if !ok {
		return errors.New("this router cannot check further names")
	}
	next, err := inventory.MainNameTarget(s, name)
	if err != nil {
		return err
	}
	next.Revision++
	next.Active = s.Candidate
	if !s.Direct() {
		if err = checkCandidateBridge(ctx, db, docker, next); err != nil {
			return err
		}
	}
	before, after, err := renderChange(db, next)
	if err != nil {
		return err
	}
	kept := after.Keeping(before, s.Domain)
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return err
	}
	defer clear(key)
	p, e, err := db.BeginMainRoute(s, name)
	if err != nil {
		return err
	}
	if err = m.syncProcesses(ctx, db, s, true, ""); err != nil {
		return errors.Join(err, m.abortSwitch(db, p, s, true))
	}
	if _, err = m.protect(db, next, inventory.VisitorChange{All: true}, false); err != nil {
		return errors.Join(err, m.abortSwitch(db, p, s, false))
	}
	if err = m.router.Install(ctx, before, kept, false); errors.Is(err, routing.ErrUntouched) {
		return errors.Join(err, m.abortSwitch(db, p, s, false))
	}
	if err == nil {
		// The old name is one of the further names now.
		_, err = m.verifyRoute(ctx, names, s, next)
	}
	if err == nil && !s.Direct() {
		err = checkReady(ctx, docker, next)
	}
	if err != nil {
		return errors.Join(err, m.restore(db, p, s, before, kept))
	}
	if next.Config, err = db.CommitMainName(p, e, s, key); err != nil {
		return fmt.Errorf("commit outcome uncertain; run keelstead site reconcile: %w", err)
	}
	next.Active.Config = next.Config
	// Only the marker of the old name goes. That needs no reload.
	if err = m.router.Install(ctx, kept, after, false); err != nil {
		return fmt.Errorf("site moved, cleanup pending; run keelstead site reconcile: %w", err)
	}
	if s.Direct() {
		return db.FinishRoute(p.ID, true)
	}
	return m.finishSwitch(ctx, db, docker, p, next, s.Active)
}

// moveRoutes are the routes of an open change of a main name. In kept both names
// have their marker.
func moveRoutes(db *inventory.Store, e inventory.RouteEdit, p inventory.Change) (s site.Site, before, kept, after routing.Config, err error) {
	inconsistent := errors.New("inconsistent route journal")
	if s, err = editedSite(db, e); err != nil {
		return
	}
	if p.ID != e.ID {
		return s, before, kept, after, inconsistent
	}
	if e.Committed {
		if s.Active.ID != p.CandidateID || s.Revision != p.Revision {
			return s, before, kept, after, inconsistent
		}
		old := s
		old.Domain, old.Route, old.Revision = e.Before.Domain, e.Before.Route, p.Revision-1
		if old.Active, _, err = db.Deployment(s, old.Revision); err != nil {
			return
		}
		after, before, err = renderChange(db, old)
	} else {
		if p.Step != "switching" || s.Candidate.ID != p.CandidateID || s.Revision+1 != p.Revision {
			return s, before, kept, after, inconsistent
		}
		next := s
		next.Domain, next.Route, next.Revision, next.Active = e.After.Domain, e.After.Route, p.Revision, s.Candidate
		before, after, err = renderChange(db, next)
	}
	return s, before, after.Keeping(before, e.Before.Domain), after, err
}

// repairMainName gives the site its old name back, or finishes the cleanup after
// the commit.
func (m SiteManager) repairMainName(ctx context.Context, db *inventory.Store, e inventory.RouteEdit) error {
	p, err := db.PendingRoute()
	if err != nil {
		return err
	}
	s, before, kept, after, err := moveRoutes(db, e, p)
	if err != nil {
		return err
	}
	if !e.Committed {
		return errors.Join(m.restore(db, p, s, before, kept), m.closeNext(db, s))
	}
	restore, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err = m.router.Restore(restore, kept, after, s); err != nil {
		return err
	}
	if s.Direct() {
		return db.FinishRoute(p.ID, true)
	}
	docker, err := m.connect()
	if err != nil {
		return err
	}
	defer docker.Close()
	previous, _, err := db.Deployment(s, p.Revision-1)
	if err != nil {
		return err
	}
	return m.finishSwitch(ctx, db, docker, p, s, previous)
}
