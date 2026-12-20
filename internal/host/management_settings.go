// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"maps"
	"slices"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// ManagementSettings reads a current site's stored settings. Application
// settings are listed by name without a key, so nothing is decrypted.
func (m SiteManager) ManagementSettings(ctx context.Context, id string) (out management.SiteSettings, err error) {
	out.Variables = []management.Variable{}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.ActiveEnvironment(ctx, id)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		out.HealthPath = s.Health
		if s.Type == "static" {
			out.HealthPath, out.SPA = "", s.SPA
		}
		if s.Direct() {
			return nil
		}
		out.Port, out.MemoryMiB, out.Uploads = s.Port, s.MemoryLimit(), s.Uploads
		values, e := db.Settings(s, s.Config, nil)
		if e != nil {
			return e
		}
		for _, name := range slices.Sorted(maps.Keys(values)) {
			out.Variables = append(out.Variables, management.Variable{Name: name, Secret: values[name].Secret})
		}
		out.Pending = s.Config != s.Active.Config
		return nil
	})
	return
}
