// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// A return to automatic HTTPS has three states: imported, imported while Caddy
// fetches the automatic certificate, and automatic. The journal holds the first
// and the last one, and the one between follows from both.

// returningNames are the names that lose their imported certificate and stay.
func returningNames(old, next site.Site) []string {
	if old.Revision == 0 || old.Private {
		return nil // Caddy has no route for them yet.
	}
	return slices.DeleteFunc(ownNames(next), func(name string) bool {
		_, before := old.Route.Certificate(name)
		_, after := next.Route.Certificate(name)
		return !before || after
	})
}

// renderReturning renders the state between. The tables still hold the imported
// certificates.
func renderReturning(db *inventory.Store, names []string) (routing.Config, error) {
	items, err := db.Sites()
	if err != nil {
		return routing.Config{}, err
	}
	return routing.RenderReturning(items, names)
}

// stored reports whether Caddy already has a valid automatic certificate for
// every name.
func (m SiteManager) stored(s site.Site, names []string) bool {
	router, ok := m.router.(certificateRouter)
	return len(names) == 0 || ok && !slices.ContainsFunc(names, func(name string) bool { return !router.StoredCertificate(s, name) })
}

// awaitAutomatic waits until Caddy has fetched all of them. Visitors get the
// imported certificate meanwhile.
func (m SiteManager) awaitAutomatic(ctx context.Context, s site.Site, names []string) error {
	router, ok := m.router.(certificateRouter)
	if !ok {
		return errNoCertificates
	}
	return eachUntil(ctx, certificateWait, names, func(name string) bool { return router.StoredCertificate(s, name) })
}

// answerAutomatic checks that visitors get the automatic certificate. The key of
// the imported one is deleted after this.
func (m SiteManager) answerAutomatic(ctx context.Context, old, s site.Site, names []string) error {
	if len(names) == 0 {
		return nil
	}
	router, ok := m.router.(certificateRouter)
	if !ok {
		return errNoCertificates
	}
	return eachUntil(ctx, nameWait, names, func(name string) bool {
		imported, _ := old.Route.Certificate(name)
		got := router.NameCertificate(ctx, s, name)
		return (got.Status == "issued" || got.Status == "expiring") && got.Fingerprint != imported.Fingerprint
	})
}

func eachUntil(ctx context.Context, limit time.Duration, names []string, done func(string) bool) error {
	start := time.Now()
	for _, name := range names {
		for !done(name) {
			if time.Since(start) >= limit {
				return fmt.Errorf("%s did not get its certificate: %w", name, routing.ErrCertificate)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(350 * time.Millisecond):
			}
		}
	}
	return nil
}
