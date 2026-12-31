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
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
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
	if _, e = database.ParseMask(raw); e != nil {
		return "", nil, e
	}
	return uuid.NewHash(sha256.New(), uuid.MustParse(id), raw, 8).String(), raw, nil
}

func allocation(op string) bool { return op == "stage-create" || op == "stage-seed" }

// Report actionable blockers separately from a stale reviewed plan.
func stagingBlocker(s site.Site) error {
	switch {
	case s.Candidate.Step == "removing":
		return errRemoving
	case s.Candidate.Open():
		if s.EnvironmentName == "staging" {
			return agent.Refusal("stage_candidate_pending")
		}
		return agent.Refusal("production_candidate_pending")
	case s.Stopped:
		return agent.Refusal("site_stopped")
	case s.Revision < 1:
		return agent.Refusal("deployment_required")
	case s.Config != s.Active.Config:
		return agent.Refusal("settings_pending")
	}
	return nil
}

func (m SiteManager) clonePlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	const stale = agent.Refusal("stale_plan")
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if s.ID != s.ApplicationID || registrationReady(db) != nil {
		return p, stale
	}
	if err := wholeDatabases(s); err != nil {
		return p, err
	}
	if err := stagingBlocker(s); err != nil {
		return p, err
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
		p.Memory = s.CopyMemory()
		if d.CheckNewBridges(ctx, 1) != nil || processCapacity(ctx, db, d, s, p.Memory) != nil {
			return p, agent.Refusal("capacity")
		}
	}
	if s.Database.ID != "" {
		p.Database = "empty"
	}
	policy := ""
	if p.Action == "stage-seed" {
		if in.Full {
			if p.Database != "empty" || s.WordPress.Mode == "" {
				return p, stale
			}
			p.Database = "full"
		} else {
			id, raw, e := m.host.stagePolicy(s.ID)
			if p.Database != "empty" || e != nil || id != in.Policy {
				return p, stale
			}
			p.Database, policy = "masked", planHash(raw)
		}
		if e := m.host.captureSpace(ctx); e != nil {
			return p, agent.Refusal("insufficient_storage")
		}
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
		var id string
		var raw []byte
		if !r.Selection.Full {
			if id, raw, e = m.host.stagePolicy(s.ID); e == nil && id != r.Selection.Policy {
				e = agent.Refusal("unavailable")
			}
		}
		if e == nil {
			if _, e = m.seed(ctx, r.Domain, r.Selection.StageDomain, r.Selection.Baseline, raw, "", true, r.Selection.Full); e == nil {
				return agent.Result{State: agent.Success, Info: "complete"}
			}
		}
	}
	result := interrupted
	if jobs, err := db.RequestJobs(r.ID); err == nil && len(jobs) == 0 {
		result = agent.Result{State: agent.Failed, Info: copyRefused(e)}
	}
	if db.FinishRequest(result.State, result.Info) != nil {
		return interrupted
	}
	return result
}

func stagePair(ctx context.Context, db *inventory.Store, s site.Site, op string) (site.Site, *agent.Pair, error) {
	const stale = agent.Refusal("stale_plan")
	var prod site.Site
	var e error
	if op == "stage-retire" {
		if s.EnvironmentName != "staging" || s.BaselineID == "" {
			return prod, nil, stale
		}
		prod, e = db.ActiveEnvironment(ctx, s.ApplicationID)
	} else {
		prod, e = db.StagingSource(s)
	}
	if e != nil || prod.Recovery || s.Recovery || prod.EnvironmentName != "production" || prod.ID != prod.ApplicationID {
		return site.Site{}, nil, stale
	}
	stage, _, ok, e := db.StagingCopy(ctx, prod)
	if e != nil || !ok || stage.ID != s.ID {
		return site.Site{}, nil, stale
	}
	return prod, &agent.Pair{Version: 1, Production: prod.ID, ProductionRevision: prod.Revision, Stage: s.ID, StageRevision: s.Revision, Baseline: s.BaselineID, OtherDomain: prod.Domain}, nil
}
func samePair(a, b *agent.Pair) bool {
	if a == nil || b == nil {
		return false
	}
	x, y := *a, *b
	x.Signature, y.Signature = nil, nil
	return planHash(x) == planHash(y)
}

// startChange compares what two versions start. The same command starts another
// file in another folder.
func startChange(now, next site.Candidate) *management.StartChange {
	current, then := now.Tree.StartLine(), next.Tree.StartLine()
	if a, b := now.WorkDir(), next.WorkDir(); !next.Listed() && a != b && current != "" && then != "" {
		current, then = current+" in "+a, then+" in "+b
	}
	if now.Listed() || next.Listed() {
		return management.NewImageStart(current, then)
	}
	return management.NewStart(current, then)
}

func promotionPair(ctx context.Context, db *inventory.Store, prod site.Site) (site.Site, *agent.Pair, error) {
	stage, from, ok, e := db.StagingCopy(ctx, prod)
	if e != nil || !ok || stage.ApplicationID != prod.ID || stage.ServerID != prod.ServerID || stage.Recovery || stage.BaselineID == "" {
		return site.Site{}, nil, agent.Refusal("stale_plan")
	}
	for _, s := range []site.Site{stage, prod} {
		if err := stagingBlocker(s); err != nil {
			return site.Site{}, nil, err
		}
	}
	if from != prod.Revision {
		return site.Site{}, nil, agent.Refusal("production_changed")
	}
	return stage, &agent.Pair{Version: 1, Production: prod.ID, ProductionRevision: prod.Revision, Stage: stage.ID, StageRevision: stage.Revision, Baseline: stage.BaselineID, OtherDomain: stage.Domain}, nil
}

func (m SiteManager) promotionReview(ctx context.Context, db *inventory.Store, prod site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	st, pair, e := promotionPair(ctx, db, prod)
	if e != nil {
		return p, e
	}
	if !samePair(b.Pair, pair) || registrationReady(db) != nil {
		return p, agent.Refusal("stale_plan")
	}
	if (prod.Type == "proxy") != (in.Origin != "") {
		return p, agent.Refusal("invalid")
	}
	// It begins with a backup of production.
	if e = wholeDatabases(prod); e != nil {
		return p, e
	}
	var plan PromotionPlan
	o := PromotionRequest{Stage: st.Domain, Production: prod.Domain, Baseline: st.BaselineID, StageRevision: st.Revision, Upstream: in.Origin}
	if e = m.preparePromotion(ctx, db, prod, o, &plan); e != nil {
		if errors.Is(e, errSameRelease) {
			return p, agent.Refusal("same_release")
		}
		var code agent.Refusal
		if errors.As(folderRefusal(e), &code) && (site.FolderCode(string(code)) || code == "prepared_changed") || errors.Is(e, errUntested) || errors.Is(e, errUnapproved) || errors.Is(e, errMigrates) || errors.Is(e, errRuleHealth) {
			return p, e
		}
		return p, agent.Refusal("stale_plan")
	}
	p.CommandReview, p.Migrate = plan.Commands, plan.Commands.RetryMigration
	if plan.Target.FromFiles() {
		if e = plan.Files.review(&p); e != nil {
			return p, e
		}
		// Whoever tried the command in staging gave the password for it.
		p.StartChange = startChange(prod.Active, plan.Target)
	} else if plan.Target.Listed() {
		list, e := db.Folders(prod.ID)
		if e != nil {
			return p, e
		}
		reviewImage(prod, plan.Target, savedRows(list), &p)
	}
	if migrates(p) {
		p.Database, p.NoUndo = prod.Database.Name, prod.Database.MySQL()
	}
	if len(plan.Migrations.Pending) > 0 {
		return p, agent.Refusal("ledger_pending")
	}
	var d candidateEngine
	if prod.Container() {
		if m.requireServices() != nil {
			return p, agent.Refusal("unavailable")
		}
		d, e = m.connect()
		if e != nil {
			return p, e
		}
		defer d.Close()
		p.Memory = prod.MemoryLimit()
		if checkNewRelease(ctx, db, d, prod) != nil || processCapacity(ctx, db, d, prod, p.Memory) != nil {
			return p, agent.Refusal("capacity")
		}
		for _, pr := range plan.Processes {
			if pr.Role == "scheduler" {
				p.Scheduler = true
			} else {
				p.Workers++
			}
		}
	} else if prod.Type == "proxy" {
		for _, c := range []site.Candidate{st.Active, plan.Target} {
			if e = m.checkUse(ctx, db, c); e != nil {
				return p, e
			}
		}
		p.Origin, p.Address = plan.Target.Origin.URL, plan.Target.Origin.Address
		p.Publish = exposes(prod.Mode, plan.Target.Origin)
	}
	if m.checkPair(ctx, db, plan, d) != nil {
		return p, agent.Refusal("checks_failed")
	}
	if m.host.captureSpace(ctx) != nil {
		return p, agent.Refusal("insufficient_storage")
	}
	a, e := deploymentArtifact(st, st.Active)
	if e != nil {
		return p, e
	}
	p.Runtime = a.Runtime
	p.StageDomain, p.StageRevision, p.Baseline, p.Release = st.Domain, st.Revision, st.BaselineID, releaseDigest(plan.Target)
	p.CurrentCode, p.TargetCode = m.codeOf(prod.Active), m.codeOf(plan.Target)
	if prod.Type == "static" {
		p.CurrentStatic, p.Static = staticAnswers(prod, prod.Active), staticAnswers(prod, plan.Target)
	}
	p.InternalConfirmation = plan.Confirmation
	if e = m.reviewFolder(&p, db, prod, st, plan.Target); e != nil {
		return p, e
	}
	if e = losesFiles(ctx, db, prod, plan.Target, &p); e != nil {
		return p, e
	}
	at := st.Active
	at.Serving.Port, at.Serving.Health = st.Port, st.Health
	if p.Running, p.Next, p.RanWith, e = takesOver(db, prod, at); e != nil {
		return p, e
	}
	if p.PHP, e = phpReview(prod, plan.Target, prod.MemoryLimit()); e != nil {
		return p, e
	}
	if e = m.checkUploadRoom(ctx, prod, plan.Target); errors.Is(e, backup.ErrSpace) {
		return p, agent.Refusal("insufficient_storage")
	} else if e != nil {
		return p, e
	}
	if e = compareNames(db, prod, st, &p); e != nil {
		return p, e
	}
	p.Plan = planHash("promotion/v1", b.Server, b.Inventory, p, pair, plan.Confirmation, st.Config, prod.Config, st.Uploads, prod.Uploads)
	p.CheckedAt = time.Now().UTC().Format(time.RFC3339)
	return p, ctx.Err()
}

// The safety receipt is the ID of the committed promotion intent. It
// survives an interrupted switch, independent of the queue's result text.
func (m SiteManager) ManagementSafety(ctx context.Context, id string) (receipt string, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		jobs, e := db.RequestJobs(id)
		if e != nil {
			return e
		}
		for _, job := range jobs {
			if job.Operation == "site.promote.intent" {
				receipt = job.ID
				break
			}
		}
		return nil
	})
	if err != nil || receipt != "" {
		return
	}
	attempts, err := m.BackupHistory()
	for _, a := range attempts {
		if a.RequestID == id && a.State == "complete" {
			receipt = a.Archive
		}
	}
	return receipt, err
}

func retiringAction(op string) bool { return op == "retire" || op == "stage-retire" }

var retirementUnit = stoppedUnit

func (m SiteManager) retirementPlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan) (management.DeploymentPlan, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	pending, e := db.PendingRetirement()
	if e != nil || requireSettled(db) != nil || pending.ID != "" && pending.SiteID != s.ID {
		return p, agent.Refusal("unavailable")
	}
	if e = wholeDatabases(s); e != nil {
		return p, e
	}
	if db.CheckRetirement(s) != nil {
		return p, agent.Refusal("stage_attached")
	}
	if p.Action == "stage-retire" {
		_, pair, e := stagePair(ctx, db, s, p.Action)
		if e != nil || !samePair(b.Pair, pair) {
			return p, agent.Refusal("stale_plan")
		}
		b.Pair = pair
	} else if s.ID != s.ApplicationID {
		return p, agent.Refusal("invalid")
	}
	// Refuse even a stopped but enabled timer. A disabled schedule may
	// remain installed for later inspection.
	var preview PurgePreview
	preview.ID, preview.Server = s.ID, s.ServerID
	readers := retirementReaders{etc: filepath.Dir(filepath.Dir(scheduleDir)), stopped: retirementUnit}
	if preview.schedule(ctx, readers) != nil {
		return p, agent.Refusal("schedule_active")
	}
	enabled := filepath.Join(scheduleDir, "timers.target.wants", "keelstead-backup-"+s.ID+".timer")
	if _, e = os.Lstat(enabled); !os.IsNotExist(e) {
		return p, agent.Refusal("schedule_active")
	}
	p.Continuing = pending.ID != ""
	p.Candidate = s.Candidate.ID
	b.Action = ""
	p.Plan = planHash("retire/v1", b, p, pending, s, preview.timer, preview.service)
	return p, ctx.Err()
}

// Resolve both current revisions and blockers under the physical writer.
// Return before the agent obtains the admission lock.
func (m SiteManager) RetirementSnapshot(ctx context.Context, id string) (p management.DeploymentPlan, b agent.Binding, err error) {
	err = m.inventoryContext(asCaller(ctx, agentWriter), true, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.ActiveEnvironment(ctx, id)
		if e != nil || s.ServerID != h.ID {
			return site.ErrMissing
		}
		prod, pair, e := stagePair(ctx, db, s, "stage-retire")
		if e != nil {
			return e
		}
		reserved, e := m.host.reservations(ctx)
		if e != nil || reserved.has(prod.Domain) || reserved.has(s.Domain) {
			return agent.Refusal("unavailable")
		}
		identity, e := db.InventoryID()
		if e != nil {
			return e
		}
		b = agent.Binding{Server: h.ID, Inventory: identity, Config: s.Config, Environment: id, Pair: pair}
		p, e = m.deploymentPlan(ctx, db, s, b, "stage-retire", management.Selection{})
		return e
	})
	return
}
