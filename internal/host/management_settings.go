// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// ManagementSettings reads a current site's stored settings. Application
// settings are listed by name without a key, so nothing is decrypted.
func (m SiteManager) ManagementSettings(ctx context.Context, id string) (out management.SiteSettings, err error) {
	var active site.Site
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
		if s.Revision > 0 && !s.Stopped {
			active = s
			active.Candidate = s.Active
		}
		return nil
	})
	if err == nil && active.ID != "" {
		out.LiveMemoryMiB = m.liveMemory(ctx, active)
	}
	return
}

// Never wait for an inspection slot or infer a live limit from the desired one.
func (m SiteManager) liveMemory(ctx context.Context, active site.Site) *int64 {
	select {
	case inspectionSlots <- struct{}{}:
		defer func() { <-inspectionSlots }()
	default:
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	d, err := m.connect()
	if err != nil {
		return nil
	}
	defer d.Close()
	live, err := d.Inspect(ctx, active)
	if err != nil || live.State != "running" || live.MemoryMiB <= 0 {
		return nil
	}
	return &live.MemoryMiB
}
