// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// SiteManager keeps the host checks common to every caller of the site API.
type SiteManager struct {
	host      layout
	services  func() []Check
	supported func() error
	connect   func() (candidateEngine, error)
	router    router
	settles   bool
	tools     siteTools
}

func Sites() SiteManager {
	m := SiteManager{production, Services, Supported, nil, routing.System(), false, siteTools{}}
	m.connect = func() (candidateEngine, error) {
		d, err := engine.Local()
		if err != nil {
			return nil, err
		}
		return m.withSaved(d), nil
	}
	return m
}

func (m SiteManager) withInventory(write bool, fn func(*inventory.Store, inventory.Server) error) error {
	return m.inventoryContext(context.Background(), write, fn)
}

// forAgent returns the manager of the running agent. Its reads first undo a
// write that a killed program left unfinished. Other commands only report it.
func (m SiteManager) forAgent() SiteManager {
	m.settles = true
	return m
}

// settle lets SQLite roll back an unfinished write under the writer lock. A
// busy lock is an error. Its holder may still be writing, so try again later.
func (l layout) settle(ctx context.Context) error {
	// Keep the caller's own admission out of this separate, short one.
	clean, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	guard, err := l.admitWriter(clean)
	if err != nil {
		return err
	}
	defer guard.Close()
	if err = l.checkRestore(); err != nil {
		return err
	}
	if err = private(l.database(), false); err != nil {
		return err
	}
	s, err := inventory.Open(l.database(), false)
	if err != nil {
		return err
	}
	return s.Close()
}

func (l layout) admitWriter(ctx context.Context) (*admission, error) {
	epoch, err := l.restoreEpoch()
	if err != nil {
		return nil, err
	}
	guard, err := waitLock(ctx, l.data)
	if err != nil {
		return nil, err
	}

	current, err := l.restoreEpoch()
	if err != nil || epoch != current {
		guard.Close()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("host restored during admission, inspect the new inventory")
	}
	return guard, nil
}

func (m SiteManager) inventoryContext(ctx context.Context, write bool, fn func(*inventory.Store, inventory.Server) error) error {
	if w, ok := ctx.Value(writerKey{}).(queuedWriter); ok && write {
		return fn(w.db, w.server)
	}
	if err := m.supported(); err != nil {
		return err
	}
	l := m.host
	if err := l.directories(false); err != nil {
		return err
	}
	var guard *admission
	if write {
		var err error
		guard, err = l.admitWriter(ctx)
		if err != nil {
			return err
		}
		if !m.settles {
			// Without the lock.
			defer commandRemoval.spend(func(limit time.Duration) { _ = l.removeAway(ctx, limit) })
		}
		defer guard.Close()
		if owner, ok := ctx.Value(captureKey{}).(*captureOwner); ok {
			owner.file, owner.guard = guard.owner, guard
		}
	}
	if err := l.checkRestore(); err != nil {
		return err
	}
	if err := private(l.database(), false); err != nil {
		return err
	}
	s, err := inventory.Open(l.database(), !write)
	if m.settles && !write && inventory.NeedsRollback(err) {
		if err = l.settle(ctx); err == nil {
			s, err = inventory.Open(l.database(), true)
		}
	}
	if err != nil {
		return err
	}
	defer s.Close()
	if guard != nil {
		s.TrackOperations(guard.claimOperation)
	}
	h, err := s.Server()
	if err != nil {
		return err
	}
	if err = l.verify(s, h); err != nil {
		return err
	}
	if h.Step == "awaiting_confirmation" {
		return ErrPending
	}
	if h.Step != "complete" || len(h.Pending) != 0 {
		return errors.New("host initialization incomplete")
	}
	if write && l == production && ctx.Value(callerKey{}) != apiDisable && ctx.Value(purgeLockKey{}) == nil {
		if err := recoverAPI(ctx, s, h); err != nil {
			return err
		}
	}
	if write && ctx.Value(callerKey{}) != apiDisable && ctx.Value(purgeLockKey{}) == nil {
		// Such an address already answers nobody, so a backup need not wait for
		// Caddy. The agent tries again every minute.
		_ = m.recoverPanel(ctx, s, h)
	}
	if guard == nil {
		return fn(s, h)
	}
	// What a killed program left paused goes now, and afterwards the pause of
	// this change. The agent tries again every minute, so an error here is
	// nothing that a caller could act on.
	_ = m.releasePauses(ctx, s)
	err = fn(s, h)
	if guard.writer != nil {
		_ = m.releasePauses(ctx, s)
	}
	return err
}

func (m SiteManager) Create(spec site.Spec) (item site.Site, err error) {
	if err = site.CheckCustomerDomain(spec.Domain); err != nil {
		return
	}
	if err = spec.Validate(); err != nil {
		return
	}
	err = m.withInventory(true, func(s *inventory.Store, h inventory.Server) error {
		if p, e := s.PendingRetirement(); e != nil {
			return e
		} else if p.ID != "" {
			return fmt.Errorf("finish retiring %s first", p.Domain)
		}
		var e error
		item, e = s.Register(h.ID, spec)
		return e
	})
	return
}

func (m SiteManager) List() (items []site.Site, err error) {
	err = m.withInventory(false, func(s *inventory.Store, h inventory.Server) error {
		var e error
		items, e = s.Sites()
		if e != nil {
			return e
		}
		for _, item := range items {
			if item.ServerID != h.ID {
				return errors.New("site belongs to another server")
			}
		}
		return nil
	})
	if err == nil {
		m.observe(items)
	}
	return
}

func (m SiteManager) recorded(domain string) (item site.Site, err error) {
	domain, err = site.Domain(domain)
	if err != nil {
		return
	}
	err = m.withInventory(false, func(s *inventory.Store, h inventory.Server) error {
		var e error
		item, e = s.Site(domain)
		if e != nil {
			return e
		}
		if item.ServerID != h.ID {
			return errors.New("site belongs to another server")
		}
		return nil
	})
	return
}

// Preview never pulls an image, binds a port or changes the inventory.
// Preview reports a container deployment without contacting Docker. The image
// itself and a folder inside it are checked by the private launch.
func (m SiteManager) Preview(domain, image string, folder *string) (site.Plan, error) {
	if err := site.Image(image); err != nil {
		return site.Plan{}, err
	}
	item, err := m.recorded(domain)
	if err != nil {
		return site.Plan{}, err
	}
	if item.Direct() {
		return site.Plan{}, errContainerOnly
	}
	if item.Repository != "" {
		if err = item.Allows(image); err != nil {
			return site.Plan{}, err
		}
	}
	next := site.Candidate{Image: image, Folder: chosenFolder(item, folder)}
	if err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error { return checkFolderChoice(db, item, next) }); err != nil {
		return site.Plan{}, err
	}
	for _, check := range m.services() {
		if check.Err != nil {
			return site.Plan{}, fmt.Errorf("%s: %w", check.Name, check.Err)
		}
	}
	return site.Plan{Site: item, Image: image, Platform: "linux/" + runtime.GOARCH, Folder: next.Folder}, nil
}

func (m SiteManager) SetMemory(domain string, n int64) error {
	return m.writeSite(domain, func(db *inventory.Store, s site.Site) error { return db.SetMemory(s, n) })
}
