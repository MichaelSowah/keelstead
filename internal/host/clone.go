// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// CloneBaseline only journals the source identity. No staging application is
// registered until its isolated resources and restricted routing are available.
func (m SiteManager) CloneBaseline(source, target string, expected int64, checkID string) (b site.CloneBaseline, err error) {
	target, err = site.Domain(target)
	if err != nil {
		return
	}
	err = m.writeSite(source, func(db *inventory.Store, prod site.Site) error {
		var e error
		b, e = db.CloneBaseline(prod, target, expected, checkID)
		return e
	})
	return
}
