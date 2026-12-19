// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func summary(s site.Site) management.Summary {
	return management.Summary{ID: s.ID, Domain: s.Domain, Type: s.Type, Revision: s.Revision}
}

func (m SiteManager) ManagementList(ctx context.Context, after string, limit int) (items []management.Summary, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		rows, e := db.ManagementPage(ctx, after, limit)
		if e != nil {
			return e
		}
		items = make([]management.Summary, 0, len(rows))
		for _, s := range rows {
			if s.ServerID != h.ID {
				return errors.New("foreign inventory row")
			}
			items = append(items, summary(s))
		}
		return nil
	})
	return
}

// Recheck both journal identity and environment UUID. A later deployment
// may advance the revision without changing who owns its backup history.
func (m SiteManager) ManagementTarget(ctx context.Context, server, inventoryID, id, domain string) error {
	return m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		current, err := db.InventoryID()
		if err != nil {
			return err
		}
		if server != h.ID || inventoryID != current {
			return site.ErrMissing
		}
		s, err := db.ActiveEnvironment(ctx, id)
		if err != nil {
			return err
		}
		if s.ServerID != server || s.Domain != domain {
			return site.ErrMissing
		}
		return nil
	})
}

// ManagementActive checks a page of job bindings in one inventory read. A
// binding is active only on the current server and inventory, with the
// environment still active under the same domain.
func (m SiteManager) ManagementActive(ctx context.Context, targets []management.Target) ([]bool, error) {
	out := make([]bool, len(targets))
	if len(targets) == 0 {
		return out, nil
	}
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		current, err := db.InventoryID()
		if err != nil {
			return err
		}
		for i, t := range targets {
			if t.Server != h.ID || t.Inventory != current {
				continue
			}
			s, err := db.ActiveEnvironment(ctx, t.Environment)
			if errors.Is(err, site.ErrMissing) {
				continue
			}
			if err != nil {
				return err
			}
			out[i] = s.ServerID == t.Server && s.Domain == t.Domain
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Leave control connections available even while Docker is unresponsive.
var inspectionSlots = make(chan struct{}, 2)

func (m SiteManager) ManagementEnvironment(ctx context.Context, id string) (out management.Environment, err error) {
	var s site.Site
	var ps []site.Process
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		s, e = db.ActiveEnvironment(ctx, id)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		ps, e = db.Processes(s)
		return e
	})
	if err != nil {
		return out, err
	}
	out.Summary = summary(s)
	out.State = "unknown"
	switch state := s.State(); state {
	case "registered", "stopped", "local-active", "public-active", "private-pulling", "private-creating", "private-starting", "private-probing", "private-removing", "private-ready":
		out.State = state
	}
	out.SchedulerState = "disabled"
	out.Workers = []management.Worker{}
	if len(ps) > 0 {
		select {
		case inspectionSlots <- struct{}{}:
			defer func() { <-inspectionSlots }()
		default:
			return out, errors.New("inspection busy")
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		d, e := m.connect()
		if e != nil {
			return out, e
		}
		defer d.Close()
		ops, ok := d.(processEngine)
		if !ok {
			return out, errors.New("inspection unavailable")
		}
		for _, p := range ps {
			if e = ctx.Err(); e != nil {
				return out, e
			}
			state, e := ops.InspectProcessHealth(ctx, s, p)
			if e != nil {
				return out, e
			}
			if p.Role == "scheduler" {
				switch state {
				case "running", "stopped", "missing", "restarting", "paused":
					out.SchedulerState = state
				case "repeated restarts within two minutes":
					out.SchedulerState = "restarting"
				default:
					out.SchedulerState = "unknown"
				}
				if p.Draining {
					out.SchedulerState = "draining"
				}
				continue
			}
			if p.Role != "worker" {
				continue
			}
			if p.Group == "" {
				p.Group, p.Replicas = "default", 1
			}
			if len(out.Workers) == 0 || out.Workers[len(out.Workers)-1].Group != p.Group {
				out.Workers = append(out.Workers, management.Worker{Group: p.Group})
			}
			g := &out.Workers[len(out.Workers)-1]
			if p.Enabled {
				g.Desired = p.Replicas
			}
			if state == "running" {
				g.Running++
			}
		}
	}
	out.LastBackupAt, err = m.lastEnvironmentBackup(ctx, s)
	return out, err
}

// Only a retained, completed single-environment receipt proves coverage
// without decrypting a host archive. Attempt scopes can be reused domains.
func (m SiteManager) lastEnvironmentBackup(ctx context.Context, s site.Site) (*string, error) {
	root := m.host.backups()
	if err := private(root, true); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var latest time.Time
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if !backup.ValidID(entry.Name()) {
			continue
		}
		r, e := m.readReceipt(entry.Name())
		// Doctor reports damaged receipts by ID. Keep the latest readable
		// observation available even if another environment lost its receipt.
		if e != nil {
			continue
		}
		if r.ServerID == s.ServerID && r.Scope == s.ID && r.Completed.After(latest) {
			latest = r.Completed
		}
	}
	if latest.IsZero() {
		return nil, nil
	}
	stamp := latest.UTC().Format(time.RFC3339)
	return &stamp, nil
}

// Resolve only a current environment. Execute repeats the binding check
// under admission, before the queue may make its running transition.
func (m SiteManager) ManagementBackup(ctx context.Context, id string, revision int64) (domain string, b agent.Binding, err error) {
	if !backup.ValidID(id) {
		return "", b, site.ErrMissing
	}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.ActiveEnvironment(ctx, id)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID || s.Domain == "" {
			return site.ErrMissing
		}
		if s.Revision != revision {
			return agent.ErrRevision
		}
		inv, e := db.InventoryID()
		if e != nil {
			return e
		}
		b = agent.Binding{Server: h.ID, Inventory: inv, Config: s.Config, Environment: id}
		domain = s.Domain
		return m.host.captureSpace(ctx)
	})
	return
}
