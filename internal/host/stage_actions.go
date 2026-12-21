// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

// One reviewed policy per production UUID. Never resolve a path supplied
// by a client. Re-read at execution and pass the same bytes to the seeder.
func (l layout) stagePolicy(id string) (string, []byte, error) {
	root := filepath.Join(l.config, "staging-masks")
	path := filepath.Join(root, id+".json")
	if err := private(root, true); err != nil {
		return "", nil, err
	}
	if err := private(path, false); err != nil {
		return "", nil, err
	}
	f, e := os.Open(path)
	if e != nil {
		return "", nil, e
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, 65537))
	if e != nil || len(raw) > 65536 {
		return "", nil, errors.New("invalid stage policy")
	}
	if _, e = postgres.ParseMask(raw); e != nil {
		return "", nil, e
	}
	return uuid.NewHash(sha256.New(), uuid.MustParse(id), raw, 8).String(), raw, nil
}

func allocation(op string) bool { return op == "stage-create" || op == "stage-seed" }

func (m SiteManager) clonePlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	const stale = agent.Refusal("stale_plan")
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if s.ID != s.ApplicationID || s.Revision < 1 || s.Stopped || s.Config != s.Active.Config || s.Candidate.Open() || registrationReady(db) != nil {
		return p, stale
	}
	if _, _, found, e := db.StagingCopy(ctx, s); e != nil || found {
		return p, stale
	}
	if taken, e := db.DomainTaken(ctx, in.StageDomain); e != nil {
		return p, e
	} else if taken {
		return p, agent.Refusal("domain_taken")
	}
	if allocation(p.Action) {
		id, _, e := db.PreparedStage(ctx, s, in.StageDomain)
		if e != nil || id == "" || id != in.Baseline {
			return p, stale
		}
	}
	p.StageDomain, p.Baseline, p.Uploads, p.Database = in.StageDomain, in.Baseline, s.Uploads, "none"
	if s.Container() {
		d, e := m.connect()
		if e != nil {
			return p, e
		}
		defer d.Close()
		p.Memory = 256
		if d.CheckNewBridges(ctx, 1) != nil || processCapacity(ctx, db, d, s, 256) != nil {
			return p, agent.Refusal("capacity")
		}
	}
	if s.Database.ID != "" {
		if s.Database.State != "complete" {
			return p, stale
		}
		p.Database = "empty"
	}
	policy := ""
	if p.Action == "stage-seed" {
		id, raw, e := m.host.stagePolicy(s.ID)
		if p.Database != "empty" || e != nil || id != in.Policy {
			return p, stale
		}
		if e = m.host.captureSpace(ctx); e != nil {
			return p, agent.Refusal("insufficient_storage")
		}
		p.Database, p.Protected = "masked", true
		policy = planHash(raw)
	}
	b.Action, b.Pair = "", nil
	p.Plan = planHash("clone/v1", b, p, in, s, policy)
	return p, ctx.Err()
}

func assignment(s site.Site, op string, in management.Selection) *agent.Pair {
	if !allocation(op) {
		return nil
	}
	return &agent.Pair{Version: 1, Production: s.ID, ProductionRevision: s.Revision, Stage: inventory.StageIdentity(in.Baseline), Baseline: in.Baseline, Claim: in.StageDomain}
}

func (m SiteManager) allocateRequest(ctx context.Context, db *inventory.Store, r agent.Request) agent.Result {
	in := r.Selection
	if r.Operation == "stage-prepare" {
		prod, e := db.Site(r.Domain)
		if e == nil {
			if _, e = db.CloneBaseline(prod, in.StageDomain, r.ExpectedRevision, ""); e == nil {
				return agent.Result{State: agent.Success, Info: "complete"}
			}
		}
	} else {
		stage, e := m.AllocateStaging(ctx, r.Domain, in.StageDomain, in.Baseline)
		if e == nil && stage.ID == inventory.StageIdentity(in.Baseline) {
			if err := db.RecordStageReady(stage); err == nil {
				return agent.Result{State: agent.Success, Info: "complete"}
			}
		}
	}
	return cloneOutcome(db, r.ID)
}

func cloneOutcome(db *inventory.Store, id string) agent.Result {
	jobs, e := db.RequestJobs(id)
	if e != nil {
		return interrupted
	}
	if len(jobs) == 0 {
		return agent.Result{State: agent.Failed, Info: "unavailable"}
	}
	last := jobs[len(jobs)-1]
	if last.Step == "complete" && last.Finished != "" && (last.Operation == "site.clone.prepare" || last.Operation == "site.clone.ready") {
		return agent.Result{State: agent.Success, Info: "complete"}
	}
	return interrupted
}

// Publication swaps the inventory file. Finish inside the scratch copy,
// never through the old handle after rename.
func (m SiteManager) seedRequest(ctx context.Context, db *inventory.Store, r agent.Request) agent.Result {
	s, e := db.Site(r.Domain)
	if e == nil {
		id, raw, err := m.host.stagePolicy(s.ID)
		if err == nil && id == r.Selection.Policy {
			if _, err = m.seed(ctx, r.Domain, r.Selection.StageDomain, r.Selection.Baseline, raw, "", true); err == nil {
				return agent.Result{State: agent.Success, Info: "complete"}
			}
		}
	}
	result := interrupted
	if jobs, err := db.RequestJobs(r.ID); err == nil && len(jobs) == 0 {
		result = agent.Result{State: agent.Failed, Info: "unavailable"}
	}
	if db.FinishRequest(result.State, result.Info) != nil {
		return interrupted
	}
	return result
}
