// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

func updateReview(s site.Site, digest string) error {
	switch {
	case !s.Container() || digest == "" || s.Allows(s.Repository+"@"+digest) != nil:
		return agent.Refusal("invalid")
	case s.Revision == 0:
		return agent.Refusal("deployment_required")
	case s.Stopped:
		return agent.Refusal("site_stopped")
	case s.Candidate.Open():
		return agent.Refusal("candidate_pending")
	case routing.CheckMode(s.Domain, s.Mode) != nil:
		return agent.Refusal("invalid")
	}
	return nil
}

// updateStages backs up, launches and activates one release of one site.
// Each stage records its intent through the journal it always used, and the
// first failure ends the request. Nothing here decides what was achieved.
func (m SiteManager) updateStages(ctx context.Context, db *inventory.Store, r agent.Request) error {
	guard := ctx.Value(captureKey{}).(*captureOwner).guard
	first, err := db.Site(r.Domain)
	if err != nil {
		return err
	}
	// Another change may have used the gap between two stages.
	next := func(candidate string) error {
		if e := guard.takeTurn(ctx, m.host.data); e != nil {
			return e
		}
		s, e := db.Site(r.Domain)
		if e != nil {
			return e
		}
		open := ""
		if s.Candidate.Open() {
			open = s.Candidate.ID
		}
		if s.ID != first.ID || s.Revision != r.ExpectedRevision || s.Config != first.Config || s.Mode != first.Mode || s.Stopped || open != candidate {
			return agent.Refusal("stale_plan")
		}
		return nil
	}
	if r.Selection.Backup {
		_, err = m.trackRequest(db.RequestID(), "manual", r.Domain, func() (Receipt, error) {
			return m.backup(ctx, r.Domain, agent.Version, "", "")
		})
		if err != nil {
			if !storageError(err) {
				err = errors.Join(agent.Refusal("backup_failed"), err)
			}
			return err
		}
		if err = next(""); err != nil {
			return err
		}
	}
	c, err := m.Launch(ctx, r.Domain, first.Repository+"@"+r.Selection.Digest, r.ExpectedRevision)
	if err != nil {
		return err
	}
	if err = next(c.ID); err != nil {
		return err
	}
	return m.Activate(ctx, r.Domain, c.ID, first.Mode, r.ExpectedRevision)
}

// takeTurn hands the host to rollbacks that are already waiting and takes it
// back when they are done. Everyone else keeps waiting behind the update.
func (a *admission) takeTurn(ctx context.Context, data string) error {
	dir := filepath.Dir(a.path)
	urgent, err := a.stepAside(ctx, dir)
	if err != nil {
		return err
	}
	// The backup slot is only for the backup stage.
	if a.slot != nil {
		err = a.slot.Close()
		a.slot = nil
	}
	if err != nil || !urgent {
		return err
	}
	err = a.writer.Close()
	a.writer = nil
	if err != nil {
		return err
	}
	for urgent {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(budgets(ctx).poll):
		}
		gate, e := gateLock(ctx, dir)
		if e != nil {
			return e
		}
		urgent, err = rollbackWaiting(dir)
		gate.Close()
		if err != nil {
			return err
		}
	}
	if a.writer, err = gateLock(ctx, data); err != nil {
		return err
	}
	gate, err := gateLock(ctx, dir)
	if err != nil {
		return err
	}
	defer gate.Close()
	return a.rename(".active")
}

func (a *admission) stepAside(ctx context.Context, dir string) (bool, error) {
	gate, err := gateLock(ctx, dir)
	if err != nil {
		return false, err
	}
	defer gate.Close()
	// A rollback of this site asked for the host just as its backup ended.
	var flag [1]byte
	if _, err = a.owner.ReadAt(flag[:], 0); err != nil {
		return false, err
	}
	if flag[0] == 1 {
		return false, errYield
	}
	urgent, err := rollbackWaiting(dir)
	if err != nil {
		return false, err
	}
	a.scope.Domains, _ = ctx.Value(targetKey{}).([]string)
	a.scope.IDs = nil
	if err = a.saveScope(); err != nil {
		return false, err
	}
	if urgent {
		return true, a.rename(".turn")
	}
	return false, a.rename(".active")
}

// The caller holds the ticket gate.
func rollbackWaiting(dir string) (bool, error) {
	tickets, err := liveTickets(dir)
	return slices.ContainsFunc(tickets, func(t ticket) bool { return t.kind == emergency }), err
}

func (a *admission) rename(suffix string) error {
	path := strings.TrimSuffix(a.path, filepath.Ext(a.path)) + suffix
	if err := os.Rename(a.path, path); err != nil {
		return err
	}
	a.path = path
	return nil
}

// recoverUpdate repairs the interrupted site first and only then decides
// what the update achieved. It never runs a stage again.
func (m SiteManager) recoverUpdate(j agent.Job, wait time.Duration) agent.Result {
	res := interrupted
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	_ = m.inventoryContext(asCaller(ctx, agentWriter), true, func(db *inventory.Store, h inventory.Server) error {
		if matches, err := db.MatchesInventory(j.Inventory); err != nil || !matches || h.ID != j.Server {
			return err
		}
		state, info, err := db.RequestOutcome(j.ID)
		if err != nil {
			return err
		}
		switch state {
		case "":
			res = agent.Result{State: agent.Failed, Info: "refused before changes"}
			return nil
		case "started":
		default:
			res = agent.Result{State: state, Info: info}
			return nil
		}
		repair := m.repairSite(db, h, j.Environment)
		found, err := interruptedOutcome(db, j.ID)
		if err != nil {
			return err
		}
		if repair != nil && found.State != agent.Switched {
			found = interrupted
		}
		if err = db.FinishInterrupted(j.ID, found.State, found.Info); err == nil {
			res = found
		}
		return err
	})
	return res
}

// repairSite is site reconcile for one site. It must finish before the next
// change to that site, and leaves every other site to the operator.
func (m SiteManager) repairSite(db *inventory.Store, h inventory.Server, id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	items, err := db.Sites()
	if err != nil {
		return err
	}
	var others ticketScope
	domain := ""
	for _, s := range items {
		if s.ID == id {
			domain = s.Domain
		} else {
			others.Domains = append(others.Domains, s.Domain)
		}
	}
	if domain == "" {
		return site.ErrMissing
	}
	p, err := db.PendingRoute()
	if err != nil {
		return err
	}
	if p.ID != "" && p.Domain == domain {
		if err = m.repairRoute(ctx, db, h, p); err != nil {
			return err
		}
	}
	err = errors.Join(m.reconcileCandidates(db, h, others), m.reconcileProcesses(ctx, db, h, others), m.sweepFolderChecks(ctx, db, h, others))
	// An unfinished archive is only wasted space. The next backup retries.
	_ = m.host.cleanCaptures()
	return err
}

// ManagementUpdate reads the stages of one update from the records they
// leave anyway. State and code are the queue's. It also returns what the
// operator can do next and, to continue, the private release this is about.
func (m SiteManager) ManagementUpdate(ctx context.Context, id string, backup bool, state, code string) ([]management.Stage, string, string, error) {
	var u inventory.UpdateSteps
	waiting := false
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		if u, e = db.UpdateSteps(id); e != nil || u.Candidate == "" {
			return e
		}
		items, e := db.Sites()
		for _, s := range items {
			waiting = waiting || s.Candidate.ID == u.Candidate && s.Candidate.Step == "ready"
		}
		return e
	})
	if err != nil {
		return nil, "", "", err
	}
	attempts, err := m.BackupHistory()
	if err != nil {
		return nil, "", "", err
	}
	saved := false
	for _, a := range attempts {
		if a.RequestID == id {
			backup, saved = true, a.State == "complete"
		}
	}
	tested := u.Step == "ready" || u.Step == "discarded" || u.Switched
	stages := []management.Stage{{ID: "backup"}, {ID: "download"}, {ID: "test"}, {ID: "switch"}}
	open := false
	for i, done := range []bool{saved, u.Pulled, tested, u.Switched} {
		s := &stages[i]
		switch {
		case done:
			s.State = "done"
		case i == 0 && !backup:
			s.State = "skipped"
		case state == "queued" || state == "waiting":
			s.State = "pending"
		case state == "background" || state == "running":
			s.State = "pending"
			if !open {
				s.State = "running"
			}
			open = true
		case open:
			s.State = "skipped"
		case state == agent.Failed || state == agent.Cancelled:
			s.State, s.Code, open = "failed", code, true
		default:
			s.State, open = "unknown", true
		}
	}
	if state == agent.Failed || state == agent.Cancelled {
		if waiting {
			return stages, "continue", u.Candidate, nil
		}
		if !tested {
			return stages, "deploy", "", nil
		}
	}
	return stages, "", "", nil
}
