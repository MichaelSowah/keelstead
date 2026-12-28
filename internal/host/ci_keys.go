// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sshkeys"
)

// allowed asks the list of keys. A server without one knows only old lines. A
// key that is not in the list can only be an old one, too.
func (g Grant) allowed(db *inventory.Store) error {
	ready, err := db.CIReady()
	if err != nil {
		return err
	}
	if !ready {
		if g.Listed {
			return db.TooOld(inventory.CIUpgrade)
		}
		return nil
	}
	k, err := db.CIKey(g.SiteID, g.Actor)
	if errors.Is(err, inventory.CIKeyMissing) && !g.Listed {
		return nil
	}
	if err != nil && !errors.Is(err, inventory.CIKeyMissing) {
		return err
	}
	if err != nil || k.State != inventory.KeyActive || g.Listed && k.Old {
		return inventory.CIStoppedKey
	}
	return nil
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

func (m SiteManager) ssh() (sshkeys.Service, error) {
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
	if s.Direct() {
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
	service, err := m.ssh()
	if err != nil {
		return s, err
	}
	if err = service.Install(ctx, s.ID, key); err != nil || k.State == inventory.KeyActive {
		return s, err
	}
	if err = m.atOnce(ctx, func(db *inventory.Store) error { return db.InstallCIKey(s.ID, key.Fingerprint) }); err != nil {
		_, e := service.Remove(ctx, s.ID, key.Fingerprint)
		return s, errors.Join(err, e)
	}
	m.auditTerminal(ctx, "ci.install", s.ID)
	return s, nil
}

// auditTerminal adds to the log of the dashboard. The change is done, so a
// server whose agent never ran, or a full disk, is no failure of it.
func (m SiteManager) auditTerminal(ctx context.Context, event, target string) {
	if a, err := agent.OpenAdmin(filepath.Join(m.host.data, "queue.db")); err == nil {
		_ = a.Event(ctx, event, target)
		a.Close()
	}
}

// RemoveCI blocks a key for good and then takes its line out. left reports
// another line with the same key, which stays. A key is blocked even if the SSH
// service does not answer.
func (m SiteManager) RemoveCI(ctx context.Context, domain, fingerprint string) (s site.Site, left bool, err error) {
	if s, err = m.recorded(domain); err != nil {
		return
	}
	service, err := m.ssh()
	if err != nil {
		return
	}
	old, unread := oldLine(ctx, service, s.ID, fingerprint)
	if err = m.atOnce(ctx, func(db *inventory.Store) error {
		if ready, e := db.CIReady(); e != nil {
			return e
		} else if !ready {
			return db.TooOld(inventory.CIUpgrade)
		}
		return db.RemoveCIKey(s.ID, fingerprint, old)
	}); err != nil {
		err = errors.Join(err, unread)
		return
	}
	m.auditTerminal(ctx, "ci.remove", s.ID)
	left, err = service.Remove(ctx, s.ID, fingerprint)
	return
}

// oldLine reports whether root's file has a line from before the list.
func oldLine(ctx context.Context, service sshkeys.Service, siteID, fingerprint string) (bool, error) {
	entries, err := service.List(ctx)
	for _, e := range entries {
		if e.Old() && e.SiteID == siteID && e.Fingerprint == fingerprint {
			return true, err
		}
	}
	return false, err
}
