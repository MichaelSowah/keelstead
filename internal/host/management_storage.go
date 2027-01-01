// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/static"
)

// ManagementServerBackups lists the whole-server recovery points, the
// server's daily timer, whether off-site storage is configured, and the
// retired sites. The destination's address and token stay here.
func (m SiteManager) ManagementServerBackups(ctx context.Context) (out management.ServerBackups, err error) {
	var server string
	var kept map[string][]string
	var row scheduleRow
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) (err error) {
		server = h.ID
		if row, out.ScheduleFacts, err = m.scheduleFacts(ctx, db, h, ""); err != nil {
			return err
		}
		if out.Destinations, err = m.destinationNames(db); err != nil {
			return err
		}
		kept, err = db.RetiredKept()
		return err
	})
	if err != nil {
		return
	}
	if out.Items, err = m.listRecoveryPoints(ctx, server, "host"); err != nil {
		return
	}
	// The server's timer is named for the server ID and backs up "host".
	out.Schedule = m.scheduleStatus(ctx, server, "", row)
	switch _, e := m.host.remote(); {
	case e == nil:
		out.Offsite = "configured"
	case errors.Is(e, fs.ErrNotExist):
		out.Offsite = "missing"
	default:
		out.Offsite = "invalid"
	}
	retired, err := m.Retired(ctx)
	if err != nil {
		return
	}
	out.Retired = make([]management.RetiredSite, 0, len(retired))
	for _, r := range retired {
		if r.Server != server {
			continue
		}
		env := "staging"
		if r.Kind == "production" {
			env = "production"
		}
		out.Retired = append(out.Retired, management.RetiredSite{
			ID: r.ID, Domain: r.Domain, Type: r.Type, Environment: env,
			RetiredAt: retiredAt(r.Archived), PurgePending: r.Pending != "", Kept: kept[r.ID],
		})
	}
	return out, nil
}

// retiredAt reads SQLite's CURRENT_TIMESTAMP or RFC 3339; anything else is "".
func retiredAt(s string) string {
	for _, layout := range []string{time.DateTime, time.RFC3339Nano} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return ""
}

// Where each category lives, and how long one request may spend measuring.
var (
	staticRoot   = static.Root
	postgresData = "/var/lib/postgresql"
	imageBytes   = func(ctx context.Context) (int64, error) {
		d, err := engine.Local()
		if err != nil {
			return 0, err
		}
		defer d.Close()
		return d.ImageBytes(ctx)
	}
	measureBudget = 4 * time.Second
)

// ManagementStorage measures the data disk: release images from Docker,
// and backups, static files, uploads and the databases by walking their
// folders. A category not finished within the budget is left null, and so
// is other. Only sizes leave here, never paths or file names.
func (m SiteManager) ManagementStorage(ctx context.Context) (out management.DiskUsage, err error) {
	var st syscall.Statfs_t
	if err = syscall.Statfs(m.host.data, &st); err != nil {
		return
	}
	block := int64(st.Bsize)
	out.TotalBytes = int64(st.Blocks) * block
	out.UsedBytes = out.TotalBytes - int64(st.Bfree)*block
	ctx, cancel := context.WithTimeout(ctx, measureBudget)
	defer cancel()
	names := []string{"images", "backups", "static", "uploads", "postgresql"}
	measure := []func(context.Context) (int64, error){
		imageBytes,
		func(ctx context.Context) (int64, error) { return treeBytes(ctx, m.host.backups()) },
		func(ctx context.Context) (int64, error) { return treeBytes(ctx, staticRoot) },
		func(ctx context.Context) (int64, error) { return treeBytes(ctx, m.host.sites) },
		func(ctx context.Context) (int64, error) { return treeBytes(ctx, postgresData) },
	}
	if mysqlInstalled() {
		names = append(names, "mysql")
		measure = append(measure, func(ctx context.Context) (int64, error) { return treeBytes(ctx, productionMySQL.data) })
	}
	sizes := make([]*int64, len(names))
	var wg sync.WaitGroup
	for i, f := range measure {
		wg.Go(func() {
			if n, e := f(ctx); e == nil && ctx.Err() == nil && n >= 0 {
				sizes[i] = &n
			}
		})
	}
	wg.Wait()
	out.Categories = make([]management.DiskCategory, 0, len(names)+1)
	known := int64(0)
	complete := true
	for i, name := range names {
		out.Categories = append(out.Categories, management.DiskCategory{Name: name, SizeBytes: sizes[i]})
		if sizes[i] == nil {
			complete = false
		} else {
			known += *sizes[i]
		}
	}
	other := management.DiskCategory{Name: "other"}
	if complete {
		n := max(out.UsedBytes-known, 0)
		other.SizeBytes = &n
	}
	out.Categories = append(out.Categories, other)
	return out, nil
}

// treeBytes sums the allocated size of regular files under root without
// following links. A missing root is 0; the walk stops when ctx ends.
func treeBytes(ctx context.Context, root string) (int64, error) {
	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	var total int64
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // removed while walking
		}
		if err != nil {
			return err
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		if s, ok := info.Sys().(*syscall.Stat_t); ok {
			total += s.Blocks * 512
		} else {
			total += info.Size()
		}
		return nil
	})
	return total, err
}
