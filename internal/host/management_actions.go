// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func planHash(values ...any) string {
	data, err := json.Marshal(values)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func registrationBinding(db *inventory.Store, h inventory.Server, spec site.Spec) (agent.Binding, string, error) {
	b := agent.Binding{Server: h.ID}
	v, e := db.BackupSchema()
	if e != nil {
		return b, "", e
	}
	if v < inventory.PurgeSchemaVersion {
		return b, "", agent.ErrActionSchema
	}
	b.Inventory, e = db.InventoryID()
	return b, planHash("register/v1", b, spec), e
}

// Check at preview and submission, then again under the writer at execution.
func registrationReady(db *inventory.Store) error {
	if err := requireSettled(db); err != nil {
		return err
	}
	pending, err := db.PendingRetirement()
	if err != nil {
		return err
	}
	if pending.ID != "" {
		return errors.New("retirement in progress")
	}
	return nil
}

func (m SiteManager) ManagementRegistration(ctx context.Context, a management.Application) (p management.RegistrationPlan, b agent.Binding, err error) {
	spec := a.Spec()
	if err = spec.Validate(); err != nil {
		return
	}
	if err = site.CheckCustomerDomain(spec.Domain); err != nil {
		return
	}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		b, p.Digest, e = registrationBinding(db, h, spec)
		if e != nil {
			return e
		}
		taken, e := db.DomainTaken(ctx, spec.Domain)
		if e != nil {
			return e
		}
		if !taken {
			if e := registrationReady(db); e != nil {
				return e
			}
		}
		p.Application, p.Available, p.Warnings = a, !taken, []string{}
		if spec.Container() {
			p.Memory = (site.Site{}).MemoryLimit()
			p.Bridge = true
			p.Warnings = []string{"capacity_at_deploy"}
		}
		return nil
	})
	return
}

func (m SiteManager) rollbackPlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding) (management.RollbackPlan, error) {
	p := management.RollbackPlan{Domain: s.Domain, CurrentRevision: s.Revision, CurrentRelease: s.Active.ReleaseID, Workers: []management.RollbackGroup{}}
	var e error
	if s.Revision > 0 {
		p.CurrentAt, e = db.Published(s.ID, s.Revision)
		if e != nil {
			return p, e
		}
	}
	switch {
	case s.Stopped:
		p.Refusal = "stopped"
	case s.Candidate.Step == "removing":
		p.Refusal = string(errRemoving)
	case s.Candidate.Open():
		p.Refusal = "candidate_pending"
	case s.Revision < 2:
		p.Refusal = "no_previous"
	}
	if p.Refusal != "" {
		return p, nil
	}
	previous, rev, e := previousRevision(db, s)
	if errors.Is(e, errNoPrevious) {
		p.Refusal = "no_previous"
		return p, nil
	}
	if e != nil {
		return p, e
	}
	if s.Type == "proxy" {
		var code agent.Refusal
		if previous, e = m.usableTarget(ctx, db, s, previous); errors.As(folderRefusal(e), &code) {
			p.Refusal = string(code)
			return p, nil
		} else if e != nil {
			return p, e
		}
		p.Origin, p.Address = previous.Origin.URL, previous.Origin.Address
		p.Publish = exposes(s.Mode, previous.Origin)
		if s.HasForwards() {
			follows, e := db.WantsFollow(s)
			if e != nil {
				return p, e
			}
			now, next := management.TargetOf(s.Active, s.Health, s.Follows), management.TargetOf(previous, s.As(previous).Health, follows)
			p.Proxy = &management.ProxyReview{Current: &now, Next: next, Version: true}
		}
	}
	p.TargetRevision, p.TargetRelease = rev, previous.ReleaseID
	p.CurrentCode, p.TargetCode = m.codeOf(s.Active), m.codeOf(previous)
	if s.Type == "static" {
		p.CurrentStatic, p.Static = staticAnswers(s, s.Active), staticAnswers(s, previous)
	}
	p.TargetAt, e = db.Published(s.ID, rev)
	if e != nil {
		return p, e
	}
	if s.Container() {
		if p.Changed, e = db.ChangedSettings(s, previous.Config, s.Active.Config); e != nil {
			return p, e
		}
	}
	procs, e := db.Processes(s)
	if e != nil {
		return p, e
	}
	for _, pr := range procs {
		if pr.Role == "scheduler" {
			p.Scheduler = pr.Enabled
			continue
		}
		if pr.Slot > 1 {
			continue
		}
		n := pr.Replicas
		if pr.Slot == 0 && pr.Enabled {
			n = 1
		}
		name := pr.Group
		if name == "" {
			name = "default"
		}
		p.Workers = append(p.Workers, management.RollbackGroup{Group: name, Replicas: n})
	}
	if ready, e := db.FoldersReady(); e != nil {
		return p, e
	} else if ready { // As in reviewFolder.
		p.CurrentFolder, p.TargetFolder = &s.Active.Folder, &previous.Folder
		p.CurrentServed, p.TargetServed = m.served(s, s.Active), m.served(s, previous)
	}
	if p.Running, p.Next, p.RanWith, e = takesOver(db, s, previous); e != nil {
		return p, e
	}
	if previous.Listed() || s.Active.Listed() {
		p.Interrupts, p.StartChange = interrupts(s, previous), startChange(s.Active, previous)
		if previous.Listed() {
			folders, e := previous.WritableFolders()
			if e != nil {
				return p, e
			}
			p.Kept = paths(folders)
		}
	}
	if p.PHP, e = phpReview(s, previous, s.MemoryLimit()); e != nil {
		return p, e
	}
	if p.EmptyFolders, e = m.canStartEmpty(db, s, previous); e != nil {
		// The rollback itself says what is wrong.
		p.EmptyFolders = false
	}
	if errors.Is(checkHealthPath(s, s.As(previous).Health), errRuleHealth) {
		p.Refusal = string(errRuleHealth)
		return p, nil
	}
	if !m.hasFiles(previous.Tree) {
		p.Refusal = string(site.FilesMissing)
		return p, nil
	}
	p.Eligible = true
	p.Digest = planHash("rollback/v1", b, p, s.Mode, s.MemoryLimit(), s.Active, previous, procs)
	return p, nil
}

func (m SiteManager) ManagementRollback(ctx context.Context, id string) (management.RollbackPlan, agent.Binding, error) {
	p, b, err := m.managementRollback(ctx, id)
	if err == nil && p.Refusal == string(errRemoving) && m.clearedNow(ctx) {
		return m.managementRollback(ctx, id)
	}
	return p, b, err
}

func (m SiteManager) managementRollback(ctx context.Context, id string) (p management.RollbackPlan, b agent.Binding, err error) {
	ctx = rememberTarget(ctx)
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.ActiveEnvironment(ctx, id)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		identity, e := db.InventoryID()
		if e != nil {
			return e
		}
		b = agent.Binding{Server: h.ID, Inventory: identity, Environment: id, Config: s.Config}
		if p, e = m.rollbackPlan(ctx, db, s, b); e != nil || !p.Eligible {
			return e
		}
		previous, _, e := previousRevision(db, s)
		if e == nil {
			e = m.checkUploadRoom(ctx, s, previous)
		}
		if errors.Is(e, backup.ErrSpace) {
			p.Eligible, p.Refusal, p.Digest = false, "insufficient_storage", ""
			return nil
		}
		return e
	})
	if err == nil && p.Eligible {
		// The same preflight protects the CLI and the API. No writer or queue
		// lock is held while inspecting services, artifacts or the bridge pool.
		r := agent.Request{Operation: "rollback", Domain: p.Domain, ExpectedRevision: p.CurrentRevision, PlanDigest: p.Digest, Publish: p.Publish}
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if _, e := m.bindContext(probe, r, &b, m.host.settledOrOwned); e != nil {
			var reason agent.Refusal
			if errors.As(e, &reason) {
				return p, b, e
			}
			p.Eligible = false
			p.Refusal = "unavailable"
			p.Digest = ""
		}
	}
	return
}
