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
	desired, err := processLimits(db)
	if err != nil {
		return err
	}
	return checkProcessLimits(ctx, d, s, desired, extra)
}

func checkProcessLimits(ctx context.Context, d candidateEngine, s site.Site, desired map[string]int64, extra int64) error {
	checker, ok := d.(interface {
		CheckCapacity(context.Context, string, map[string]int64, int64) error
	})
	if !ok {
		return errors.New("host capacity inspection unavailable")
	}
	return checker.CheckCapacity(ctx, s.ServerID, desired, extra)
}

func processLimits(db *inventory.Store) (map[string]int64, error) {
	desired := map[string]int64{}
	items, err := db.Sites()
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.Direct() {
			continue
		}
		if item.Candidate.Open() {
			desired["keelstead-"+item.Candidate.ID] = item.As(item.Candidate).MemoryLimit()
		}
		if item.Stopped || item.Active.ID == "" {
			continue
		}
		desired["keelstead-"+item.Active.ID] = item.MemoryLimit()
		ps, e := db.Processes(item)
		if e != nil {
			return nil, e
		}
		for _, p := range ps {
			if p.Enabled {
				desired[p.ContainerName(item)] = item.MemoryLimit()
			}
		}
	}
	return desired, nil
}

func (m SiteManager) admitProcesses(ctx context.Context, db *inventory.Store, s site.Site, ps []site.Process, n int) error {
	desired, err := processLimits(db)
	if err != nil {
		return err
	}
	return m.checkGrowth(ctx, s, ps, desired, n)
}

func (m SiteManager) checkGrowth(ctx context.Context, s site.Site, ps []site.Process, desired map[string]int64, n int) error {
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	probe, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	s.Candidate = s.Active
	if err := d.CheckBridge(probe, s, ps, n); err != nil {
		return err
	}
	return checkProcessLimits(probe, d, s, desired, int64(n)*s.MemoryLimit())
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

func requireWorkerGroups(db *inventory.Store) error {
	ready, err := db.WorkerGroupsReady()
	if err != nil {
		return err
	}
	if !ready {
		return errUpgradeWorkers
	}
	return nil
}

func (m SiteManager) SuspendedProcesses(ctx context.Context, domain string) (saved []inventory.SuspendedProcess, err error) {
	domain, err = site.Domain(domain)
	if err != nil {
		return nil, err
	}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		if e := requireWorkerGroups(db); e != nil {
			return e
		}
		s, e := db.Site(domain)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID || s.EnvironmentName != "production" || s.Direct() {
			return errors.New("expected a production container site")
		}
		saved, e = db.SuspendedProcesses(ctx, s)
		return e
	})
	return
}

func (m SiteManager) ResumeWorker(ctx context.Context, domain, group string) error {
	if !site.ValidGroup(group) {
		return errors.New("invalid worker group")
	}
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if e := requireWorkerGroups(db); e != nil {
			return e
		}
		if !s.CanRunProcesses() || s.Stopped || s.Mode != "public" {
			return errors.New("resume requires a running production site after public cutover")
		}
		if err := m.requireServices(); err != nil {
			return err
		}
		// Freeze the existing host budget under the writer before entering
		// the transaction. Only the resumed replicas add new demand.
		desired, err := processLimits(db)
		if err != nil {
			return err
		}
		ps, err := db.Processes(s)
		if err != nil {
			return err
		}
		err = db.ResumeWorker(ctx, s, group, func(n int) error {
			return m.checkGrowth(ctx, s, ps, desired, n)
		})
		if err != nil {
			return err
		}
		return m.syncGroup(ctx, db, s, group, nil)
	})
}

func (m SiteManager) ScaleWorkers(ctx context.Context, domain, group string, n int) error {
	if !site.ValidGroup(group) || n < 1 || n > site.MaxReplicas {
		return errors.New("expected a group and 1 to 32 replicas")
	}
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if err := requireWorkerGroups(db); err != nil {
			return err
		}
		if !s.CanRunProcesses() {
			return errors.New("expected an active production container site")
		}
		ps, err := db.Processes(s)
		if err != nil {
			return err
		}
		return m.changeGroup(ctx, db, s, ps, site.Process{Role: "worker", Group: group, Enabled: true, Replicas: n}, true)
	})
}

// Decide from the same snapshot used for the drain, under the writer.
// A later status read cannot distinguish a missing name from removal.
func (m SiteManager) disableGroup(ctx context.Context, db *inventory.Store, s site.Site, ps []site.Process, group string) (bool, error) {
	if group == "" {
		group = "default"
	}
	for _, p := range ps {
		if p.Group != group {
			continue
		}
		if err := db.ResizeWorker(s, p, 0); err != nil {
			return false, err
		}
		if err := m.syncGroup(ctx, db, s, group, nil); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func (m SiteManager) changeGroup(ctx context.Context, db *inventory.Store, s site.Site, ps []site.Process, req site.Process, scale bool) error {
	if req.Group == "" {
		req.Group = "default"
	}
	// Only a new reduction skips old drains. Retrying the same target
	// still checks whether previously stuck containers have finished.
	var priorDrains map[int]bool
	idx := slices.IndexFunc(ps, func(p site.Process) bool { return p.Group == req.Group })
	if idx < 0 {
		if scale {
			return errors.New("enable the worker group before scaling")
		}
		if err := m.requireServices(); err != nil {
			return err
		}
		if err := m.admitProcesses(ctx, db, s, ps, max(1, req.Replicas)); err != nil {
			return err
		}
		if err := db.EnableProcess(s, req); err != nil {
			return err
		}
	} else {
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
				if err := m.admitProcesses(ctx, db, s, ps, req.Replicas-p.Replicas); err != nil {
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

func (m SiteManager) syncGroup(ctx context.Context, db *inventory.Store, s site.Site, group string, priorDrains map[int]bool) error {
	return m.runProcesses(ctx, db, s, processPass{group: group, prior: priorDrains})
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

func (m SiteManager) WorkerGroups(ctx context.Context, domain string) ([]WorkerGroupStatus, error) {
	return m.workerGroups(ctx, domain, "")
}

func (m SiteManager) WorkerGroup(ctx context.Context, domain, group string) (WorkerGroupStatus, error) {
	if !site.ValidGroup(group) {
		return WorkerGroupStatus{}, errors.New("invalid worker group")
	}
	groups, err := m.workerGroups(ctx, domain, group)
	if err != nil || len(groups) == 0 {
		return WorkerGroupStatus{Name: group}, err
	}
	return groups[0], nil
}

func (m SiteManager) workerGroups(ctx context.Context, domain, filter string) (groups []WorkerGroupStatus, err error) {
	domain, err = site.Domain(domain)
	if err != nil {
		return nil, err
	}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		if filter != "" {
			if e := requireWorkerGroups(db); e != nil {
				return e
			}
		}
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
		selected := func(p site.Process) bool { return p.Role == "worker" && (filter == "" || p.Group == filter) }
		if !slices.ContainsFunc(ps, selected) {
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
			if !selected(p) {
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
