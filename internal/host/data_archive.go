// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type archiveReview struct {
	plan                       management.DeploymentPlan
	binding                    agent.Binding
	domain, scope, destination string
	receipt                    Receipt
}

func (l layout) reviewedRemote() (*backup.Remote, string, error) {
	budget := metadataBudget(metadataLimit)
	raw, err := budget.read(filepath.Join(l.config, "offsite.json"))
	if err != nil {
		return nil, "", err
	}
	defer clear(raw)
	remote, err := backup.NewRemote(raw)
	if err != nil {
		return nil, "", err
	}
	return remote, planHash("offsite/v1", raw), nil
}

func (m SiteManager) archivePlan(ctx context.Context, db *inventory.Store, h inventory.Server, id, op string, in management.Selection) (v archiveReview, err error) {
	if !management.BackupAction(op) || management.ServerAction(op) != (id == "") {
		return v, agent.Refusal("invalid")
	}
	inv, e := db.InventoryID()
	if e != nil {
		return v, e
	}
	v.binding = agent.Binding{Server: h.ID, Inventory: inv, Environment: id}
	v.plan = management.DeploymentPlan{Action: op}
	if id == "" {
		v.scope = "host"
		v.binding.Environment = h.ID
		v.plan.Domain = "SERVER"
		v.plan.ServerID = h.ID
	} else {
		s, e := db.ActiveEnvironment(ctx, id)
		if e != nil {
			return v, e
		}
		if s.ServerID != h.ID || s.Recovery {
			return v, agent.Refusal("unavailable")
		}
		if in.Archive == "" {
			if e = m.checkSaved(db, id); e != nil {
				return v, e
			}
		}
		v.domain, v.scope = s.Domain, id
		v.binding.Config = s.Config
		v.plan.Domain, v.plan.Revision, v.plan.Config = s.Domain, s.Revision, s.Config
	}
	v.plan.Scope = v.scope
	if in.Archive != "" {
		budget := metadataBudget(catalogueBudget)
		row, r, e := m.catalogueArchive(in.Archive, h.ID, &budget)
		if e != nil || row.State != "present" || r.Scope != v.scope {
			return v, agent.Refusal("not_found")
		}
		v.receipt = r
	} else if e := m.wholeScope(db, id); e != nil {
		return v, e
	} else if e := m.host.captureSpace(ctx); e != nil {
		if storageError(e) {
			return v, agent.Refusal("insufficient_storage")
		}
		return v, e
	}
	if op == "host-push" || op == "site-push" || op == "site-backup-offsite" || in.Mode == "offsite" {
		_, v.destination, e = m.host.reviewedRemote()
		if e != nil {
			return v, agent.Refusal("unavailable")
		}
	}
	v.plan.Plan = planHash("archive/v1", v.plan, v.binding, in, v.receipt, v.destination)
	return v, nil
}

// wholeScope checks the databases of everything a new backup would hold.
func (m SiteManager) wholeScope(db *inventory.Store, id string) error {
	sites, err := db.Sites()
	if err != nil {
		return err
	}
	return wholeDatabases(slices.DeleteFunc(sites, func(s site.Site) bool { return id != "" && s.ID != id })...)
}

type archiveBatch struct {
	host                 SiteManager
	request, destination string
	pins                 []*os.File
	archives             []Receipt
	partial              bool
}

func (x *archiveBatch) Close() {
	for _, f := range x.pins {
		f.Close()
	}
	x.pins = nil
}
func (x *archiveBatch) pin(r Receipt) error {
	f, e := lock(filepath.Join(x.host.host.backups(), r.ID))
	if e != nil {
		return e
	}
	x.pins = append(x.pins, f)
	x.archives = append(x.archives, r)
	return nil
}
func (x *archiveBatch) process(ctx context.Context, r Receipt, allow func() bool) error {
	kind := "verify"
	if x.destination != "" {
		kind = "offsite"
	}
	_, err := x.host.trackRequest(x.request, kind, r.ID, func() (Receipt, error) {
		receipt, e := x.host.readReceipt(r.ID)
		if e != nil || !reflect.DeepEqual(receipt, r) {
			return r, errors.New("archive receipt changed")
		}
		if e = checkArchive(ctx, filepath.Join(x.host.host.backups(), r.ID, backup.Archive), r); e != nil {
			return r, e
		}
		if ctx.Err() != nil || kind == "verify" {
			return r, ctx.Err()
		}
		remote, d, e := x.host.host.reviewedRemote()
		if e != nil || d != x.destination {
			return r, errors.New("destination changed")
		}
		return r, x.host.sendChecked(backup.WithSendGuard(ctx, func() bool {
			_, now, e := x.host.host.reviewedRemote()
			return e == nil && now == d && allow()
		}), remote, r)
	})
	return err
}

func (x *archiveBatch) Run(ctx context.Context, allow func() bool) agent.Result {
	for _, r := range x.archives {
		if e := x.process(ctx, r, allow); e != nil {
			if errors.Is(e, errAttemptHistory) {
				return interrupted
			}
			if x.destination != "" {
				return agent.Result{State: agent.Failed, Info: "transfer_failed"}
			}
			return agent.Result{State: agent.Failed, Info: "verification_failed"}
		}
	}
	if x.partial {
		return agent.Result{State: agent.Failed, Info: "partial_backup"}
	}
	return agent.Result{State: agent.Success, Info: x.archives[0].ID}
}

// The caller receives pinned archives only after the writer, ticket and
// capture slot are released. Never wait for the I/O lane inside admission.
func (m SiteManager) ArchiveAction(wait context.Context, j agent.Job, r agent.Request, start func() bool) (agent.Result, agent.ArchiveWork) {
	result := agent.Result{State: "waiting"}
	x := &archiveBatch{host: m, request: j.ID}
	id, domain := j.Environment, r.Domain
	if management.ServerAction(j.Operation) {
		id, domain = "", ""
	}
	capture := r.Selection.Archive == ""
	if capture {
		wait = standalone(targets(wait, domain), agentCopy)
		wait.Value(captureKey{}).(*captureOwner).request = j.ID
	} else {
		wait = asCaller(wait, agentWriter)
	}
	var ready bool
	err := m.inventoryContext(wait, true, func(db *inventory.Store, h inventory.Server) error {
		v, e := m.archivePlan(wait, db, h, id, j.Operation, *r.Selection)
		if e != nil || v.plan.Plan != r.PlanDigest || v.domain != domain || v.binding.Environment != j.Environment || v.binding.Inventory != j.Inventory || v.binding.Server != j.Server {
			result = deploymentRefusal(e)
			return nil
		}
		x.destination = v.destination
		if !capture {
			if e = x.pin(v.receipt); e != nil {
				return e
			}
		}
		if !start() {
			return nil
		}
		result = interrupted
		if !capture {
			ready = true
			return nil
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(wait), 6*time.Hour)
		defer cancel()
		if e = db.BeginRequest(j.ID, j.Operation, j.Environment, j.Fingerprint); e != nil {
			return e
		}
		ctx = context.WithValue(ctx, writerKey{}, queuedWriter{db, h})
		receipt, e := m.trackRequest(j.ID, "manual", v.scope, func() (Receipt, error) {
			return m.backup(ctx, domain, agent.Version, "", "")
		})
		if ctx.Value(captureKey{}).(*captureOwner).guard.writer == nil {
			return errors.New("lost capture writer")
		}
		local := agent.Result{State: agent.Failed, Info: "backup_failed"}
		var partial *PartialBackup
		var fresh *Receipt
		switch {
		case e == nil:
			local = agent.Result{State: agent.Success, Info: receipt.ID}
			if id == "" {
				fresh = m.pendingBackupReceipt(ctx, db, receipt.ID)
			}
		case receipt.ID != "" || errors.Is(e, errAttemptHistory) || errors.Is(e, database.ErrDumpCleanup):
			local = interrupted
		case errors.Is(e, errYield) || errors.Is(e, context.Canceled):
			local = agent.Result{State: agent.Cancelled, Info: "backup stopped"}
		case errors.As(e, &partial) && len(partial.Saved) > 0:
			local.Info = "partial_backup"
			x.partial = true
		case storageError(e):
			local.Info = agent.BackupStorageFailure
		}
		if e = db.FinishRequest(local.State, local.Info); e != nil {
			return e
		}
		if fresh != nil {
			_ = m.finishBackupReceipt(ctx, db, *fresh)
		}
		result = local
		if x.destination != "" && (x.partial || local.State == agent.Success) {
			sets := []Receipt{receipt}
			if x.partial {
				sets = partial.Saved
			}
			for _, set := range sets {
				current, e := m.readReceipt(set.ID)
				if e != nil || current.ServerID != h.ID || current.SHA256 != set.SHA256 || x.pin(current) != nil {
					result = agent.Result{State: agent.Failed, Info: "transfer_failed"}
					return nil
				}
			}
			ready = true
		}
		return nil
	})
	if err == nil && ready {
		return result, x
	}
	x.Close()
	if result.State == "waiting" && err != nil && wait.Err() == nil && !errors.Is(err, errReserved) {
		result = agent.Result{State: agent.Failed, Info: "unavailable"}
	}
	return result, nil
}

// No network request during recovery. Count only final, uniquely linked
// evidence. A capture journal proves local publication, never transfer.
func (m SiteManager) RecoverArchive(j agent.Job, r agent.Request) agent.Result {
	if r.Selection == nil {
		return interrupted
	}
	id, kind := r.Selection.Archive, "offsite"
	if id == "" {
		local := m.Recover(j)
		if local.Info == "partial_backup" && r.Selection.Mode != "local" {
			return interrupted
		}
		if local.State != agent.Success || r.Selection.Mode == "local" {
			return local
		}
		id = local.Info
	} else if j.Operation == "site-verify" || j.Operation == "host-verify" {
		kind = "verify"
	}
	if !backup.ValidID(id) {
		return interrupted
	}
	rows, e := m.BackupHistory()
	if e != nil {
		return interrupted
	}
	found := false
	for _, a := range rows {
		if a.RequestID != j.ID || a.Kind != kind {
			continue
		}
		if found || a.State != "complete" || a.Scope != id || a.Archive != id || a.Finished.Before(a.Started) {
			return interrupted
		}
		found = true
	}
	if !found {
		return interrupted
	}
	return agent.Result{State: agent.Success, Info: id}
}
