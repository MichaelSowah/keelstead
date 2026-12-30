// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// protectRouter keeps the files of protected sites that Caddy reads besides the
// Caddyfile: names, password hashes, the networks of Cloudflare and the secret
// for the checks of Keelstead.
type protectRouter interface {
	WriteProtection(routing.Protection, bool) (bool, error)
	SweepProtection(map[string]bool) error
	TryProtected(context.Context, routing.Config, routing.Protection) error
	VerifyProtection(context.Context, site.Site) error
	Reload(context.Context) error
}

var errNoProtection = errors.New("this router cannot protect a site")

// namesRequired refuses basic authentication without anybody who could enter.
const namesRequired = agent.Refusal("names_required")

// cloudflareNetworks is the list in use.
func cloudflareNetworks(db *inventory.Store) ([]netip.Prefix, error) {
	list, err := db.CloudflareNetworks()
	if err != nil || len(list.Networks) > 0 {
		return list.Networks, err
	}
	return site.ShippedCloudflare(), nil
}

// protectionOf is what Caddy needs for a site with this route, once a change of
// its names is done. The caller clears it.
func (m SiteManager) protectionOf(db *inventory.Store, s site.Site, change inventory.VisitorChange) (p routing.Protection, err error) {
	p.SiteID = s.ID
	if !s.Route.Guarded() {
		return p, nil
	}
	if s.Route.Rules.CloudflareOnly {
		if p.Networks, err = cloudflareNetworks(db); err != nil {
			return p, err
		}
	}
	if !s.Route.Asks() {
		return p, nil
	}
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return p, err
	}
	defer clear(key)
	logins, err := db.VisitorLogins(s, key)
	if err != nil {
		return p, err
	}
	for _, v := range change.After(logins) {
		p.Logins = append(p.Logins, routing.Login{Name: v.Name, Hash: bytes.Clone(v.Hash)})
	}
	for _, v := range logins {
		clear(v.Hash)
	}
	if len(p.Logins) == 0 {
		return p, namesRequired
	}
	return p, nil
}

// protect writes the files of one site before Caddy needs them.
func (m SiteManager) protect(db *inventory.Store, s site.Site, change inventory.VisitorChange, changed bool) (reload bool, err error) {
	if !s.Route.Guarded() {
		return false, nil
	}
	router, ok := m.router.(protectRouter)
	if !ok {
		return false, errNoProtection
	}
	p, err := m.protectionOf(db, s, change)
	defer p.Clear()
	if err != nil {
		return false, err
	}
	return router.WriteProtection(p, changed)
}

// repairProtection writes the files of all protected sites again as the
// inventory has them, like repairCertificates. It reports whether Caddy must
// load them.
func (m SiteManager) repairProtection(db *inventory.Store) (reload bool, err error) {
	items, err := db.Sites()
	if err != nil {
		return false, err
	}
	var problems []error
	for _, s := range items {
		again, err := m.protect(db, s, inventory.VisitorChange{All: true}, false)
		if err != nil {
			problems = append(problems, fmt.Errorf("the protection of %s: %w", s.Domain, err))
		}
		reload = reload || again
	}
	return reload, errors.Join(problems...)
}

func (m SiteManager) reloadProtection(ctx context.Context) error {
	router, ok := m.router.(protectRouter)
	if !ok {
		return errNoProtection
	}
	return router.Reload(ctx)
}

// sweepProtection deletes the files of sites that are not protected any more,
// and those of a change that was cut off. While a change is open it leaves
// everything, because Caddy can use the files of both sides.
func (m SiteManager) sweepProtection(db *inventory.Store) error {
	router, ok := m.router.(protectRouter)
	if !ok {
		return nil
	}
	if e, err := db.PendingRouteEdit(); err != nil || e.ID != "" {
		return err
	}
	if p, err := db.PendingRoute(); err != nil || p.ID != "" {
		return err
	}
	items, err := db.Sites()
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, s := range items {
		if s.Route.Guarded() {
			used[s.ID] = s.Route.Asks()
		}
	}
	return router.SweepProtection(used)
}

// sweepRouteFiles deletes what no route needs any more.
func (m SiteManager) sweepRouteFiles(db *inventory.Store) error {
	return errors.Join(m.sweepCertificates(db), m.sweepProtection(db))
}
