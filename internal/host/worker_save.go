// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// checkWorker refuses what the form of a worker group cannot have.
func checkWorker(db *inventory.Store, s site.Site, in management.Selection, req site.Process) error {
	if s.Stopped {
		return agent.Refusal("site_stopped")
	}
	if in.Definition != management.OwnWorker {
		return nil
	}
	if ready, err := db.CommandsReady(); err != nil {
		return err
	} else if !ready {
		return needs32(db)
	}
	if req.Validate() != nil {
		return site.InField(management.FieldCommand, agent.Refusal("invalid"))
	}
	return nil
}

// saveWorker makes a worker group what the form says, in one job. If it exists
// and runs something else, its workers finish their work first. The old command
// stays the saved one until the last of them is gone. So a kill or a worker
// that does not finish never leaves the group without a command.
func (m SiteManager) saveWorker(ctx context.Context, domain string, req site.Process) error {
	if req.Validate() != nil || !site.ValidGroup(req.Group) || req.Replicas < 1 || req.Replicas > site.MaxReplicas {
		return errors.New("invalid worker group")
	}
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if err := requireWorkerGroups(db); err != nil {
			return err
		}
		if !s.CanRunProcesses() || s.Stopped {
			return errors.New("expected a running production container site")
		}
		ps, err := db.Processes(s)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(ps, func(p site.Process) bool { return p.Role == "worker" && p.Group == req.Group })
		if i < 0 {
			err = m.changeGroup(ctx, db, s, ps, req, false)
			return errors.Join(err, db.ShowWorker(s, req.Group))
		}
		old := ps[i]
		if slices.Equal(old.Args, req.Args) && old.GraceSeconds == req.GraceSeconds {
			if err = db.ShowWorker(s, req.Group); err != nil {
				return err
			}
			return m.changeGroup(ctx, db, s, ps, req, true)
		}
		return m.replaceGroup(ctx, db, s, ps, old, req)
	})
}

func (m SiteManager) replaceGroup(ctx context.Context, db *inventory.Store, s site.Site, ps []site.Process, old, req site.Process) error {
	var slots []site.Process
	for _, p := range ps {
		if p.Role != "worker" || p.Group != req.Group {
			continue
		}
		if !p.Enabled || p.Draining {
			return &processOutcome{"drain_pending", errors.New("finish the previous drain of this worker group first")}
		}
		slots = append(slots, p)
	}
	if err := m.requireServices(); err != nil {
		return err
	}
	if more := req.Replicas - old.Replicas; more > 0 {
		if err := m.admitProcesses(ctx, db, s, ps, more); err != nil {
			return err
		}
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
	if err = db.SetDrainIntent(s, slots, true); err != nil {
		return err
	}
	if err = drainWorkers(ctx, db, ops, s, slots); err != nil {
		// Those that are gone start again with the old command.
		return errors.Join(err, m.runProcesses(ctx, db, s, processPass{group: req.Group, resume: true}))
	}
	if err = db.ReplaceWorker(s, old, req); err != nil {
		return errors.Join(err, m.syncGroup(ctx, db, s, req.Group, nil))
	}
	return m.syncGroup(ctx, db, s, req.Group, nil)
}

// describeWorker says what a group runs, unless only the terminal knows it.
func describeWorker(r *management.ProcessGroup, p site.Process, shown bool) {
	r.Definition = management.DefinitionID(p)
	laravel := r.Definition == "laravel-queue-v1" && len(p.Args) == 4
	switch {
	case !shown:
		r.Hidden = r.Definition == "" || laravel
	case r.Definition == "":
		r.Definition, r.Command = management.OwnWorker, p.Args
	case laravel:
		r.Queues = strings.TrimPrefix(p.Args[3], "--queue=")
	}
}
