// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// UpgradeWorkers changes the whole host inventory. Serialize it with
// restores and captures, without requiring or modifying Docker.
func (m SiteManager) UpgradeWorkers(ctx context.Context) error {
	return m.inventoryContext(asCaller(ctx, exclusive), true, func(db *inventory.Store, _ inventory.Server) error {
		if err := requireSettled(db); err != nil {
			return err
		}
		return db.UpgradeWorkers()
	})
}

type processEngine interface {
	CheckNoWorker(context.Context, site.Site) error
	RunningWorker(context.Context, site.Site, site.Process) (string, error)
	InspectProcessHealth(context.Context, site.Site, site.Process) (string, error)
	InspectProcess(context.Context, site.Site, site.Process) (string, error)
	DrainProcess(context.Context, site.Site, site.Process) error
	StartProcess(context.Context, site.Site, site.Process, site.Environment) error
}

type ProcessStatus struct {
	State, Deployment, Owner, BlockedBy string
	Enabled, Draining                   bool
	GraceSeconds                        int
}

// SetProcess persists the desired state before touching Docker. A repeat
// with identical arguments repairs an interrupted enable or disable.
func (m SiteManager) SetProcess(ctx context.Context, domain string, req site.Process) error {
	_, err := m.setProcess(ctx, domain, req)
	return err
}

// DisableWorkerGroup reports whether this call finished disabling a group.
// A missing group is a successful no-op, including on a retry.
func (m SiteManager) DisableWorkerGroup(ctx context.Context, domain, group string) (bool, error) {
	if !site.ValidGroup(group) {
		return false, errors.New("invalid worker group")
	}
	return m.setProcess(ctx, domain, site.Process{Role: "worker", Group: group})
}

func (m SiteManager) setProcess(ctx context.Context, domain string, req site.Process) (bool, error) {
	if req.Group != "" && (req.Role != "worker" || !site.ValidGroup(req.Group)) || req.Replicas != 0 && (!req.Enabled || req.Role != "worker" || req.Replicas < 1 || req.Replicas > site.MaxReplicas) {
		return false, errors.New("invalid worker group or replica count")
	}
	if !req.ValidRole() || req.Enabled && req.Validate() != nil || !req.Enabled && len(req.Args) != 0 {
		return false, errors.New("invalid production process request")
	}
	var disabledGroup bool
	err := m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		groups, err := db.WorkerGroupsReady()
		if err != nil {
			return err
		}
		if !groups && (req.Group != "" || req.Replicas != 0) {
			return errUpgradeWorkers
		}
		if !s.CanRunProcesses() || req.Enabled && s.Stopped {
			return errors.New("expected a running PHP, Go or Docker production deployment")
		}
		ps, err := db.Processes(s)
		if err != nil {
			return err
		}
		if req.Role == "worker" && groups {
			if req.Enabled {
				return m.changeGroup(ctx, db, s, ps, req, false)
			}
			disabledGroup, err = m.disableGroup(ctx, db, s, ps, req.Group)
			return err
		}

		idx := slices.IndexFunc(ps, func(p site.Process) bool { return p.Role == req.Role })
		if idx < 0 {
			if !req.Enabled {
				return nil
			}
			if err = m.requireServices(); err != nil {
				return err
			}
			if err = m.admitProcesses(ctx, db, s, ps, 1); err != nil {
				return err
			}

			if err = db.EnableProcess(s, req); err != nil {
				return err
			}
		} else {
			p := ps[idx]
			if req.Enabled {
				if !p.Enabled || !slices.Equal(p.Args, req.Args) || p.GraceSeconds != req.GraceSeconds {
					return errors.New("disable and drain the previous command first")
				}
			} else if err = db.SetProcessState(s, p, false, true); err != nil {
				return err
			}
		}
		// A retry after a committed switch may find both roles absent.
		// Use the normal worker-first order for every scheduler enable.
		// Disabling must still work when its worker cannot start.
		if req.Role == "scheduler" && req.Enabled {
			return m.syncProcesses(ctx, db, s, false, "")
		}
		return m.syncProcesses(ctx, db, s, false, req.Role)
	})
	return disabledGroup && err == nil, err
}

func (m SiteManager) ProcessStatus(ctx context.Context, domain, role string) (status ProcessStatus, err error) {
	domain, err = site.Domain(domain)
	if err != nil {
		return
	}
	err = m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.Site(domain)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID || !s.CanRunProcesses() {
			return errors.New("expected a PHP, Go or Docker production deployment")
		}
		ps, e := db.Processes(s)
		if e != nil {
			return e
		}
		status.State = "disabled"
		for _, p := range ps {
			if p.Role != role || role == "worker" && p.Group != "" && p.Group != "default" {
				continue
			}
			d, e := m.connect()
			if e != nil {
				return e
			}
			defer d.Close()
			ops, ok := d.(processEngine)
			if !ok {
				return errors.New("process control unavailable")
			}
			status.Enabled, status.Draining, status.GraceSeconds = p.Enabled, p.Draining, p.GraceSeconds
			if role == "scheduler" {
				status.Owner, e = db.SchedulerOwner(s, p)
				if e != nil {
					return e
				}
			}
			probe, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			status.State, e = ops.InspectProcess(probe, s, p)
			if e != nil {
				return e
			}
			if status.State == "running" {
				status.Deployment = s.Active.ID
			} else if !s.Stopped && schedulerAwaitingStart(p, status.State) {
				if _, blocked := workerReadiness(probe, ops, s, ps); blocked != nil {
					status.BlockedBy = blocked.Error()
				}
			}
			return nil
		}
		return nil
	})
	return
}

func schedulerAwaitingStart(p site.Process, state string) bool {
	return p.Role == "scheduler" && p.Enabled && !p.Draining && (state == "missing" || state == "stopped")
}

func (m SiteManager) syncProcess(ctx context.Context, db *inventory.Store, d candidateEngine, ops processEngine, s site.Site, p site.Process, drain bool, batch *engine.WorkerStarts) error {
	// Earlier slots in this pass may now have different container IDs
	// or have left a legacy name. Refresh under the same writer before
	// asking Docker to validate siblings, including after a partial start.
	if p.Role == "worker" && len(p.Peers) > 1 {
		current, err := db.Processes(s)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(current, func(q site.Process) bool {
			return q.GroupID == p.GroupID && q.Slot == p.Slot && q.Generation == p.Generation
		})
		if i < 0 {
			return errors.New("worker slot changed during synchronization")
		}
		p = current[i]
	}

	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.GraceSeconds+45)*time.Second)
	defer cancel()
	state, err := ops.InspectProcess(ctx, s, p)
	if err != nil {
		return err
	}
	if drain && state == "missing" && p.Enabled && !p.Draining {
		return nil
	}
	if drain || !p.Enabled || p.Draining || state == "stopped" {
		// Persist before signalling. A timed out stop may still complete in
		// Docker even after the caller returns and observes a running process.
		if !p.Draining {
			if err = db.SetProcessState(s, p, p.Enabled, true); err != nil {
				return err
			}
		}
		err = drainSlot(ctx, ops, s, p)
		if err != nil {
			return err
		}
		if err = db.SetProcessState(s, p, p.Enabled, false); err != nil {
			return err
		}
		if drain || !p.Enabled {
			return nil
		}
		p.Draining = false
		p.Legacy, p.ContainerID, p.DeploymentID = false, "", ""
		state = "missing"
	}
	if p.Role == "scheduler" {
		owner, err := db.SchedulerOwner(s, p)
		if err != nil {
			return err
		}
		if owner == "" || owner != s.Active.ID {
			return errors.New("no scheduler owner for active deployment")
		}
	}
	bind := func() error {
		if p.GroupID == "" || p.ContainerID != "" {
			return nil
		}
		id, e := ops.RunningWorker(ctx, s, p)
		if e != nil {
			return e
		}
		return db.BindWorker(s, p, id)
	}
	if state == "running" {
		return bind()
	}
	if state != "missing" {
		return &processOutcome{"start_failed", errors.New("process not ready")}
	}
	if err = m.requireServices(); err != nil {
		return err
	}
	s.Candidate = s.Active
	if err = checkReady(ctx, d, s); err != nil {
		return err
	}
	env, err := m.environment(db, s, s.Active.Config)
	if err != nil {
		return err
	}
	// A confirmed missing legacy container must never be recreated with
	// the old name. Clear its binding durably before Docker create.
	if p.Legacy || p.ContainerID != "" {
		if err = db.SetProcessState(s, p, true, false); err != nil {
			return err
		}
		p.Legacy, p.ContainerID, p.DeploymentID = false, "", ""
	}
	if starter, ok := ops.(interface {
		StartWorker(context.Context, site.Site, site.Process, site.Environment, *engine.WorkerStarts) error
	}); ok && p.GroupID != "" && batch != nil {
		err = starter.StartWorker(ctx, s, p, env, batch)
	} else {
		err = ops.StartProcess(ctx, s, p, env)
	}
	if err != nil {
		// Only a verified absence or a non-running process is conclusive.
		// Keep inspection failures and ambiguous starts for review.
		if ctx.Err() == nil {
			if state, e := ops.InspectProcess(ctx, s, p); e == nil && (state == "missing" || state == "stopped" || state == "restarting") {
				return &processOutcome{"start_failed", err}
			}
		}
		return err
	}
	return bind()
}

func (m SiteManager) checkUnrecordedWorker(ctx context.Context, db *inventory.Store, s site.Site) error {
	ps, err := db.Processes(s)
	if err != nil || slices.ContainsFunc(ps, func(p site.Process) bool { return p.Role == "worker" }) {
		return err
	}
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	ops, ok := d.(processEngine)
	if !ok {
		return errors.New("process inspection unavailable")
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return ops.CheckNoWorker(probe, s)
}

func (m SiteManager) reconcileProcesses(ctx context.Context, db *inventory.Store, h inventory.Server, busy ticketScope) error {
	items, err := db.Sites()
	if err != nil {
		return err
	}
	groups, err := db.WorkerGroupsReady()
	if err != nil {
		return err
	}
	var failures []error
	for _, s := range items {
		if busy.has(s.Domain) {
			continue
		}
		if s.ServerID != h.ID {
			return errors.New("foreign process environment")
		}
		if groups && s.CanRunProcesses() {
			if err = m.checkUnrecordedWorker(ctx, db, s); err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", s.Domain, err))
				continue
			}
		}

		if err = m.syncProcesses(ctx, db, s, false, ""); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

type emergencyWorker interface {
	InspectProcess(context.Context, site.Site, site.Process) (string, error)
	RemoveExitedWorker(context.Context, site.Site, site.Process) error
	WorkerID(context.Context, site.Site, site.Process) (string, error)
	ForceWorker(context.Context, site.Site, site.Process, string) error
}

func (m SiteManager) ForceWorker(ctx context.Context, domain, confirm string) (token string, err error) {
	return m.forceWorker(ctx, domain, "", confirm)
}

func (m SiteManager) ForceWorkerGroup(ctx context.Context, domain, group, confirm string) (token string, err error) {
	if !site.ValidGroup(group) {
		return "", errors.New("invalid worker group")
	}
	return m.forceWorker(ctx, domain, group, confirm)
}

func (m SiteManager) forceWorker(ctx context.Context, domain, group, confirm string) (token string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if group == "" {
			group = "default"
		} else if e := requireWorkerGroups(db); e != nil {
			return e
		}
		if !s.CanRunProcesses() {
			return errors.New("expected production deployment")
		}
		ps, e := db.Processes(s)
		if e != nil {
			return e
		}
		var stuck []site.Process
		for _, p := range ps {
			if p.Role == "worker" && p.Draining && (p.Group == group || group == "default" && p.Group == "") {
				stuck = append(stuck, p)
			}
		}
		if len(stuck) == 0 {
			return errors.New("try a graceful worker drain first")
		}
		d, e := m.connect()
		if e != nil {
			return e
		}
		defer d.Close()
		ops, ok := d.(emergencyWorker)
		if !ok {
			return errors.New("worker removal unavailable")
		}
		if confirm == "" {
			// Finish clean exits without waiting for or signalling live peers.
			// For an enabled slot, clear its binding for later reconciliation.
			running := stuck[:0]
			for _, p := range stuck {
				state, err := ops.InspectProcess(ctx, s, p)
				if err != nil {
					return err
				}
				switch state {
				case "running", "restarting":
					running = append(running, p)
					continue
				case "missing", "stopped":
					if err = ops.RemoveExitedWorker(ctx, s, p); err != nil {
						return err
					}
				default:
					return errors.New("unknown draining worker state")
				}
				if err = db.SetProcessState(s, p, p.Enabled, false); err != nil {
					return err
				}
			}
			stuck = running
			if len(stuck) == 0 {
				return nil
			}
		}

		// Processes orders slots numerically. Verify the entire immutable
		// set before removing any member, then recheck each ID in Docker.
		hash := sha256.New()
		fmt.Fprintf(hash, "force-worker-v2/%s/%s/%s/%d/%s", s.ServerID, s.ID, s.Active.ID, s.Revision, group)
		ids := make([]string, len(stuck))
		for i, p := range stuck {
			ids[i], e = ops.WorkerID(ctx, s, p)
			if e != nil {
				return e
			}
			if ids[i] == "" || p.ContainerID != "" && ids[i] != p.ContainerID {
				return errors.New("worker binding changed")
			}
			fmt.Fprintf(hash, "/%s/%s/%d/%s/%t", p.GroupID, p.Generation, p.Slot, ids[i], p.Enabled)
		}
		token = fmt.Sprintf("%x", hash.Sum(nil))
		if confirm == "" {
			return nil
		}
		if confirm != token {
			return errors.New("worker set changed; repeat --check")
		}
		for i, p := range stuck {
			if e = ops.ForceWorker(ctx, s, p, ids[i]); e != nil {
				return e
			}
			if e = db.SetProcessState(s, p, p.Enabled, false); e != nil {
				return e
			}
		}
		return nil
	})
	return
}

type SchedulerReview = engine.SchedulerReview

// ForceScheduler is CLI-only. Review never changes the desired state.
func (m SiteManager) ForceScheduler(ctx context.Context, domain, confirm string) (target SchedulerReview, token string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		ps, e := db.Processes(s)
		if e != nil {
			return e
		}
		if !s.CanRunProcesses() || len(ps) == 0 || !ps[0].LaravelScheduler() {
			return errors.New("expected an existing Laravel scheduler")
		}
		p := ps[0]
		d, e := m.connect()
		if e != nil {
			return e
		}
		defer d.Close()
		ops, ok := d.(interface {
			ReviewScheduler(context.Context, site.Site, site.Process) (SchedulerReview, error)
			ForceScheduler(context.Context, site.Site, site.Process, string) error
		})
		if !ok {
			return errors.New("scheduler recovery unavailable")
		}
		target, e = ops.ReviewScheduler(ctx, s, p)
		if e != nil {
			return e
		}
		if target.ID == "" {
			return errors.New("missing scheduler identity")
		}
		binding := fmt.Sprintf("force-scheduler-v1/%s/%s/%s/%d/%s/%t/%t/%s", s.ServerID, s.ID, s.Active.ID, s.Revision, p.Generation, p.Enabled, p.Draining, target.ID)
		token = fmt.Sprintf("%x", sha256.Sum256([]byte(binding)))
		if confirm == "" {
			return nil
		}
		if token != confirm {
			return errors.New("scheduler changed; repeat --check")
		}
		if e = ops.ForceScheduler(ctx, s, p, target.ID); e != nil {
			return e
		}
		return db.SetProcessState(s, p, p.Enabled, false)
	})
	return
}
