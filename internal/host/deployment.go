// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
	"github.com/keelstead/keelstead/internal/tree"
)

func (m SiteManager) ManagementDeployment(ctx context.Context, id, op string, in management.Selection) (management.DeploymentPlan, agent.Binding, error) {
	if err := m.deploymentRoom(ctx, id, op); err != nil {
		return management.DeploymentPlan{}, agent.Binding{}, err
	}
	p, b, err := m.managementDeployment(ctx, id, op, in)
	if errors.Is(err, errRemoving) && m.clearedNow(ctx) {
		return m.managementDeployment(ctx, id, op, in)
	}
	return p, b, err
}

func (m SiteManager) managementDeployment(ctx context.Context, id, op string, in management.Selection) (p management.DeploymentPlan, b agent.Binding, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		if management.ScheduleAction(op) {
			var e error
			p, b, e = m.scheduleReview(ctx, db, h, id, op, in)
			return e
		}
		if management.BackupAction(op) {
			review, e := m.archivePlan(ctx, db, h, id, op, in)
			p, b = review.plan, review.binding
			return e
		}
		if management.CredentialAction(op) {
			var e error
			p, b, e = m.credentialReview(ctx, db, h, id, op, in)
			return e
		}
		if management.AccessAction(op) {
			var e error
			p, b, e = m.accessReview(ctx, db, h, id, op, in)
			return e
		}
		if op == management.AcceptCloudflare {
			var e error
			p, b, e = m.cloudflareReview(db, h, id)
			return e
		}
		if op == "setup" {
			var e error
			if p, b, e = m.setupReview(ctx, db, h, id, in); e == nil {
				e = needsLogin(ctx, db, &p)
			}
			return e
		}
		s, e := db.ActiveEnvironment(ctx, id)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		inv, e := db.InventoryID()
		if e != nil {
			return e
		}
		b = agent.Binding{Server: h.ID, Inventory: inv, Environment: id, Config: s.Config}
		b.Pair = assignment(s, op, in)
		if op == copyAction {
			prod, _, err := stagePair(ctx, db, s, "stage-retire")
			if err != nil {
				return err
			}
			b.Source = &agent.UploadSource{Version: 1, Production: prod.ID, ProductionRevision: prod.Revision, Baseline: s.BaselineID}
		}
		if op == "stage-promote" {
			_, b.Pair, e = promotionPair(ctx, db, s)
			if e != nil {
				return e
			}
		}
		if op == "stage-retire" || management.StageVerb(op) != op {
			_, b.Pair, e = stagePair(ctx, db, s, op)
			if e != nil {
				return e
			}
		}
		if p, e = m.deploymentPlan(ctx, db, s, b, op, in); e == nil {
			e = needsLogin(ctx, db, &p)
		}
		if e != nil && s.Candidate.Step == "removing" {
			e = errors.Join(errRemoving, e)
		}
		return e
	})
	return
}
func releaseDigest(c site.Candidate) string {
	if c.Image != "" {
		_, d, _ := strings.Cut(c.Image, "@")
		return d
	}
	return c.Digest
}

// codeOf is nil for a finished image, whose digest says it all.
func (m SiteManager) codeOf(c site.Candidate) *management.Code {
	if v := c.Static; v.Rule == site.UploadRule {
		return &management.Code{Files: c.Digest, Origin: v.Origin, Revision: v.Revision, Name: v.Name, Folder: cmp.Or(v.Folder, ".")}
	}
	if !c.FromFiles() {
		return nil
	}
	code := &management.Code{Files: c.Tree.Files, Origin: c.Tree.Origin, Revision: c.Tree.Revision, Name: c.Tree.Name, Start: c.Tree.StartLine()}
	for _, p := range m.allImages() {
		if p.Image == c.Image {
			code.PHP, code.Node, code.Python = p.PHP, p.Node, p.Python
		}
	}
	return code
}

// hasFiles says whether the prepared files of a version are still here. An
// image has its own.
func (m SiteManager) hasFiles(t site.Tree) bool {
	if t.Files == "" {
		return true
	}
	_, err := tree.Read(m.host.treeRoot(), t.Files)
	return err == nil
}

func (m SiteManager) deploymentPlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, op string, in management.Selection) (management.DeploymentPlan, error) {
	var p management.DeploymentPlan
	const invalid = agent.Refusal("invalid")
	const stale = agent.Refusal("stale_plan")
	// Beside CI only changes of WordPress go online in a copy with one request.
	pushed := false
	if op == "update" && isCopy(s) {
		own, e := m.changesWordPress(ctx, db, s, in.Prepared)
		if e != nil {
			return p, e
		}
		if pushed = in.Pushed || own; own && in.Backup {
			return p, invalid // Nobody makes a backup of a copy.
		}
	}
	stage := management.ExpiryAction(op) || op == copyAction || op == "stage-retire" || management.StageVerb(op) != op
	if s.Recovery && op != "publish" || (!stage && !pushed && s.EnvironmentName != "production" && !((management.ConfigAction(op) || op == management.RoutingApply || op == management.SaveProtection || op == management.SaveCache || op == management.SaveCommands || management.CronAction(op) || management.FolderAction(op) || management.CIAction(op) || management.SFTPAction(op) || op == management.WordPressPassword) && s.EnvironmentName == "staging")) || !management.DeploymentAction(op) {
		return p, invalid
	}
	if v, e := db.BackupSchema(); e != nil || v < inventory.PurgeSchemaVersion {
		return p, stale
	}
	if op == "setup-continue" {
		return m.continueReview(ctx, db, s, b, in)
	}
	p = management.DeploymentPlan{Action: op, Domain: s.Domain, Type: s.Type, Revision: s.Revision, Health: s.Health, Config: s.Config, Repository: s.Repository, Visibility: s.Mode, Release: releaseDigest(s.Active)}
	p.Interrupts = restarts(op, in) && interrupts(s, s.Active)
	if management.ExpiryAction(op) {
		prod, pair, e := stagePair(ctx, db, s, "stage-retire")
		if e != nil {
			return p, e
		}
		pending, e := db.PendingRetirement()
		if e != nil || pending.SiteID == s.ID {
			return p, agent.Refusal("retirement_pending")
		}
		p.StageDomain, p.Baseline = prod.Domain, pair.Baseline
		p.Plan = planHash(op, b.Server, b.Inventory, prod.ID, s.ID, pair.Baseline, s.Revision)
		return p, nil
	}
	if op == copyAction {
		roots, e := m.uploadReview(ctx, db, s, b, &p, in.Path, in.ReviewedPlan == "")
		if e == nil {
			roots.close()
		}
		return p, e
	}
	if op == "database-create" {
		return m.databaseReview(ctx, db, s, b, p, in)
	}
	if management.DatabaseUserAction(op) {
		return m.databaseUserReview(ctx, db, s, b, p, in)
	}
	if op == management.ApplicationPassword {
		return applicationPlan(db, s, b, p, in)
	}
	if op == management.RoutingApply {
		return m.routingPlan(ctx, db, s, b, p, in)
	}
	if op == management.SaveProtection {
		return m.protectionPlan(ctx, db, s, b, p, in)
	}
	if op == management.SaveCache {
		return m.cachePlan(ctx, db, s, b, p, in)
	}
	if management.NameAction(op) {
		return m.namesReview(ctx, db, s, b, p, op, in)
	}
	if op == management.SaveSource {
		return sourcePlan(db, s, b, p, in)
	}
	if op == management.SaveCommands {
		return m.commandsPlan(ctx, db, s, b, p, in)
	}
	if op == management.SaveFolders {
		return m.foldersPlan(ctx, db, s, b, p, in)
	}
	if management.WordPressAction(op) {
		return m.wordpressPlan(db, s, b, p, op, in)
	}
	if op == management.SaveOverlap {
		return overlapPlan(s, b, p, in)
	}
	if op == management.DeleteFolder {
		return m.deleteFolderPlan(ctx, db, s, b, p, in)
	}
	if management.CronAction(op) {
		return m.cronPlan(ctx, db, s, b, p, in)
	}
	if management.CIAction(op) {
		return m.ciPlan(ctx, db, s, b, p, in)
	}
	if management.SFTPAction(op) {
		return m.sftpPlan(ctx, db, s, b, p, in)
	}
	if management.ConfigAction(op) {
		return m.configPlan(db, s, b, p, in)
	}
	if management.ProcessAction(op) {
		return m.processPlan(ctx, db, s, b, p, in)
	}
	if retiringAction(op) {
		return m.retirementPlan(ctx, db, s, b, p)
	}
	if op == "stage-promote" {
		return m.promotionReview(ctx, db, s, b, p, in)
	}
	if op == "stage-prepare" || allocation(op) {
		return m.clonePlan(ctx, db, s, b, p, in)
	}
	var source site.Site
	if stage {
		var pair *agent.Pair
		var e error
		source, pair, e = stagePair(ctx, db, s, op)
		if e != nil || !samePair(b.Pair, pair) {
			return p, stale
		}
		b.Pair = pair
		op = management.StageVerb(op)
		if op == "activate" && in.Visibility != "local" || op == "approve-repository" && in.Repository != source.Repository || op == "launch" && s.Container() && (s.Repository != source.Repository || s.Revision == 0 && in.Prepared == "" && in.Digest != releaseDigest(source.Active)) {
			return p, stale
		}
		p.Baseline = s.BaselineID
	}
	var procs []site.Process
	if s.Container() {
		p.Memory = s.MemoryLimit()
		var err error
		procs, err = db.Processes(s)
		if err != nil {
			return p, err
		}
		for _, pr := range procs {
			if !pr.Enabled {
				continue
			}
			if pr.Role == "scheduler" {
				p.Scheduler = true
			} else {
				p.Workers++
			}
		}
	}
	b.Action = ""
	digest := func(candidate management.DeploymentPlan) string {
		// The rest of the plan decides which old files go. A clean-up in between
		// only makes the list shorter.
		candidate.RemovesFiles = nil
		return planHash("deployment/v1", b, candidate, in, s.Spec, s.Repository, s.Active, s.Candidate, s.Stopped, s.Mode, s.Uploads, procs, source, s.MemoryLimit())
	}
	var o site.Origin
	host := s.Active.Host
	switch op {
	case "memory":
		if s.ValidateMemory(in.Memory) != nil {
			return p, invalid
		}
		if s.Candidate.Open() {
			return p, stale
		}
		var e error
		if p.PHP, e = phpReview(s, s.Active, in.Memory); e != nil {
			return p, e
		}
	case "runtime":
		if in.Proxy != nil {
			return m.proxyReview(ctx, db, s, p, in, digest)
		}
		var e error
		if o, e = m.runtimeReview(ctx, db, s, &p, in); e != nil {
			return p, e
		}
	case "stop", "start", "restart":
		if !s.Container() && (s.Type != "static" || op == "restart") {
			return p, invalid
		}
		if s.Type == "static" && op == "stop" {
			if e := stopsStatic(db); e != nil {
				return p, folderRefusal(e)
			}
		}
		if s.Revision == 0 || s.Stopped != (op == "start") || op == "restart" && (s.Candidate.Open() || s.Allows(s.Active.Image) != nil) {
			return p, stale
		}
	case "publish":
		if e := m.publishReview(ctx, db, s, &p, in.Address); e != nil {
			return p, e
		}
		var e error
		if p.CommandsChanged, e = commandsChanged(db, s); e != nil {
			return p, e
		}
		if s.Type == "proxy" {
			o, p.Exposes = s.Active.Origin, exposes(setupMode(in.Address), s.Active.Origin)
		}
	case "approve-origin":
		if s.Type != "proxy" || s.Candidate.Open() {
			return p, invalid
		}
		origins, e := m.newUpstreams(ctx, db, s, in.Origin)
		if e != nil {
			return p, folderRefusal(e)
		}
		p.Previous, e = db.PreviousOriginAddress(s, in.Origin)
		if e != nil {
			return p, agent.Refusal("unavailable")
		}
		p, e = reviewedOriginPlan(p, origins, in.ReviewedPlan, digest)
		if e != nil {
			return p, e
		}
		o = site.Origin{URL: p.Origin, Address: p.Address}
		if db.ReviewOrigin(s, o) != nil {
			return p, stale
		}
		if o.Plain() {
			return p, m.checkLocalOrigin(ctx, db, o)
		}
		return p, nil
	case "approve-repository":
		if !s.Container() || site.Repository(in.Repository) != nil {
			return p, invalid
		}
		if s.Repository != "" && s.Repository != in.Repository {
			return p, agent.Refusal("repository_locked")
		}
		p.Repository = in.Repository
	case "launch":
		if s.Type == "static" {
			if !stage {
				return p, invalid
			}
			if e := m.staticStaging(ctx, db, source, s, in, &p); e != nil {
				return p, e
			}
			break
		}
		if in.SPA != nil || in.Prepared != "" && in.Folder != nil {
			return p, invalid
		}
		if s.Stopped || s.Candidate.Open() {
			return p, stale
		}
		if in.Folder != nil && (!s.Container() || *in.Folder != "" && site.ValidFolder(*in.Folder) != nil) {
			return p, invalid
		}
		owner, next := s, site.Candidate{Folder: chosenFolder(s, in.Folder), Files: s.Active.Files}
		if stage && s.Revision == 0 {
			// The first staging release repeats production.
			if in.Folder != nil {
				return p, invalid
			}
			owner, next.Folder, next.Files = source, source.Active.Folder, source.Active.Files
			next.Tree = source.Active.Tree.Choice()
			p.TargetCode = m.codeOf(source.Active)
			if next.FromFiles() && in.Prepared == "" {
				own, e := source.Active.WritableFolders()
				if e == nil {
					e = nextSettings{Folders: management.FolderRows(own), commands: next.Tree.Commands}.review(&p)
				}
				if e != nil {
					return p, e
				}
			}
		} else if !stage && s.Revision > 0 && next.Folder != s.Active.Folder {
			return p, folderRefusal(site.FolderStaging)
		}
		if in.Prepared != "" {
			f, e := m.stageFiles(ctx, db, source, s, in.Prepared)
			var names []string
			if e == nil {
				names, e = givenNames(db, s)
			}
			if e == nil {
				e = m.reviewFiles(s, names, f, &p)
			}
			if e != nil {
				return p, e
			}
			// The first version of a copy is compared with production.
			next.Image, next.Tree = f.image.Image, f.tree
			p.StartChange = startChange(owner.Active, next)
			p.CurrentCode, p.TargetCode = m.codeOf(s.Active), m.codeOf(next)
			_, in.Digest, _ = strings.Cut(next.Image, "@")
		} else if s.Container() {
			next.Image = s.Repository + "@" + in.Digest
			if e := m.nextImage(db, s, owner, &next, &p); e != nil {
				return p, e
			}
			if e := canWait(ctx, s, next); e != nil && !stage {
				return p, e
			}
			if e := reviewOneGo(db, s, next, &p); e != nil {
				return p, e
			}
		}
		if e := checkFolderChoice(db, s, next); e != nil {
			return p, e
		}
		if e := m.reviewFolder(&p, db, s, owner, next); e != nil {
			return p, e
		}
		if s.Type == "proxy" {
			if in.Origin == "" {
				return p, invalid
			}
			var e error
			o, e = db.Approved(s, in.Origin)
			if e != nil {
				return p, stale
			}
			next.Serving = site.Serving{Health: in.Health}
			if next.Host, e = forwardHost(db, s, o); e != nil {
				return p, folderRefusal(e)
			}
			host, p.Release = next.Host, next.Forwards(o, s.As(next).Health).Digest
		} else {
			if !s.Container() || in.Digest == "" || s.Allows(s.Repository+"@"+in.Digest) != nil {
				return p, invalid
			}
			p.Release, next.Serving = in.Digest, in.Answers()
		}
		if stage && s.Revision == 0 && next.Serving != (site.Serving{}) {
			return p, invalid
		}
		if e := reviewServing(&p, db, s, next); e != nil {
			return p, e
		}
	case "update":
		if s.Type == "static" {
			if e := m.staticUpdate(ctx, db, s, in, &p); e != nil {
				return p, e
			}
			break
		}
		if in.Folder != nil || in.SPA != nil {
			return p, invalid
		}
		if r, _, direct, e := m.preparedParts(ctx, db, s, in.Prepared); e != nil {
			return p, e
		} else if direct {
			if e = m.reviewParts(db, s, in, r, &p); e != nil {
				return p, e
			}
			break
		}
		if in.Prepared == "" && s.Active.FromFiles() {
			return p, folderRefusal(site.FilesOnly)
		}
		next := site.Candidate{Folder: chosenFolder(s, nil), Files: s.Active.Files, Serving: in.Answers()}
		image := s.Repository + "@" + in.Digest
		if in.Prepared != "" {
			f, e := m.chosenFiles(ctx, db, s, in.Prepared)
			var names []string
			if e == nil {
				names, e = givenNames(db, s)
			}
			if e == nil {
				e = m.reviewFiles(s, names, f, &p)
			}
			if e != nil {
				return p, e
			}
			if f.record.Mode != "" {
				// Each of these can change the database as well.
				if !in.Backup && !isCopy(s) {
					return p, invalid
				}
				if f.record.Mode != s.WordPress.Mode {
					p.WordPressMode = f.record.Mode
				}
			}
			next.Image, next.Tree, image = f.image.Image, f.tree, f.image.Image
			p.StartChange = startChange(s.Active, next)
			p.CurrentCode, p.TargetCode = m.codeOf(s.Active), m.codeOf(next)
		}
		if e := updateReview(s, image); e != nil {
			return p, e
		}
		if in.Prepared == "" {
			next.Image = image
			if e := m.nextImage(db, s, s, &next, &p); e != nil {
				return p, e
			}
		}
		if in.Backup || in.Migrate {
			if e := wholeDatabases(s); e != nil {
				return p, e
			}
		}
		if e := checkFolderChoice(db, s, next); e != nil {
			return p, e
		}
		if e := reviewServing(&p, db, s, next); e != nil {
			return p, e
		}
		if e := m.reviewFolder(&p, db, s, s, next); e != nil {
			return p, e
		}
		_, p.Release, _ = strings.Cut(image, "@")
		ready, e := db.SetupsReady()
		if e != nil {
			return p, e
		}
		if !ready && (in.Label != "" || in.Migrate) {
			return p, agent.Refusal("setup_upgrade")
		}
		set, e := reviewCommands(db, s, site.Candidate{Image: image, Tree: next.Tree}, "", &p, in.Omit)
		if e != nil {
			return p, e
		}
		if set.Number > 0 {
			// The saved commands are all that runs, also if there are none.
			if in.Migrate {
				return p, stale
			}
			// Only CI updates a copy here, and nobody makes a backup of one. For any
			// other site CI needs one for each of these commands.
			if !in.Backup && !pushed && (migrates(p) || in.Pushed && slices.ContainsFunc(p.Commands, func(c management.PlannedCommand) bool { return c.Include && !c.File })) {
				return p, invalid
			}
			p.Migrate = p.RetryMigration
			if !set.Empty() {
				c, e := db.OpenChange(s.ID)
				if e != nil {
					return p, e
				}
				if c.ID != "" {
					return p, agent.Refusal("setup_pending")
				}
			}
			break
		}
		connected := s.Type == "php" && s.Database.State == "complete" && s.Config >= s.Database.Config
		if in.Migrate && !connected {
			return p, invalid
		}
		p.NoUndo = in.Migrate && s.Database.MySQL()
		if p.Migrate = in.Migrate; in.Migrate {
			c, e := db.OpenChange(s.ID)
			if e != nil {
				return p, e
			}
			if c.ID != "" {
				return p, agent.Refusal("setup_pending")
			}
			if e = migrationTarget(db, s, s.Active.Names); e != nil {
				return p, e
			}
			if code := m.definition(ctx, s, s.Active, laravelMigrate); code != "" {
				return p, agent.Refusal(code)
			}
		}
	case "root":
		if in.Folder == nil || *in.Folder != "" && site.ValidFolder(*in.Folder) != nil {
			return p, invalid
		}
		// A new release also picks up changed settings.
		if e := stagingBlocker(s); e != nil && e != agent.Refusal("settings_pending") {
			return p, e
		}
		if s.Container() && (s.Repository != source.Repository || s.Allows(s.Active.Image) != nil) {
			return p, stale
		}
		next, e := m.changedFolder(db, s, *in.Folder, static.Read)
		if e != nil {
			return p, e
		}
		if s.Type == "proxy" {
			if o = next.Origin; db.Approves(s, next.Candidate) != nil {
				return p, stale
			}
		}
		if e := m.reviewFolder(&p, db, s, s, next.Candidate); e != nil {
			return p, e
		}
		p.StartChange = startChange(s.Active, next.Candidate)
		if e := reviewOneGo(db, s, next.Candidate, &p); e != nil {
			return p, e
		}
	case "discard", "activate":
		c := s.Candidate
		if !c.Open() || c.ID != in.Candidate || c.ID == s.Active.ID {
			return p, stale
		}
		p.Release, p.Candidate = releaseDigest(c), c.ID
		if e := m.reviewFolder(&p, db, s, s, c); e != nil {
			return p, e
		}
		p.Reload = p.Reload && op == "activate"
		if op == "activate" {
			if e := reviewServing(&p, db, s, c); e != nil {
				return p, e
			}
		}
		if op == "activate" {
			if held, e := db.SetupHolds(s); e != nil {
				return p, e
			} else if held {
				return p, agent.Refusal("setup_pending")
			}
			if s.Stopped || c.Step != "ready" || s.Revision > 0 && s.Mode != in.Visibility {
				return p, stale
			}
			if routing.CheckMode(s.Domain, in.Visibility) != nil {
				return p, invalid
			}
			p.Visibility = in.Visibility
			if e := losesFiles(ctx, db, s, c, &p); e != nil {
				return p, e
			}
			if e := reviewActivation(db, s, &p, in, stage); e != nil {
				return p, e
			}
			if s.Type == "proxy" {
				o, host = c.Origin, c.Host
				if db.Approves(s, c) != nil {
					return p, stale
				}
				p.Publish = p.Publish || exposes(p.Visibility, o)
			}
		}
	default:
		return p, invalid
	}
	if o != (site.Origin{}) {
		if e := m.checkUse(ctx, db, site.Candidate{Origin: o, Host: host}); e != nil {
			return p, e
		}
	}
	p.Origin, p.Address = o.URL, o.Address
	p.Plan = digest(p)
	if op == "runtime" && in.ReviewedPlan == "" {
		m.runtimeNow(ctx, s, &p, in)
	}
	return p, nil
}

// A preview chooses the first validated address. At admission and execution
// only the exact previously reviewed plan may match, in any DNS order.
func reviewedOriginPlan(p management.DeploymentPlan, origins []site.Origin, expected string, digest func(management.DeploymentPlan) string) (management.DeploymentPlan, error) {
	for _, o := range origins {
		p.Origin, p.Address = o.URL, o.Address
		h := digest(p)
		if expected == "" || expected == h {
			p.Plan = h
			return p, nil
		}
	}
	return management.DeploymentPlan{}, agent.Refusal("stale_plan")
}
