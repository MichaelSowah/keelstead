// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

func processLabel(p site.Process) string {
	if p.GroupID == "" {
		return p.Role
	}
	return fmt.Sprintf("worker %s slot %d", p.Group, p.Slot)
}

var errSchedulerDrain = errors.New("scheduler drain incomplete")

func drainSlot(ctx context.Context, ops processEngine, s site.Site, p site.Process) error {
	wait, cancel := context.WithTimeout(ctx, time.Duration(p.GraceSeconds)*time.Second)
	defer cancel()
	p.Draining = true
	err := ops.DrainProcess(wait, s, p)
	if ctx.Err() == nil && (errors.Is(err, engine.ErrLegacyScheduler) || errors.Is(err, context.DeadlineExceeded) || err != nil && wait.Err() == context.DeadlineExceeded) {
		return &processOutcome{"drain_pending", err}
	}
	return err
}

// Inspect Docker concurrently, but commit each completed drain on the
// writer goroutine. No start may race a sibling's identity check.
func drainWorkers(ctx context.Context, db *inventory.Store, ops processEngine, s site.Site, workers []site.Process) error {
	type result struct {
		p   site.Process
		err error
	}
	done := make(chan result, len(workers))
	for i := len(workers) - 1; i >= 0; i-- {
		p := workers[i]
		go func() { done <- result{p, drainSlot(ctx, ops, s, p)} }()
	}
	var failures []error
	for range workers {
		r := <-done
		if r.err == nil {
			r.err = db.SetProcessState(s, r.p, r.p.Enabled, false)
		}
		if r.err != nil {
			failures = append(failures, fmt.Errorf("%s drain incomplete: %w", processLabel(r.p), r.err))
		}
	}
	return errors.Join(failures...)
}

func drainAll(ctx context.Context, db *inventory.Store, ops processEngine, s site.Site, ps []site.Process) error {
	if err := db.SetDrainIntent(s, ps, true); err != nil {
		return err
	}
	// Processes orders the single scheduler before all workers.
	if p := ps[0]; p.Role == "scheduler" {
		err := drainSlot(ctx, ops, s, p)
		if err != nil {
			return errors.Join(fmt.Errorf("%w: %w", errSchedulerDrain, err), db.SetDrainIntent(s, ps, false))
		}
		if err = db.SetProcessState(s, p, p.Enabled, false); err != nil {
			return errors.Join(fmt.Errorf("cannot record scheduler drain: %w", err), db.SetDrainIntent(s, ps, false))
		}
		ps = ps[1:]
	}
	return drainWorkers(ctx, db, ops, s, ps)
}

type processPass struct {
	drain, resume bool
	only, group   string
	prior         map[int]bool
	releaseWeb    func() error
}

func (m SiteManager) syncProcesses(ctx context.Context, db *inventory.Store, s site.Site, drain bool, only string) error {
	return m.runProcesses(ctx, db, s, processPass{drain: drain, only: only})
}

// A failed request may already have exhausted its deadline. Resume only
// confirmed exits on abort. Reconciliation can retry outstanding drains.
func (m SiteManager) resumeProcesses(db *inventory.Store, s site.Site, abort bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return m.runProcesses(ctx, db, s, processPass{resume: abort})
}

func (m SiteManager) runProcesses(ctx context.Context, db *inventory.Store, s site.Site, pass processPass) (err error) {
	if !pass.drain && yields(s) {
		return nil // They start when the next version is gone. See removeCandidate.
	}
	if pass.group == "" && pass.only == "" {
		// Cron jobs stop first and start last. Any site with a container can
		// have them, also staging, whatever its workers do.
		if pass.drain {
			if err = m.pauseCron(ctx, db, s); err != nil {
				return err
			}
		} else {
			defer func() { err = errors.Join(err, db.ResumeCron(s.ID)) }()
		}
	}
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
	defer func() {
		if err != nil {
			err = fmt.Errorf("%s background work incomplete, run site reconcile: %w", s.Domain, err)
		}
	}()
	if pass.drain || s.Stopped && pass.group == "" && pass.only == "" {
		return drainAll(ctx, db, ops, s, ps)
	}
	// A disable is independent of the health of all other processes.
	if pass.only == "scheduler" {
		return m.syncProcess(ctx, db, d, ops, s, ps[0], true, nil)
	}
	drains := m.finishPending(ctx, db, d, ops, s, ps, pass)
	if s.Stopped {
		return drains
	}
	// An incomplete drain cannot prevent independent repairs.
	return errors.Join(drains, m.startWanted(ctx, db, d, ops, s, pass))
}

func (m SiteManager) finishPending(ctx context.Context, db *inventory.Store, d candidateEngine, ops processEngine, s site.Site, ps []site.Process, pass processPass) error {
	if pass.resume {
		return nil
	}
	var failures []error
	var pending []site.Process
	for _, p := range ps {
		if !p.Draining && p.Enabled {
			continue
		}
		if p.Role == "scheduler" {
			if pass.group == "" && pass.only == "" {
				if e := m.syncProcess(ctx, db, d, ops, s, p, true, nil); e != nil {
					// Never signal another worker while the old producer may still run.
					return fmt.Errorf("scheduler drain incomplete: %w", e)
				}
			}
			continue
		}
		if pass.group != "" && p.Group != pass.group {
			continue
		}
		if pass.prior[p.Slot] {
			failures = append(failures, &processOutcome{"prior_drain", fmt.Errorf("%s is still draining, wait or use --force", processLabel(p))})
			continue
		}
		pending = append(pending, p)
	}
	return errors.Join(errors.Join(failures...), drainWorkers(ctx, db, ops, s, pending))
}

// Only inventory labels may enter queue results. Underlying Docker errors
// belong to the direct operator, never the request journal.
type handoffError struct {
	pending []string
	cause   error
}

func (e *handoffError) Error() string { return e.cause.Error() }
func (e *handoffError) Unwrap() error { return e.cause }

func (m SiteManager) startWanted(ctx context.Context, db *inventory.Store, d candidateEngine, ops processEngine, s site.Site, pass processPass) error {
	ps, err := db.Processes(s)
	if err != nil {
		return err
	}
	var batch engine.WorkerStarts
	start := func(p site.Process) error {
		e := m.syncProcess(ctx, db, d, ops, s, p, false, &batch)
		if errors.Is(e, engine.ErrInsufficientMemory) && pass.releaseWeb != nil && pass.releaseWeb() == nil {
			e = m.syncProcess(ctx, db, d, ops, s, p, false, &batch)
		}
		if e != nil {
			return fmt.Errorf("%s: %w", processLabel(p), e)
		}
		return nil
	}
	var scheduler site.Process
	var startErrors []error
	for _, p := range ps {
		if p.Role == "scheduler" {
			scheduler = p
			continue
		}
		if !p.Enabled || p.Draining || pass.group != "" && p.Group != pass.group {
			continue
		}
		if e := start(p); e != nil {
			startErrors = append(startErrors, e)
		}
	}
	if e := batch.Wait(ctx); e != nil {
		startErrors = append(startErrors, e)
	}
	// Refresh names and bindings before the final readiness probe.
	ps, err = db.Processes(s)
	if err != nil {
		return errors.Join(errors.Join(startErrors...), err)
	}
	pending, ready := workerReadiness(ctx, ops, s, ps)
	blocked := errors.Join(errors.Join(startErrors...), ready)
	// Readiness gates startup only. Handoffs and explicit drains already
	// stop the scheduler before this pass. A worker failure must never
	// interrupt a scheduler running on the committed deployment.
	if blocked == nil && scheduler.Enabled && !scheduler.Draining && pass.only == "" {
		if e := start(scheduler); e != nil {
			pending = append(pending, "scheduler")
			blocked = e
		}
	}
	// Keep reporting a scheduling gap on retries. A worker failure by
	// itself does not tell us whether an existing scheduler is running.
	if blocked != nil && scheduler.Enabled && !scheduler.Draining {
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		state, e := ops.InspectProcess(probe, s, scheduler)
		cancel()
		if e == nil && schedulerAwaitingStart(scheduler, state) {
			blocked = fmt.Errorf("scheduler was not started, scheduled tasks are off: %w", blocked)
		}
	}
	if len(pending) > 0 {
		return &handoffError{pending, blocked}
	}
	return blocked
}

func workerReadiness(ctx context.Context, ops processEngine, s site.Site, ps []site.Process) ([]string, error) {
	var failures []error
	var pending []string
	for _, p := range ps {
		if p.Role != "worker" || !p.Enabled {
			continue
		}
		state := "draining"
		var err error
		if !p.Draining {
			probe, cancel := context.WithTimeout(ctx, 5*time.Second)
			state, err = ops.InspectProcess(probe, s, p)
			cancel()
		}
		if err == nil && state == "running" {
			continue
		}
		label := processLabel(p)
		pending = append(pending, label)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", label, err))
		} else {
			failures = append(failures, &processOutcome{"start_failed", fmt.Errorf("%s %s", label, state)})
		}
	}
	return pending, errors.Join(failures...)
}
