// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// certificateReader is implemented by the system router. Test routers can leave
// certificates unknown.
type certificateReader interface {
	NameCertificate(context.Context, site.Site, string) routing.Certificate
}

// nameChecks is how many names of one site are checked at the same time.
const nameChecks = 8

// nameRows describes the names of a site as visitors have them now. What the
// inventory knows about an imported certificate is there without Caddy too, so
// its end is never hidden.
func (m SiteManager) nameRows(ctx context.Context, s site.Site, imported []inventory.SavedCertificate) []management.Domain {
	var rows []management.Domain
	names := ownNames(s)
	slices.Sort(names[1:])
	for _, name := range names {
		d := management.Domain{Domain: name, Name: name, Main: name == s.Domain, Mode: management.NameServes, Source: "automatic", Status: "unknown"}
		if slices.Contains(s.Route.Redirecting(), name) {
			d.Mode = management.NameRedirects
		}
		for _, c := range imported {
			if slices.Contains(c.Names, name) {
				d.Source, d.Issuer, d.Fingerprint, d.ExpiresAt = "imported", c.Issuer, c.Fingerprint, stamp(c.NotAfter)
				if now := time.Now(); now.After(c.NotAfter) {
					d.Status = "invalid"
				} else if c.NotAfter.Sub(now) <= routing.RenewByHand {
					d.Status = "renew_by_hand"
				}
			}
		}
		if s.Revision == 0 {
			d.Status = "none"
		}
		rows = append(rows, d)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	points := m.tools.points
	if points == nil {
		points = domainPoints
	}
	var reader certificateReader
	if r, ok := m.router.(certificateReader); ok && s.Revision > 0 {
		select {
		case certificateSlots <- struct{}{}:
			defer func() { <-certificateSlots }()
			reader = r
		default:
		}
	}
	slots := make(chan struct{}, nameChecks)
	var wait sync.WaitGroup
	for i := range rows {
		d := &rows[i]
		wait.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if s.Revision > 0 && !s.Private {
				var err error
				if d.DNS, err = points(ctx, d.Name); err != nil {
					d.DNS = "unknown"
				}
			}
			if reader == nil {
				return
			}
			c := reader.NameCertificate(ctx, s, d.Name)
			if d.Source == "imported" {
				if c.Status != "unknown" {
					d.Status = c.Status
				}
				return
			}
			d.Status, d.Issuer, d.Fingerprint, d.ExpiresAt = c.Status, c.Issuer, c.Fingerprint, stamp(c.NotAfter)
		})
	}
	wait.Wait()
	return rows
}

func stamp(at time.Time) *string {
	if at.IsZero() {
		return nil
	}
	text := at.UTC().Format(time.RFC3339)
	return &text
}
