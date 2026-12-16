// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

type processEngine interface {
	InspectProcess(context.Context, site.Site, site.Process) (string, error)
	DrainProcess(context.Context, site.Site, site.Process) error
	StartProcess(context.Context, site.Site, site.Process, site.Environment) error
}

type ProcessStatus struct {
	State, Deployment string
	Enabled, Draining bool
	GraceSeconds      int
}

// SetProcess persists the desired state before touching Docker. A repeat
// with identical arguments repairs an interrupted enable or disable.
func (m SiteManager) SetProcess(ctx context.Context, domain string, req site.Process) error {
	if req.Role != "worker" || req.Enabled && req.Validate() != nil || !req.Enabled && len(req.Args) != 0 {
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
		idx := slices.IndexFunc(ps, func(p site.Process) bool { return p.Role == req.Role })
		if idx < 0 {
			if !req.Enabled {
				return nil
			}
			if err = m.requireServices(); err != nil {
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
			if p.Role != role {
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
	var failures []error
	for _, p := range ps {
		if only != "" && p.Role != only {
			continue
		}
		if err = m.syncProcess(ctx, db, d, ops, s, p, drain || s.Stopped); err != nil {
			failures = append(failures, fmt.Errorf("%s %s incomplete, run site reconcile: %w", s.Domain, p.Role, err))
		}
	}
	return errors.Join(failures...)
}

func (m SiteManager) syncProcess(ctx context.Context, db *inventory.Store, d candidateEngine, ops processEngine, s site.Site, p site.Process, drain bool) error {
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
		state = "missing"
	}
	if state == "running" {
		return nil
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
	return ops.StartProcess(ctx, s, p, env)
}

func (m SiteManager) reconcileProcesses(ctx context.Context, db *inventory.Store, h inventory.Server) error {
	items, err := db.Sites()
	if err != nil {
		return err
	}
	var failures []error
	for _, s := range items {
		if s.ServerID != h.ID {
			return errors.New("foreign process environment")
		}
		if err = m.syncProcesses(ctx, db, s, false, ""); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
