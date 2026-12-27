// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func observedProcess(ctx context.Context, ops processEngine, s site.Site, p site.Process) string {
	if ops == nil || ctx.Err() != nil {
		return "unknown"
	}
	state, e := ops.InspectProcessHealth(ctx, s, p)
	if e != nil {
		if strings.Contains(e.Error(), "mismatch") || strings.Contains(e.Error(), "conflicting") || strings.Contains(e.Error(), "binding changed") {
			return "conflict"
		}
		return "unknown"
	}
	switch state {
	case "running", "missing", "paused", "stopped", "restarting":
		return state
	case "repeated restarts within two minutes":
		return "restarting"
	}
	return "unknown"
}

func (m SiteManager) ManagementProcesses(ctx context.Context, id string, page, size int, group string) (out management.Processes, err error) {
	out.Groups = []management.ProcessGroup{}
	out.Definitions = management.Catalogue()
	out.Scheduler.State = "disabled"
	out.Owner = "none"
	var s site.Site
	var ps []site.Process
	groups := map[string]management.ProcessGroup{}
	var shown map[string]bool
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		s, e = db.ActiveEnvironment(ctx, id)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		out.Eligible = s.CanRunProcesses() && !s.Candidate.Open()
		out.Stopped = s.Stopped
		if s.Direct() || s.EnvironmentName != "production" {
			return nil
		}
		ps, e = db.Processes(s)
		if e != nil {
			return e
		}
		for _, p := range ps {
			if p.Role == "worker" {
				groups[p.Group] = management.ProcessGroup{Group: p.Group}
				continue
			}
			if owner, e := db.SchedulerOwner(s, p); e != nil {
				out.Owner = "conflict"
			} else if owner != "" {
				out.Owner = "active"
			}
		}
		if shown, e = db.ShownWorkers(s); e != nil {
			return e
		}
		if ready, e := db.CommandsReady(); e != nil {
			return e
		} else if !ready {
			if out.Upgrade, e = db.NextStep(); e != nil {
				return e
			}
		}
		saved, e := db.SuspendedProcesses(ctx, s)
		if e != nil {
			return e
		}
		for _, p := range saved {
			if p.Active || !p.Enabled {
				continue
			}
			r := management.ProcessGroup{Group: p.Group, Definition: management.DefinitionID(p.Process), Drain: p.GraceSeconds, Saved: p.Replicas, State: "suspended"}
			if p.Role == "scheduler" {
				out.Scheduler = r
			} else {
				groups[p.Group] = r
			}
		}
		return nil
	})
	if err != nil {
		return
	}
	names := slices.Sorted(maps.Keys(groups))
	out.Total = len(names)
	if group != "" {
		if _, ok := groups[group]; !ok {
			return out, site.ErrMissing
		}
		names = []string{group}
	} else {
		off := min(out.Total, (page-1)*size)
		names = names[off:min(off+size, out.Total)]
	}
	var ops processEngine
	if len(ps) > 0 && !s.Stopped {
		select {
		case inspectionSlots <- struct{}{}:
			defer func() { <-inspectionSlots }()
			if d, e := m.connect(); e == nil {
				defer d.Close()
				ops, _ = d.(processEngine)
			}
		default:
		}
	}
	probe, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	for _, p := range ps {
		r := out.Scheduler
		if p.Role == "worker" {
			if group != "" && p.Group != group {
				continue
			}
			r = groups[p.Group]
		}
		if r.Definition = management.DefinitionID(p); p.Role == "worker" {
			describeWorker(&r, p, shown[p.Generation])
		}
		r.Drain = p.GraceSeconds
		state := "stopped"
		if !s.Stopped {
			state = observedProcess(probe, ops, s, p)
		}
		if !p.Enabled || p.Draining {
			r.Draining++
			state = "draining"
		} else {
			r.Desired++
			if state == "running" {
				r.Running++
			}
			if state == "unknown" {
				r.Unknown++
			}
		}
		if p.Role == "scheduler" {
			r.State = state
			out.Scheduler = r
			continue
		}
		if group != "" {
			r.Slots = append(r.Slots, management.ProcessSlot{Slot: p.Slot, State: state})
		}
		if state == "conflict" {
			r.State = state
		}
		if p.Enabled && state != "running" && state != "unknown" && out.Blocker == "" && !s.Stopped {
			out.Blocker = fmt.Sprintf("%s #%d", p.Group, p.Slot)
		}
		groups[p.Group] = r
	}
	if out.Scheduler.State == "missing" && out.Scheduler.Desired > 0 && out.Blocker != "" {
		out.Scheduler.State = "blocked"
	}
	if out.Owner == "conflict" {
		out.Scheduler.State = "conflict"
	}
	for _, name := range names {
		r := groups[name]
		if r.State == "" {
			switch {
			case r.Draining > 0:
				r.State = "draining"
			case s.Stopped:
				r.State = "stopped"
			case r.Unknown > 0:
				r.State = "unknown"
			case r.Running < r.Desired:
				r.State = "shortfall"
			default:
				r.State = "running"
			}
		}
		out.Groups = append(out.Groups, r)
	}
	return out, ctx.Err()
}
