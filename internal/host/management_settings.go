// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// ManagementSettings reads a current site's stored settings. Only the values
// that may be shown are decrypted.
func (m SiteManager) ManagementSettings(ctx context.Context, id string) (out management.SiteSettings, err error) {
	var active, started site.Site
	var ps []site.Process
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
			out.HealthPath, out.SPA = "", s.SinglePage(s.Active)
		}
		out.Folder.Active, out.Folder.Files = s.Active.Folder, m.served(s, s.Active)
		if out.Folder.Ready, e = db.FoldersReady(); e != nil {
			return e
		}
		if out.Runtime, e = runtimeSettings(db, s); e != nil {
			return e
		}
		if out.Runtime.Static, e = m.staticModel(db, s); e != nil {
			return e
		}
		if out.Runtime.Proxy, e = m.proxySettings(db, s); e != nil {
			return e
		}
		if s.Direct() {
			return nil
		}
		out.Port, out.MemoryMiB, out.Uploads = s.Port, s.MemoryLimit(), s.Uploads
		out.SavedConfig, out.ActiveConfig = s.Config, s.Active.Config
		out.Managed = slices.Sorted(maps.Keys(s.StagingControls()))
		if s.Uploads {
			out.Mount = "pending"
			ps, e = db.Processes(s)
			if e != nil {
				return e
			}
			if len(ps) > 0 {
				out.ProcessMount = "unknown"
			}
		}
		key, e := os.ReadFile(m.host.key())
		if e != nil {
			return e
		}
		defer clear(key)
		values, e := db.ShownSettings(s, s.Config, key)
		if e != nil {
			return e
		}
		waiting, e := db.ChangedSettings(s, s.Active.Config, s.Config)
		if e != nil {
			return e
		}
		for _, name := range slices.Sorted(maps.Keys(values)) {
			x := values[name]
			v := management.Variable{Name: name, Secret: x.Secret, Hidden: !x.Secret && !x.Visible, Pending: slices.Contains(waiting, name)}
			if x.Visible && !x.Secret {
				v.Value = &x.Value
			}
			v.From = x.Link
			out.Variables = append(out.Variables, v)
		}
		out.Pending = s.Config != s.Active.Config
		if s.Revision > 0 {
			started = s
		}
		if s.Revision > 0 && !s.Stopped {
			active = s
			active.Candidate = s.Active
		}
		return nil
	})
	if err == nil && active.ID != "" {
		probe, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		out.LiveMemoryMiB = m.liveMemory(probe, active)
		if v := out.Runtime.Memory; v.Active == nil && out.LiveMemoryMiB != nil {
			v.Active = *out.LiveMemoryMiB
		}
		if active.Uploads {
			out.Mount, out.ProcessMount = m.uploadMounts(probe, active, ps)
		}
	}
	if err == nil && started.ID != "" {
		out.Folder.Base = m.workingDir(ctx, started)
	}
	return
}

func (m SiteManager) workingDir(ctx context.Context, s site.Site) string {
	select {
	case inspectionSlots <- struct{}{}:
		defer func() { <-inspectionSlots }()
	default:
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	d, err := m.connect()
	if err != nil {
		return ""
	}
	defer d.Close()
	if v, ok := d.(interface {
		WorkingDir(context.Context, site.Site) string
	}); ok {
		return v.WorkingDir(ctx, s)
	}
	return ""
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

func (m SiteManager) uploadMounts(ctx context.Context, s site.Site, ps []site.Process) (string, string) {
	select {
	case inspectionSlots <- struct{}{}:
		defer func() { <-inspectionSlots }()
	default:
		return "unknown", "unknown"
	}
	dir, e := m.host.uploadDir(s, false, siteUser)
	if e != nil {
		return "unknown", "unknown"
	}
	d, e := m.connect()
	if e != nil {
		return "unknown", "unknown"
	}
	defer d.Close()
	check, ok := d.(interface {
		UploadMount(context.Context, site.Site, *site.Process, string) string
	})
	if !ok {
		return "unknown", "unknown"
	}
	web, state := check.UploadMount(ctx, s, nil, dir), ""
	for _, p := range ps {
		got := check.UploadMount(ctx, s, &p, dir)
		if got == "unknown" {
			return web, got
		}
		if state != "pending" {
			state = got
		}
	}
	return web, state
}
