// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sshkeys"
)

// allowed asks the list of keys. A server without one knows only old lines. A
// key that is not in the list can only be an old one, too. Those from before a
// restore are over.
func (g Grant) allowed(db *inventory.Store) error {
	ready, err := db.CIReady()
	if err != nil {
		return err
	}
	if !ready {
		if g.Listed {
			return db.TooOld(inventory.CIUpgrade)
		}
		return g.unlisted(db)
	}
	k, err := db.CIKey(g.SiteID, g.Actor)
	if errors.Is(err, inventory.CIKeyMissing) && !g.Listed {
		return g.unlisted(db)
	}
	if err != nil && !errors.Is(err, inventory.CIKeyMissing) {
		return err
	}
	if err != nil || k.State != inventory.KeyActive || g.Listed && k.Old {
		return inventory.CIStoppedKey
	}
	return nil
}

func (g Grant) unlisted(db *inventory.Store) error {
	ended, err := db.CILineEnded(g.SiteID, g.Actor)
	if err == nil && ended {
		err = inventory.CIStoppedKey
	}
	return err
}

// ListedCI finds what the line of a new key may do now. It only reads, and
// refuses before anything waits, is downloaded or is started.
func (m SiteManager) ListedCI(siteID, fingerprint string) (g Grant, err error) {
	g = Grant{SiteID: siteID, Actor: fingerprint, Listed: true}
	err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		if e := g.allowed(db); e != nil {
			return e
		}
		k, e := db.CIKey(siteID, fingerprint)
		if e != nil {
			return e
		}
		s, e := db.Site(k.Domain)
		if e != nil {
			return e
		}
		g.Domain, g.Mode = s.Domain, s.Mode
		return nil
	})
	return
}

// atOnce makes one short change of the inventory without the host writer. A
// deployment can hold that one for minutes, and a stolen key could itself keep
// it busy, so Stop may not wait for it. fn changes nothing but the lists of CI.
func (m SiteManager) atOnce(ctx context.Context, fn func(*inventory.Store) error) error {
	// This read checks the server and first settles what a killed program left.
	if err := m.inventoryContext(ctx, false, func(*inventory.Store, inventory.Server) error { return nil }); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		db, err := inventory.OpenAtOnce(m.host.database())
		if err == nil {
			err = errors.Join(fn(db), db.Close())
		}
		if !inventory.Busy(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (m SiteManager) ssh() sshkeys.Service {
	if m.tools.ssh != nil {
		return m.tools.ssh()
	}
	return sshkeys.Root()
}

// InstallCI writes the line of a key that waits and then activates it. If it is
// interrupted between both, the line opens nothing, and running it again
// finishes the work.
func (m SiteManager) InstallCI(ctx context.Context, domain string, key sshkeys.Key) (site.Site, error) {
	s, err := m.recorded(domain)
	if err != nil {
		return s, err
	}
	if !s.TakesCI() {
		return s, errContainerOnly
	}
	var k inventory.CIKey
	if err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		if ready, e := db.CIReady(); e != nil {
			return e
		} else if !ready {
			return db.TooOld(inventory.CIUpgrade)
		}
		var e error
		k, e = db.CIKey(s.ID, key.Fingerprint)
		return e
	}); err != nil {
		if errors.Is(err, inventory.CIKeyMissing) {
			err = inventory.CIKeyNotReady
		}
		return s, err
	}
	switch {
	case k.State == inventory.KeyRemoved || k.Old:
		return s, inventory.CIKeyKnown
	case k.State == inventory.KeyStopped:
		return s, fmt.Errorf("%w; allow it again in the dashboard first", inventory.CIStoppedKey)
	}
	service := m.ssh()
	if err = service.Install(ctx, s.ID, key); err != nil || k.State == inventory.KeyActive {
		return s, err
	}
	if err = m.atOnce(ctx, func(db *inventory.Store) error {
		return db.InstallCIKey(s.ID, key.Fingerprint, func() error { return m.auditTerminal(ctx, "ci.install", s.ID, key.Fingerprint) })
	}); err != nil {
		_, e := service.Remove(ctx, s.ID, key.Fingerprint)
		return s, errors.Join(err, e)
	}
	return s, nil
}

// auditTerminal adds to the log of the dashboard. A server whose agent never ran
// has none. SQLite can save an entry and still report that the context ended, so
// the entry has none that can.
func (m SiteManager) auditTerminal(ctx context.Context, event, target, fingerprint string) error {
	path := filepath.Join(m.host.data, "queue.db")
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	a, err := agent.OpenAdmin(path)
	if err == nil {
		err = errors.Join(a.Event(context.WithoutCancel(ctx), event, target, fingerprint), a.Close())
	}
	if err != nil {
		err = fmt.Errorf("cannot write the log of the dashboard: %w", err)
	}
	return err
}

// auditHas reports an entry of auditTerminal.
func (m SiteManager) auditHas(ctx context.Context, event, about string) (bool, error) {
	path := filepath.Join(m.host.data, "queue.db")
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	a, err := agent.OpenAdmin(path)
	if err != nil {
		return false, err
	}
	defer a.Close()
	return a.HasEvent(ctx, event, about)
}

// RemoveCI blocks a key for good and takes its line out. left reports another
// line with the same key, which stays. One half is done even if the other one
// fails, and the error says which.
func (m SiteManager) RemoveCI(ctx context.Context, domain, fingerprint string) (s site.Site, left bool, err error) {
	if s, err = m.recorded(domain); err != nil {
		return
	}
	if err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		ready, e := db.CIReady()
		if e == nil && !ready {
			e = db.TooOld(inventory.CIUpgrade)
		}
		return e
	}); err != nil {
		return
	}
	service := m.ssh()
	entries, unread := service.List(ctx)
	// A line can be there without an entry: from before the list, or because an
	// installation was cut off and the key ended since.
	line := unread != nil || slices.ContainsFunc(entries, func(e sshkeys.Entry) bool { return e.SiteID == s.ID && e.Fingerprint == fingerprint })
	blocked := m.atOnce(ctx, func(db *inventory.Store) error { return db.RemoveCIKey(s.ID, fingerprint, line) })
	if errors.Is(blocked, inventory.CIKeyMissing) {
		return s, false, blocked
	}
	left, err = service.Remove(ctx, s.ID, fingerprint)
	switch {
	case err != nil && blocked == nil:
		err = fmt.Errorf("the key is blocked and cannot deploy, but its line may still be there: %w", err)
	case err == nil && blocked != nil:
		err = fmt.Errorf("its line is out of root's file, but the key could not be blocked in case the line comes back: %w", blocked)
	case err != nil:
		err = fmt.Errorf("the key may still work: %w", errors.Join(blocked, err))
	}
	// A right that is gone needs no log to be gone.
	_ = m.auditTerminal(ctx, "ci.remove", s.ID, fingerprint)
	return
}
