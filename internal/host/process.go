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
	State, Deployment, Owner string
	Enabled, Draining        bool
	GraceSeconds             int
}

// SetProcess persists the desired state before touching Docker. A repeat
// with identical arguments repairs an interrupted enable or disable.
func (m SiteManager) SetProcess(ctx context.Context, domain string, req site.Process) error {
	if req.Group != "" && (req.Role != "worker" || !site.ValidGroup(req.Group)) || req.Replicas != 0 && (!req.Enabled || req.Role != "worker" || req.Replicas < 1 || req.Replicas > site.MaxReplicas) {
		return errors.New("invalid worker group or replica count")
	}
	if !req.ValidRole() || req.Enabled && req.Validate() != nil || !req.Enabled && len(req.Args) != 0 {
		return errors.New("invalid production process request")
	}
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if !s.CanRunProcesses() || req.Enabled && s.Stopped {
			return errors.New("expected a running PHP, Go or Docker production deployment")
		}
		ps, err := db.Processes(s)
		if err != nil {
			return err
		}
		if req.Role == "worker" {
			ready, e := db.WorkerGroupsReady()
			if e != nil {
				return e
			}
			if ready {
				return m.changeGroup(ctx, db, s, ps, req, false)
			}
			if req.Group != "" || req.Replicas != 0 {
				return errUpgradeWorkers
			}
		}

		idx := slices.IndexFunc(ps, func(p site.Process) bool { return p.Role == req.Role })
		if idx < 0 {
			if !req.Enabled {
				return nil
			}
			if err = m.requireServices(); err != nil {
				return err
			}
			if err = m.admitProcesses(ctx, db, s, 1); err != nil {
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
			if e == nil && status.State == "running" {
				status.Deployment = s.Active.ID
			}
			return e
		}
		return nil
	})
	return
}

// The writer lock fences configuration, deployment and power changes.
// The active SQLite deployment is the only release allowed to start jobs.
func (m SiteManager) syncProcesses(ctx context.Context, db *inventory.Store, s site.Site, drain bool, only string) error {
	if !s.CanRunProcesses() {
		return nil
	}
	ps, err := db.Processes(s)
	if err != nil || len(ps) == 0 {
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
	// Stop the producer first. Resume consumers before scheduling new jobs.
	if !drain && !s.Stopped {
		// A pending scheduler disable must finish even if the worker cannot
		// restart. The query returns scheduler before worker.
		if ps[0].Role == "scheduler" && ps[0].Enabled {
			slices.Reverse(ps)
		}
	}
	for _, p := range ps {
		if only != "" && p.Role != only {
			continue
		}
		if err = m.syncProcess(ctx, db, d, ops, s, p, drain || s.Stopped); err != nil {
			// If the producer cannot drain, leave its consumer available.
			// If the consumer cannot start, do not resume scheduling yet.
			return fmt.Errorf("%s %s incomplete, run site reconcile: %w", s.Domain, p.Role, err)
		}
	}
	return nil
}

func (m SiteManager) syncProcess(ctx context.Context, db *inventory.Store, d candidateEngine, ops processEngine, s site.Site, p site.Process, drain bool) error {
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
		wait, stop := context.WithTimeout(ctx, time.Duration(p.GraceSeconds)*time.Second)
		err = ops.DrainProcess(wait, s, p)
		stop()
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
		return errors.New("process not ready")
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
	if err = ops.StartProcess(ctx, s, p, env); err != nil {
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
	return m.ForceWorkerGroup(ctx, domain, "default", confirm)
}

func (m SiteManager) ForceWorkerGroup(ctx context.Context, domain, group, confirm string) (token string, err error) {
	if !site.ValidGroup(group) {
		return "", errors.New("invalid worker group")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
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
