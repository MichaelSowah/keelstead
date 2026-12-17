// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

var errUpgradeWorkers = errors.New("worker groups require keelstead site worker --upgrade")

// The sole host writer serializes growth with other starts. Count desired
// slots even during recovery. Docker adds live drains, one-offs and orphans.
func processCapacity(ctx context.Context, db *inventory.Store, d candidateEngine, s site.Site, extra int64) error {
	checker, ok := d.(interface {
		CheckCapacity(context.Context, string, map[string]int64, int64) error
	})
	if !ok {
		return errors.New("host capacity inspection unavailable")
	}
	desired := map[string]int64{}
	items, err := db.Sites()
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.Direct() {
			continue
		}
		if item.Candidate.Open() {
			desired["keelstead-"+item.Candidate.ID] = item.MemoryLimit()
		}
		if item.Stopped || item.Active.ID == "" {
			continue
		}
		desired["keelstead-"+item.Active.ID] = item.MemoryLimit()
		ps, e := db.Processes(item)
		if e != nil {
			return e
		}
		for _, p := range ps {
			if p.Enabled {
				desired[p.ContainerName(item)] = item.MemoryLimit()
			}
		}
	}
	return checker.CheckCapacity(ctx, s.ServerID, desired, extra)
}

func (m SiteManager) admitProcesses(ctx context.Context, db *inventory.Store, s site.Site, n int) error {
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	probe, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return processCapacity(probe, db, d, s, int64(n)*s.MemoryLimit())
}

type capacityWarningKey struct{}

func WithCapacityWarning(ctx context.Context, report func(string)) context.Context {
	return context.WithValue(ctx, capacityWarningKey{}, report)
}

// A rollback must never wait for strict admission or fail because of it.
// Report overcommit after the traffic switch, on a bounded best-effort probe.
func warnRollbackCapacity(ctx context.Context, db *inventory.Store, d candidateEngine, s site.Site) {
	report, ok := ctx.Value(capacityWarningKey{}).(func(string))
	if !ok {
		return
	}
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := processCapacity(probe, db, d, s, 0); errors.Is(err, engine.ErrOvercommit) {
		report(err.Error())
	}
}

func (m SiteManager) ScaleWorkers(ctx context.Context, domain, group string, n int) error {
	if !site.ValidGroup(group) || n < 1 || n > site.MaxReplicas {
		return errors.New("expected a group and 1 to 32 replicas")
	}
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if !s.CanRunProcesses() {
			return errors.New("expected an active production container site")
		}
		ready, err := db.WorkerGroupsReady()
		if err != nil {
			return err
		}
		if !ready {
			return errUpgradeWorkers
		}
		ps, err := db.Processes(s)
		if err != nil {
			return err
		}
		return m.changeGroup(ctx, db, s, ps, site.Process{Role: "worker", Group: group, Enabled: true, Replicas: n}, true)
	})
}

func (m SiteManager) changeGroup(ctx context.Context, db *inventory.Store, s site.Site, ps []site.Process, req site.Process, scale bool) error {
	if req.Group == "" {
		req.Group = "default"
	}
	// Only a new reduction skips old drains. Retrying the same target
	// still checks whether previously stuck containers have finished.
	var priorDrains map[int]bool
	idx := slices.IndexFunc(ps, func(p site.Process) bool { return p.Group == req.Group })
	switch {
	case idx < 0:
		if scale {
			return errors.New("enable the worker group before scaling")
		}
		if !req.Enabled {
			return nil
		}
		if err := m.requireServices(); err != nil {
			return err
		}
		if err := m.admitProcesses(ctx, db, s, max(1, req.Replicas)); err != nil {
			return err
		}
		if err := db.EnableProcess(s, req); err != nil {
			return err
		}
	case !req.Enabled:
		if err := db.ResizeWorker(s, ps[idx], 0); err != nil {
			return err
		}
	default:
		p := ps[idx]
		if !p.Enabled {
			return errors.New("finish disabling the worker group first")
		}
		if !scale {
			if req.Replicas != 0 && req.Replicas != p.Replicas {
				return errors.New("use --scale to change the replica count")
			}
			if !slices.Equal(req.Args, p.Args) || req.GraceSeconds != p.GraceSeconds {
				return errors.New("disable and drain the previous command first")
			}
		} else if req.Replicas != p.Replicas {
			if req.Replicas < p.Replicas {
				priorDrains = make(map[int]bool)
				for _, slot := range ps {
					if slot.GroupID == p.GroupID && slot.Draining {
						priorDrains[slot.Slot] = true
					}
				}
			} else {
				for _, slot := range ps {
					if slot.GroupID == p.GroupID && slot.Draining {
						return fmt.Errorf("worker %s slot %d is still draining; wait or use --force", p.Group, slot.Slot)
					}
				}
				if s.Stopped {
					return errors.New("start the site before scaling up")
				}
				if err := m.admitProcesses(ctx, db, s, req.Replicas-p.Replicas); err != nil {
					return err
				}
			}
			if err := db.ResizeWorker(s, p, req.Replicas); err != nil {
				return err
			}
		}
	}
	return m.syncGroup(ctx, db, s, req.Group, priorDrains)
}

// Only touch the requested group. All surplus slots already carry durable
// drain intent. Start their waits together, then retire successes individually.
func (m SiteManager) syncGroup(ctx context.Context, db *inventory.Store, s site.Site, group string, priorDrains map[int]bool) error {
	ps, err := db.Processes(s)
	if err != nil {
		return err
	}
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	ops, ok := d.(processEngine)
	if !ok {
		return errors.New("process control unavailable")
	}
	type result struct {
		p   site.Process
		err error
	}
	done := make(chan result, len(ps))
	pending := 0
	for i := len(ps) - 1; i >= 0; i-- {
		p := ps[i]
		if p.Group != group || p.Enabled || priorDrains[p.Slot] {
			continue
		}
		pending++
		go func() {
			wait, cancel := context.WithTimeout(ctx, time.Duration(p.GraceSeconds)*time.Second)
			defer cancel()
			done <- result{p, ops.DrainProcess(wait, s, p)}
		}()
	}
	var failures []error
	for range pending {
		r := <-done
		if r.err == nil {
			r.err = db.SetProcessState(s, r.p, false, false)
		}
		if r.err != nil {
			failures = append(failures, fmt.Errorf("worker %s slot %d drain incomplete: %w", group, r.p.Slot, r.err))
		}
	}
	if pending != 0 || len(priorDrains) != 0 || s.Stopped {
		return errors.Join(failures...)
	}
	// Serialize creates so every start rechecks available memory after the
	// preceding startup. Cross-group handoff is a separate deployment step.
	for _, p := range ps {
		if p.Group != group {
			continue
		}
		if e := m.syncProcess(ctx, db, d, ops, s, p, false); e != nil {
			failures = append(failures, fmt.Errorf("worker %s slot %d: %w", group, p.Slot, e))
		}
	}
	return errors.Join(failures...)
}

// WorkerGroups reports each bound slot, including retired slots whose
// drain has not completed. Do not expose command arguments in status.
type WorkerGroupStatus struct {
	Name                       string
	Desired, Running, Draining int
	Slots                      []WorkerSlotStatus
}
type WorkerSlotStatus struct {
	Number                       int
	State, Deployment, Container string
	InspectionError              string
	Draining                     bool
}

func (m SiteManager) WorkerGroups(ctx context.Context, domain string) (groups []WorkerGroupStatus, err error) {
	domain, err = site.Domain(domain)
	if err != nil {
		return nil, err
	}
	err = m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.Site(domain)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID || !s.CanRunProcesses() {
			return errors.New("expected a production container site")
		}
		ps, e := db.Processes(s)
		if e != nil {
			return e
		}
		if !slices.ContainsFunc(ps, func(p site.Process) bool { return p.Role == "worker" }) {
			return nil
		}
		d, e := m.connect()
		if e != nil {
			return e
		}
		defer d.Close()
		ops, ok := d.(processEngine)
		if !ok {
			return errors.New("process inspection unavailable")
		}
		probe, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		for _, p := range ps {
			if p.Role != "worker" {
				continue
			}
			state, e := ops.InspectProcessHealth(probe, s, p)
			var inspectionError string
			if e != nil {
				state = "unknown"
				inspectionError = e.Error()
			}
			if p.Group == "" {
				p.Group, p.Replicas, p.Slot = "default", 1, 1
			}
			if len(groups) == 0 || groups[len(groups)-1].Name != p.Group {
				groups = append(groups, WorkerGroupStatus{Name: p.Group})
			}
			g := &groups[len(groups)-1]
			if p.Enabled {
				g.Desired = p.Replicas
			}
			if p.Draining {
				g.Draining++
			}
			if state == "running" {
				g.Running++
				p.DeploymentID = s.Active.ID
			}
			g.Slots = append(g.Slots, WorkerSlotStatus{Number: p.Slot, State: state, Container: p.ContainerID, Deployment: p.DeploymentID, Draining: p.Draining, InspectionError: inspectionError})
		}
		return nil
	})
	return
}
