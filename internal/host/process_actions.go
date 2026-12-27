// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func processSelection(op string, in management.Selection) site.Process {
	role, verb, _ := strings.Cut(op, "-")
	req := site.Process{Role: role, Group: in.Group, Replicas: in.Replicas, GraceSeconds: in.Drain, Enabled: verb == "enable" || op == management.SaveWorker}
	if in.Definition == management.OwnWorker {
		req.Args, _ = site.CommandWords(in.Command) // The review names what is wrong.
	} else if req.Enabled {
		req.Args = management.ResolveDefinition(role, in.Definition, in.Group, in.Queues)
	}
	return req
}

func (m SiteManager) processPlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	const stale = agent.Refusal("stale_plan")
	if !s.CanRunProcesses() {
		return p, agent.Refusal("deployment_required")
	}
	if s.Candidate.Open() {
		return p, agent.Refusal("production_candidate_pending")
	}
	ps, e := db.Processes(s)
	if e != nil {
		return p, e
	}
	req := processSelection(p.Action, in)
	save := p.Action == management.SaveWorker
	if save {
		if e = checkWorker(db, s, in, req); e != nil {
			return p, e
		}
	}
	p.Memory = s.MemoryLimit()
	found := false
	for _, x := range ps {
		if x.Enabled {
			if x.Role == "worker" {
				p.Workers++
			} else {
				p.Scheduler = true
			}
		}
		if x.Role != req.Role || x.Group != req.Group {
			continue
		}
		found = true
		p.Timeout = x.GraceSeconds
		p.Definition = management.DefinitionID(x)
		if x.Enabled {
			p.Current++
		}
		if x.Draining {
			p.Draining++
		}
	}
	target := req.Replicas
	if req.Role == "scheduler" && req.Enabled {
		target = 1
	}
	if p.Draining > 0 && (req.Enabled || p.Current == 0 || target == p.Current) {
		return p, agent.Refusal("drain_pending")
	}
	if req.Enabled {
		if found && !save || req.Validate() != nil || s.Allows(s.Active.Image) != nil {
			return p, stale
		}
		p.Definition, p.Command, p.Timeout = in.Definition, req.Args, in.Drain
	} else if !found || p.Current == 0 || target == p.Current {
		return p, stale
	}
	delta := target - p.Current
	p.Delta = int64(delta) * p.Memory
	if delta > 0 {
		if s.Stopped {
			return p, agent.Refusal("site_stopped")
		}
		if p.Draining > 0 {
			return p, agent.Refusal("drain_pending")
		}
	}
	probe, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	if d, err := m.connect(); err == nil {
		defer d.Close()
		active := s
		active.Candidate = s.Active
		if bridge, ok := d.(interface {
			BridgeHeadroom(context.Context, site.Site, []site.Process) (engine.BridgeRoom, error)
		}); ok {
			if room, err := bridge.BridgeHeadroom(probe, active, ps); err == nil {
				p.Headroom = &room.Free
			}
		}
		if req.Enabled {
			check, ok := d.(interface {
				CheckDefinition(context.Context, site.Site, []string) string
			})
			if !ok {
				return p, agent.Refusal("image_unverified")
			}
			if code := check.CheckDefinition(probe, active, req.Args); code != "" {
				return p, agent.Refusal(code)
			}
		}
	} else if delta > 0 {
		return p, agent.Refusal("unavailable")
	}
	if delta > 0 {
		if e = m.admitProcesses(probe, db, s, ps, delta); e != nil {
			return p, processRefusal(e)
		}
	}
	// Free endpoints are volatile. Recheck them rather than treating them as intent.
	bound := p
	bound.Headroom = nil
	b.Action = ""
	p.Plan = planHash("process/v1", b, bound, in, s.Spec, s.Active, s.Candidate, s.Stopped, s.Uploads, ps)
	return p, nil
}

func processRefusal(e error) agent.Refusal {
	var bridge *engine.BridgeCapacityError
	if errors.As(e, &bridge) {
		return "network_capacity"
	}
	if errors.Is(e, engine.ErrOvercommit) || errors.Is(e, engine.ErrInsufficientMemory) {
		return "capacity"
	}
	return "unavailable"
}

type processOutcome struct {
	code  string
	cause error
}

func (e *processOutcome) Error() string { return e.cause.Error() }
func (e *processOutcome) Unwrap() error { return e.cause }

// Every branch of a joined error must be known. An old drain is a
// warning on a successful further reduction, not a new failed stop.
func processCode(err error) string {
	switch e := err.(type) {
	case *processOutcome:
		return e.code
	case interface{ Unwrap() []error }:
		code := "prior_drain"
		for _, cause := range e.Unwrap() {
			switch processCode(cause) {
			case "":
				return ""
			case "drain_pending":
				code = "drain_pending"
			case "start_failed":
				if code == "prior_drain" {
					code = "start_failed"
				}
			}
		}
		return code
	case interface{ Unwrap() error }:
		return processCode(e.Unwrap())
	}
	return ""
}

func (m SiteManager) processRequest(ctx context.Context, db *inventory.Store, r agent.Request) agent.Result {
	req := processSelection(r.Operation, *r.Selection)
	var e error
	if r.Operation == management.SaveWorker {
		if e = m.saveWorker(ctx, r.Domain, req); processCode(e) == "drain_pending" {
			return agent.Result{State: agent.Failed, Info: "drain_pending"}
		}
	} else if r.Operation == "worker-scale" {
		e = m.ScaleWorkers(ctx, r.Domain, req.Group, req.Replicas)
	} else {
		e = m.SetProcess(ctx, r.Domain, req)
	}
	jobs, err := db.RequestJobs(r.ID)
	if err != nil {
		return interrupted
	}
	if len(jobs) == 0 {
		return agent.Result{State: agent.Failed, Info: string(processRefusal(e))}
	}
	if e != nil && ctx.Err() == nil {
		switch code := processCode(e); code {
		case "prior_drain":
			return agent.Result{State: agent.Success, Info: "drain_pending"}
		case "drain_pending", "start_failed":
			return agent.Result{State: agent.Failed, Info: code}
		}
	}
	if e != nil {
		return agent.Result{State: agent.Review, Info: "desired state saved, inspect processes and reconcile"}
	}
	return agent.Result{State: agent.Success, Info: "complete"}
}
