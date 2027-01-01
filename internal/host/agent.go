// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// queuedWriter exists only for the duration of Execute's outer inventory
// callback. Nested host operations share its lock and request-bound store.
type queuedWriter struct {
	db     *inventory.Store
	server inventory.Server
}

var errInventory = errors.New("inventory unavailable")

type writerKey struct{}

func (m SiteManager) binding(ctx context.Context, db *inventory.Store, h inventory.Server, r agent.Request) (agent.Binding, error) {
	identity, err := db.InventoryID()
	if err != nil {
		return agent.Binding{}, fmt.Errorf("%w: %w", errInventory, err)
	}
	b := agent.Binding{Server: h.ID, Inventory: identity}
	if r.Operation == "register" {
		if r.Application == nil || r.Application.Domain != r.Domain {
			return b, errStaleBinding
		}
		current, hash, e := registrationBinding(db, h, *r.Application)
		if e != nil || hash != r.PlanDigest {
			return b, errStaleBinding
		}
		return current, nil
	}
	if r.Domain == "" {
		return b, nil
	}
	if management.SecretAction(r.Operation) || r.Operation == management.AcceptCloudflare {
		b.Environment = h.ID
		return b, nil
	}
	if r.Operation == "setup" {
		// The review and the write itself refuse a name taken meanwhile.
		if r.Selection == nil || r.Selection.Setup == nil || r.Selection.Setup.Domain != r.Domain {
			return b, errStaleBinding
		}
		b.Environment = r.Selection.Setup.Environment
		return b, nil
	}
	s, err := db.Site(r.Domain)
	if err != nil && !errors.Is(err, site.ErrMissing) {
		return b, fmt.Errorf("%w: %w", errInventory, err)
	}
	if err != nil || s.ServerID != h.ID || s.Revision != r.ExpectedRevision && !management.VariableAction(r.Operation) {
		return b, errors.New("site or revision changed")
	}
	b.Environment, b.Config = s.ID, s.Config
	if r.Selection == nil && r.Operation == "discard" && (!s.Candidate.Open() || s.Candidate.ID != r.CandidateID || s.Active.ID == r.CandidateID) {
		return b, errors.New("no matching private candidate")
	}

	if r.Operation == "deploy" {
		if s.Direct() || s.Stopped || s.Candidate.Open() || s.Allows(r.Image) != nil || routing.CheckMode(s.Domain, r.Mode) != nil || s.Mode != "" && s.Mode != r.Mode {
			return b, errors.New("check site, repository, visibility and candidate")
		}
	}
	if r.Operation == "rollback" && r.PlanDigest != "" {
		plan, e := m.rollbackPlan(ctx, db, s, b)
		if e != nil || !plan.Eligible || plan.Digest != r.PlanDigest || plan.Publish != r.Publish {
			return b, errStaleBinding
		}
	}
	if r.Operation == "rollback" && (s.Stopped || s.Candidate.Open()) {
		return b, errors.New("site stopped or candidate pending")
	}
	if r.Stage != "" {
		stage, e := db.Site(r.Stage)
		if e != nil && !errors.Is(e, site.ErrMissing) {
			return b, fmt.Errorf("%w: %w", errInventory, e)
		}
		if e != nil || stage.ServerID != h.ID || stage.ApplicationID != s.ID || stage.Revision != r.StageRevision || stage.BaselineID != r.Baseline {
			return b, errors.New("staging binding changed")
		}
		b.StageID = stage.ID
	}
	return b, nil
}

// Consult the inventory before resolving the current revision. A successful
// rollback or promotion will already have advanced it.
func (m SiteManager) Prior(r agent.Request, fingerprint []byte, actor string) (j agent.Job, err error) {
	err = m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		p, e := db.PriorRequest(r.ID)
		if e != nil || p.State == "" {
			return e
		}
		if actor == "" || len(fingerprint) != 32 || !hmac.Equal(p.Fingerprint, fingerprint) {
			return errors.New("request ID already used, inputs differ or legacy fingerprint unavailable")
		}
		if p.Finished == "" {
			return errors.New("request already started, inspect its journal before recovery")
		}
		j = agent.Job{ID: r.ID, Operation: r.Operation, Domain: r.Domain, ExpectedRevision: r.ExpectedRevision, Actor: actor, State: p.State, Step: "done", Result: p.Result, Started: p.Started, Finished: p.Finished}
		j.Server = h.ID
		j.Inventory, e = db.InventoryID()
		if e != nil {
			return e
		}
		if r.Stage != "" {
			stage, err := db.Site(r.Stage)
			if err == nil && stage.ApplicationID == p.Target {
				j.StageID = stage.ID
			} else if err != nil && !errors.Is(err, site.ErrMissing) {
				return err
			}
		}
		if r.Domain != "" {
			j.Environment = p.Target
		}
		return nil
	})
	return
}

func (m SiteManager) Bind(r agent.Request) (agent.Binding, error) {
	return m.bind(r, nil, m.host.settledOrOwned)
}

var errStaleBinding = errors.New("stale target or inventory")

// Apply the same revision and restore identity checks before signalling a
// backup and again under the writer. Host failures must still hold dispatch.
func (m SiteManager) checkBinding(ctx context.Context, db *inventory.Store, h inventory.Server, r agent.Request, expected *agent.Binding) (agent.Binding, error) {
	b, err := m.binding(ctx, db, h, r)
	if expected == nil || errors.Is(err, errInventory) {
		return b, err
	}
	if err == nil && b.Server == expected.Server && b.Inventory != expected.Inventory {
		matches, e := db.MatchesInventory(expected.Inventory)
		if e != nil {
			return b, e
		}
		if matches {
			b.Inventory = expected.Inventory
		}
	}
	if r.Selection != nil && err == nil {
		if allocation(r.Operation) {
			if expected.Pair == nil || expected.Pair.Stage != inventory.StageIdentity(r.Selection.Baseline) || expected.Pair.Production != b.Environment || expected.Pair.Claim != r.Selection.StageDomain || expected.Pair.Baseline != r.Selection.Baseline {
				return b, errStaleBinding
			}
			b.Pair = expected.Pair
		} else if r.Operation == "stage-promote" {
			s, e := db.Site(r.Domain)
			if e != nil {
				return b, errStaleBinding
			}
			_, p, e := promotionPair(context.Background(), db, s)
			if e != nil || !samePair(expected.Pair, p) {
				return b, errStaleBinding
			}
			b.Pair = expected.Pair
		} else if r.Operation == "stage-retire" || management.StageVerb(r.Operation) != r.Operation {
			s, e := db.Site(r.Domain)
			if e != nil {
				return b, errStaleBinding
			}
			_, p, e := stagePair(context.Background(), db, s, r.Operation)
			if e != nil || !samePair(expected.Pair, p) {
				return b, errStaleBinding
			}
			b.Pair = expected.Pair
		}
	}
	if r.Operation == copyAction {
		b.Source = expected.Source
	}
	if management.VariableAction(r.Operation) {
		b.Config = expected.Config // Its plan tells whether it still applies.
	}
	b.Action = expected.Action
	if err != nil || b != *expected {
		return b, errStaleBinding
	}
	return b, nil
}

func (m SiteManager) bind(r agent.Request, expected *agent.Binding, settled func(*inventory.Store) error) (b agent.Binding, err error) {
	return m.bindContext(context.Background(), r, expected, settled)
}
func (m SiteManager) bindContext(ctx context.Context, r agent.Request, expected *agent.Binding, settled func(*inventory.Store) error) (b agent.Binding, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		b, e = m.checkBinding(ctx, db, h, r, expected)
		if e != nil || r.Operation != "rollback" {
			return e
		}
		// Admission may wait for a live owner. Signalling a backup requires strict settlement.
		if e = settled(db); e != nil {
			return e
		}
		if retired, err := db.PendingRetirement(); err != nil || retired.ID != "" {
			return errors.New("check pending retirement")
		}
		s, e := db.Site(r.Domain)
		if e != nil {
			return e
		}
		prior, e := m.rollbackTarget(ctx, db, s)
		if e != nil {
			return e
		}
		if e = routing.CheckMode(s.Domain, s.Mode); e != nil {
			return e
		}
		if !s.Direct() {
			if e = s.Allows(prior.Image); e != nil {
				return e
			}
			if e = m.requireServices(); e != nil {
				return e
			}
			if e = checkReleaseSize(db, s); e != nil {
				return e
			}
			return m.checkBridgePool(ctx, 1)
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if r.PlanDigest != "" {
			if e = m.checkUse(ctx, db, prior); e != nil {
				return e
			}
		}
		return m.checkTarget(ctx, db, s, prior)
	})
	return
}

func (m SiteManager) Execute(ctx context.Context, j agent.Job, r agent.Request, start func() bool) agent.Result {
	if r.CI == nil {
		return m.execute(ctx, j, r, start)
	}
	p := m.lookPush(ctx, *r.CI)
	out := m.execute(context.WithValue(ctx, pushKey{}, p), j, r, start)
	if out.State != "waiting" && out.State != agent.Blocked {
		m.endPush(j.ID, out, p.command, false)
	}
	return out
}

func (m SiteManager) execute(ctx context.Context, j agent.Job, r agent.Request, start func() bool) agent.Result {
	pushed := pushOf(ctx)
	result := agent.Result{State: agent.Blocked, Info: "host or inventory check failed, run keelstead doctor then keelstead agent resume"}
	parent := ctx
	ctx = WithWaitReporter(ctx, func(reason string) error { return agent.Waiting(parent, reason) })
	ctx = targets(asCaller(ctx, agentWriter), r.Domain, r.Stage)
	if r.Selection != nil {
		ctx = targets(ctx, r.Selection.StageDomain)
		if j.Pair != nil {
			ctx = targets(ctx, j.Pair.OtherDomain)
		}
	}
	if r.Operation == "stage-seed" {
		ctx = asCaller(ctx, exclusive)
	}
	if management.DatabaseAction(r.Operation) || r.Operation == copyAction {
		ctx = context.WithValue(ctx, captureKey{}, &captureOwner{request: j.ID})
	} else if inStages(r.Operation) {
		kind := agentWriter
		if r.Operation == "setup-continue" || r.Selection != nil && r.Selection.Backup || pushed != nil && pushed.slot {
			// Hold the backup slot before the host, like any queued backup.
			kind = agentCopy
		}
		ctx = context.WithValue(asCaller(ctx, kind), captureKey{}, &captureOwner{request: j.ID})
	} else if r.Operation == "backup" {
		ctx = standalone(ctx, agentCopy)
		ctx.Value(captureKey{}).(*captureOwner).request = j.ID
	} else if r.Operation == "promote" || r.Operation == "stage-promote" {
		ctx = withPromotionOwner(ctx)
	} else if r.Operation == "rollback" {
		ctx = m.rollbackWait(rememberTarget(ctx), r, &j.Binding)
	}

	if r.Operation == "setup" && r.Selection.Setup.Prepared != "" {
		free, err := m.holdCheck(ctx, r.Selection.Setup.Prepared)
		if errors.Is(err, context.DeadlineExceeded) {
			return agent.Result{State: "waiting"}
		}
		if err != nil {
			return deploymentRefusal(err)
		}
		defer free()
	}
	err := m.inventoryContext(ctx, true, func(db *inventory.Store, h inventory.Server) error {
		b, err := m.checkBinding(ctx, db, h, r, &j.Binding)
		if err != nil {
			return err
		}
		if r.PlanDigest != "" && (r.Operation == "stage-promote" || r.Operation == "rollback" || management.StageVerb(r.Operation) == "activate") {
			ctx = context.WithValue(ctx, publicationKey{}, r)
		}
		var approved site.Origin
		if pushed != nil {
			if e := m.reviewPush(ctx, db, b, &r, pushed); e != nil {
				result = pushRefusal(e)
				return nil
			}
		} else if management.CredentialAction(r.Operation) {
			p, _, e := m.credentialReview(ctx, db, h, h.ID, r.Operation, *r.Selection)
			if e != nil || p.Plan != r.PlanDigest {
				result = deploymentRefusal(e)
				return nil
			}
		} else if management.AccessAction(r.Operation) {
			p, _, e := m.accessReview(ctx, db, h, h.ID, r.Operation, *r.Selection)
			if e != nil || p.Plan != r.PlanDigest {
				result = deploymentRefusal(e)
				return nil
			}
		} else if r.Operation == management.AcceptCloudflare {
			p, _, e := m.cloudflareReview(db, h, h.ID)
			if e != nil || p.Plan != r.PlanDigest {
				result = deploymentRefusal(e)
				return nil
			}
		} else if r.Operation == "setup" {
			selection := *r.Selection
			selection.ReviewedPlan = r.PlanDigest
			p, _, e := m.setupReview(ctx, db, h, b.Environment, selection)
			approved = site.Origin{URL: p.Origin, Address: p.Address}
			if e != nil || p.Plan != r.PlanDigest {
				result = deploymentRefusal(e)
				return nil
			}
		} else if r.Selection != nil {
			s, e := db.ActiveEnvironment(ctx, b.Environment)
			if e != nil || (!retiringAction(r.Operation) && registrationReady(db) != nil) {
				result = agent.Result{State: agent.Failed, Info: "unavailable"}
				return nil
			}
			if management.VariableAction(r.Operation) && s.Candidate.Open() {
				result = agent.Result{State: "waiting"}
				return nil
			}
			selection := *r.Selection
			selection.ReviewedPlan = r.PlanDigest
			p, e := m.deploymentPlan(ctx, db, s, b, r.Operation, selection)
			if e == nil && j.Actor == agent.OwnActor {
				e = m.ownUpdate(ctx, db, s, r)
			}
			approved = site.Origin{URL: p.Origin, Address: p.Address}
			if r.Operation == "stage-promote" {
				r.Stage, r.StageRevision, r.Baseline = p.StageDomain, p.StageRevision, p.Baseline
				r.Upstream, r.Confirm = p.Origin, p.InternalConfirmation
				if s.Container() {
					r.Schema = "unchanged"
				}
			}
			if e != nil || p.Plan != r.PlanDigest || p.Publish != r.Publish || len(p.Missing) > 0 || p.MissingKey || p.MissingAdmin {
				result = deploymentRefusal(e)
				return nil
			}
			if p.DNS == "missing" {
				result = agent.Result{State: agent.Failed, Info: "dns_missing"}
				return nil
			}
			if code := management.Refused(p); code != "" {
				result = agent.Result{State: agent.Failed, Info: code}
				return nil
			}
			if r.Operation == "setup-continue" {
				// The password was asked for exactly when the review said so.
				selection.Migrate = p.Migrate
				r.Selection = &selection
			}
		}
		if r.Operation == "register" {
			taken, e := db.DomainTaken(ctx, r.Domain)
			if e != nil || (!taken && registrationReady(db) != nil) {
				result = agent.Result{State: agent.Failed, Info: "unavailable"}
				return nil
			}
			if taken {
				result = agent.Result{State: agent.Failed, Info: "domain_taken"}
				return nil
			}
		}
		// A failed prerequisite is not evidence of a failed operation. Keep
		// the running boundary after these checks, including on a retry.
		if r.Operation == "deploy" || r.Operation == "rollback" || (r.Operation == "promote" || r.Operation == "stage-promote") || r.Operation == "migrate" {
			s, e := db.Site(r.Domain)
			if e != nil {
				return e
			}
			if r.PlanDigest != "" && r.Operation == "rollback" && s.Type == "proxy" {
				previous, e := m.rollbackTarget(ctx, db, s)
				if e == nil {
					e = m.checkUse(ctx, db, previous)
				}
				if e != nil {
					result = deploymentRefusal(e)
					return nil
				}
			}
			if !s.Direct() && m.services != nil && m.requireServices() != nil {
				result.Info = "required host service unavailable, run keelstead doctor then keelstead agent resume"
				return nil
			}
		}
		if !start() {
			return nil
		}
		if management.ExpiryAction(r.Operation) {
			// Queue completion is the policy commit. No inventory write.
			result = agent.Result{State: agent.Success, Info: "policy recorded"}
			return nil
		}
		result = agent.Result{State: agent.Review, Info: "check request journal before proceeding"}
		target := b.Environment
		if target == "" {
			target = h.ID
		}
		if err = db.BeginRequest(r.ID, r.Operation, target, j.Fingerprint); err != nil {
			return err
		}
		ctx = context.WithValue(ctx, writerKey{}, queuedWriter{db, h})
		if management.CredentialAction(r.Operation) {
			result = m.credentialRequest(ctx, db, r)
			return nil
		}
		if management.AccessAction(r.Operation) {
			result = m.accessRequest(ctx, db, r)
			return nil
		}
		if r.Operation == management.AcceptCloudflare {
			result = m.cloudflareRequest(ctx, db, r)
			return nil
		}
		if r.Operation == copyAction {
			result = m.uploadRequest(ctx, db, j, r)
			return nil
		}
		if r.Operation == "stage-seed" {
			result = m.seedRequest(ctx, db, r)
			return nil
		}
		if r.Operation == management.DeleteFolder {
			result = m.deleteFolder(ctx, db, r)
			return nil
		}
		if management.DatabaseAction(r.Operation) {
			var outcome agent.Result
			if management.DatabaseUserAction(r.Operation) {
				outcome = m.databaseUserRequest(ctx, db, r)
			} else if outcome = m.databaseRequest(ctx, db, r); outcome.State == agent.Success {
				result = outcome // Recorded together with the database.
				return nil
			}
			if ctx.Value(captureKey{}).(*captureOwner).guard.writer == nil {
				return nil
			}
			if err = db.FinishRequest(outcome.State, outcome.Info); err != nil {
				return err
			}
			result = outcome
			return nil
		}
		outcome := m.dispatch(ctx, db, r, approved)
		// Cancellation is already terminal in the journal under the decision gate.
		if (r.Operation == "promote" || r.Operation == "stage-promote") && outcome.State == agent.Cancelled {
			result = outcome
			return nil
		}

		if inStages(r.Operation) && ctx.Value(captureKey{}).(*captureOwner).guard.writer == nil {
			return nil
		}
		var fresh *Receipt
		if r.Operation == "backup" && r.Domain == "" && outcome.State == agent.Success {
			fresh = m.pendingBackupReceipt(ctx, db, outcome.Info)
		}
		if err = db.FinishRequest(outcome.State, outcome.Info); err != nil {
			if rev, e := db.RequestRevision(r.ID); e == nil && rev > 0 {
				result = switched(rev)
			}
			return err
		}
		if fresh != nil {
			// A missing freshness proof only disqualifies the backup for upgrade.
			_ = m.finishBackupReceipt(ctx, db, *fresh)
		}
		result = outcome
		return nil
	})
	if r.Operation == management.DeleteFolder {
		// Somebody wants the space. What does not go in time, keepRemoving removes.
		_ = m.host.removeAway(ctx, 5*time.Second)
	}
	// The writer can die after submission but before a rollback can yield
	// a conflicting backup. Fail this request and keep dispatch running.
	var unfinished *unfinishedOperation
	if r.Operation == "rollback" && result.State == agent.Blocked && errors.As(err, &unfinished) {
		return agent.Result{State: agent.Failed, Info: unfinished.Error()}
	}

	var refusal agent.Refusal
	if result.State == agent.Blocked && r.PlanDigest != "" && errors.As(err, &refusal) {
		return deploymentRefusal(err)
	}
	if errors.Is(err, errStaleBinding) && result.State == agent.Blocked {
		if r.PlanDigest != "" || pushed != nil {
			return agent.Result{State: agent.Failed, Info: "stale_plan"}
		}
		return agent.Result{State: agent.Failed, Info: errStaleBinding.Error()}
	}
	if (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errReserved)) && result.State == agent.Blocked {
		return agent.Result{State: "waiting"}
	}
	if result.State == agent.Success && r.Selection != nil {
		m.freeZip(ctx, *r.Selection)
	}
	m.cleanSoon(r.Operation)
	return result
}

// Preserve operational failures separately from changed preview inputs.
func deploymentRefusal(err error) agent.Result {
	var wrong *management.RoutingError
	if errors.As(err, &wrong) {
		return agent.Result{State: agent.Failed, Info: wrong.Code}
	}
	var code agent.Refusal
	if errors.As(err, &code) {
		if site.FolderCode(string(code)) || strings.HasPrefix(string(code), "wordpress_") || management.ImageResult(string(code)) {
			return agent.Result{State: agent.Failed, Info: string(code)}
		}
		switch code {
		case "credential_exists", "access_exists", "prepared_changed":
			return agent.Result{State: agent.Failed, Info: string(code)}
		case "insufficient_storage":
			return agent.Result{State: agent.Failed, Info: agent.BackupStorageFailure}
		case "upgrade_required", "capacity", "drain_pending", "network_capacity", "definition_missing", "php_missing", "artisan_missing", "image_unverified", "managed_setting", "setting_conflict", "link_unavailable", "too_many_variables", "draft_expired", "port_reserved", "port_range_overlap", "domain_taken", "setup_upgrade", "database_upgrade", "engine_missing", "mysql_driver_missing", "database_limit", "user_limit", "user_incomplete", "not_found", "name_taken", "name_reserved", "candidate_pending", "removal_pending", "site_stopped", "deployment_required", "migration_target", "database_incomplete", "setup_pending", "settings_pending", "dns_unavailable", "unavailable",
			"draft_changed", "route_failed", "names_required", "password_missing", "cloudflare_current", "command_missing", "rule_health", "needs_32", "commands_unapproved", "migration_untested", "migration_needs_deployment", "job_running", "cron_unapproved", "cron_limit", "domain_limit", "certificate_waiting", "key_mismatch", "not_covered", "expired", "chain_broken", "key_protected", "covers_other_site", "still_listed",
			"upgrade_needed", "key_missing", "too_many_waiting", "too_many_keys", "address_changed", "files_busy",
			"username_taken", "too_many_accounts", "account_missing", "no_folder", "sftp_failed", "sftp_missing", "sftp_port_taken":
			return agent.Result{State: agent.Failed, Info: string(code)}
		}
	}
	return agent.Result{State: agent.Failed, Info: "stale_plan"}
}

func (m SiteManager) dispatch(ctx context.Context, db *inventory.Store, r agent.Request, approved site.Origin) agent.Result {
	defer m.wakeSFTP() // It may have made or changed a folder that accounts see.
	var err error
	if management.ProcessAction(r.Operation) {
		return m.processRequest(ctx, db, r)
	}
	info := "complete"
	saving := management.VariableAction(r.Operation)
	switch management.StageVerb(r.Operation) {
	case "env-set", "env-unset", "uploads-enable":
		var out agent.Result
		if out, err = m.configRequest(ctx, db, r); err == nil {
			return out
		}
	case management.SaveCommands:
		err = m.saveCommands(ctx, r)
	case management.SaveFolders:
		err = m.saveFolders(ctx, r)
	case management.SaveOverlap:
		err = m.saveOverlap(ctx, r)
	case management.SaveSource:
		err = m.saveSource(ctx, r)
	case management.SaveCron, management.RemoveCron, management.PauseCron, management.ResumeCron:
		err = m.changeCron(ctx, r)
	case management.AllowCI, management.CICommandsOn:
		err = m.changeCI(ctx, r)
	case management.AddSFTP, management.ChangeSFTP, management.StartSFTP:
		err = m.changeSFTP(ctx, r)
	case management.ApplicationPassword:
		return m.applicationRequest(ctx, db, r)
	case management.WordPressPassword, management.WordPressUpdates:
		return m.wordpressRequest(ctx, r)
	case management.RoutingApply:
		return m.routingRequest(ctx, db, r)
	case management.SaveProtection:
		return routingResult(db, r, m.saveProtection(ctx, r.Domain, *r.Selection))
	case management.SaveCache:
		return routingResult(db, r, m.saveCache(ctx, r.Domain, *r.Selection))
	case "retire", "stage-retire":
		s, e := db.Site(r.Domain)
		if e != nil {
			return interrupted
		}
		if e = m.retire(ctx, r.Domain, Confirmation(s), r.Operation == "stage-retire" && r.Selection != nil && r.Selection.Policy != ""); e != nil {
			if pending, check := db.PendingRetirement(); check == nil && pending.SiteID == s.ID {
				return agent.Result{State: agent.Failed, Info: "retirement_pending"}
			}
			return interrupted
		}
	case "stage-prepare", "stage-create":
		return m.allocateRequest(ctx, db, r)
	case "register":
		var h inventory.Server
		h, err = db.Server()
		if err == nil {
			info, err = db.RegisterRequest(h.ID, *r.Application)
		}
		if errors.Is(err, site.ErrConflict) {
			return agent.Result{State: agent.Failed, Info: "domain_taken"}
		}
		if err != nil {
			return registrationOutcome(db, r.ID)
		}
	case "backup":
		scope := r.Domain
		if scope == "" {
			scope = "host"
		}
		var receipt Receipt
		receipt, err = m.trackRequest(db.RequestID(), "manual", scope, func() (Receipt, error) {
			return m.backup(ctx, r.Domain, agent.Version, "", "")
		})
		if err == nil {
			info = receipt.ID
		} else if receipt.ID != "" {
			return agent.Result{State: agent.Review, Info: "verify archive and backup history"}
		} else if errors.Is(err, database.ErrDumpCleanup) {
			return agent.Result{State: agent.Review, Info: "check database dump cleanup and backup history"}
		} else if errors.Is(err, errYield) || errors.Is(err, context.Canceled) || ctx.Err() == context.Canceled {
			return agent.Result{State: agent.Cancelled, Info: "backup stopped, check history for any fallback archives"}
		} else if storageError(err) {
			return agent.Result{State: agent.Failed, Info: agent.BackupStorageFailure}
		}
	case "stop", "start", "restart":
		err = m.Lifecycle(ctx, r.Domain, r.Operation, r.ExpectedRevision)
	case management.AddNames, management.EditNames, management.RemoveNames, management.ChangeMainName, management.InstallCertificate, management.AutomaticCertificate:
		err = m.changeNames(ctx, r)
	case "publish":
		err = m.PutOnline(ctx, r.Domain, r.Selection.Address, r.ExpectedRevision)
	case "runtime":
		if v := r.Selection.Static; v != nil {
			err = m.ChangeStatic(ctx, r.Domain, *v, r.ExpectedRevision)
			break
		}
		if v := r.Selection.PHP; v != nil {
			err = m.ChangePHP(ctx, r.Domain, *v, r.ExpectedRevision)
			break
		}
		if v := r.Selection.Proxy; v != nil {
			err = m.ChangeProxy(ctx, r.Domain, *v, approved, r.ExpectedRevision)
			break
		}
		if v := r.Selection.Start; v != nil {
			err = m.ChangeStart(ctx, r.Domain, *v, r.ExpectedRevision)
			break
		}
		err = m.ChangeRuntime(ctx, r.Domain, r.Selection.Serving(), r.Selection.Restart, r.ExpectedRevision)
	case "memory":
		err = m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error { return db.SetMemory(s, r.Selection.Memory) })
	case "approve-origin":
		err = m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error {
			// This exact pin passed review under the same writer. Do not resolve again.
			return db.ApproveOrigin(s, approved)
		})
	case "approve-repository":
		err = m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error { return db.Authorize(s, r.Selection.Repository) })
	case "launch":
		s, e := db.Site(r.Domain)
		err = e
		if err == nil {
			var c site.Candidate
			if s.Type == "proxy" {
				var out Prepared
				out, err = m.PrepareRelease(ctx, r.Domain, DirectRelease{Kind: s.Type, Input: r.Selection.Origin, Health: r.Selection.Health, Expected: r.ExpectedRevision})
				c = out.Candidate
			} else if s.Type == "static" {
				c, err = m.launchStatic(ctx, r.Domain, *r.Selection, r.ExpectedRevision)
			} else if r.Selection.Prepared != "" {
				c, err = m.launchStaged(ctx, r.Domain, *r.Selection, r.ExpectedRevision)
			} else if r.Operation == "stage-launch" && s.Revision == 0 {
				prod, e := db.StagingSource(s)
				if e != nil {
					err = e
				} else {
					c, err = m.LaunchStaging(ctx, prod.Domain, s.Domain, s.BaselineID)
				}
			} else if r.Operation == "stage-launch" {
				c, err = m.launchOnline(ctx, db, r, func(ctx context.Context) (site.Candidate, error) {
					return m.LaunchServing(ctx, r.Domain, s.Repository+"@"+r.Selection.Digest, r.Selection.Folder, r.Selection.Answers(), r.ExpectedRevision)
				})
			} else {
				c, err = m.LaunchServing(ctx, r.Domain, s.Repository+"@"+r.Selection.Digest, r.Selection.Folder, r.Selection.Answers(), r.ExpectedRevision)
			}
			if err == nil {
				info = c.ID
			}
		}
	case "root":
		var c site.Candidate
		if c, err = m.launchOnline(ctx, db, r, func(ctx context.Context) (site.Candidate, error) {
			out, err := m.ChangeFolder(ctx, r.Domain, *r.Selection.Folder, r.ExpectedRevision)
			return out.Candidate, err
		}); err == nil {
			info = c.ID
		}
	case "setup", "setup-continue":
		return m.setupRequest(context.WithoutCancel(ctx), db, r, approved)
	case "update":
		// Only admission was bounded. A started update runs to its end.
		err = m.updateStages(context.WithoutCancel(ctx), db, r)
	case "activate":
		err = m.activateVersion(ctx, db, r)
	case "discard":
		id := r.CandidateID
		if r.Selection != nil {
			id = r.Selection.Candidate
		}
		err = m.discard(ctx, r.Domain, id)
	case agent.FollowAddress:
		err = m.followAddress(ctx, r.Domain, r.Upstream, r.ExpectedRevision)
	case "deploy":
		var c site.Candidate
		c, err = m.Launch(inOneGo(ctx), r.Domain, r.Image, r.ExpectedRevision)
		if err == nil {
			if err = m.Activate(ctx, r.Domain, c.ID, r.Mode, r.ExpectedRevision); err != nil {
				err = m.dropWaiting(db, r.Domain, c.ID, err)
			}
		}
	case "rollback":
		if r.EmptyFolders {
			ctx = WithEmptyFolders(ctx)
		}
		err = m.Rollback(WithCapacityWarning(ctx, func(w string) { info += ". Warning: " + w }), r.Domain, r.ExpectedRevision)
	case "migrate":
		var code int
		code, err = m.Run(ctx, r.Domain, RunOptions{Image: r.Image, Migration: true, MigrationID: r.MigrationID, BackupConfirmed: r.BackupConfirmed, Args: r.Commands[0]}, io.Discard)
		if err == nil && code != 0 {
			err = errors.New("nonzero migration exit")
		}
	case "promote", "stage-promote":
		_, err = m.Promote(ctx, PromotionRequest{Stage: r.Stage, Production: r.Domain, Baseline: r.Baseline, Upstream: r.Upstream, StageRevision: r.StageRevision, Confirm: r.Confirm, Schema: r.Schema, Version: agent.Version, Commands: r.Commands}, io.Discard)
	default:
		return agent.Result{State: agent.Failed, Info: "unsupported operation"}
	}
	if err != nil {
		var unfinished *unfinishedOperation
		if r.Operation == "rollback" && errors.As(err, &unfinished) {
			return agent.Result{State: agent.Failed, Info: unfinished.Error()}
		}

		if errors.Is(err, errPromotionCancelled) {
			return agent.Result{State: agent.Cancelled, Info: errPromotionCancelled.Error()}
		}
		if r.Operation == "update" && errors.Is(err, errPartsOpen) || errors.Is(err, errAddressOpen) {
			return interrupted
		}
		if r.Operation == "update" && errors.Is(err, database.ErrDumpCleanup) {
			return agent.Result{State: agent.Review, Info: "check database dump cleanup and backup history"}
		}
		// Never return application output, command lines or service errors.
		result := agent.Result{State: agent.Failed, Info: "inspect site status and backup history"}
		migrated := false
		if r.Operation != "backup" {
			result = m.changeError(db, r)
			migrated = result.Info == inventory.MigratedNotSwitched
			var handoff *handoffError
			if result.State == agent.Switched && errors.As(err, &handoff) {
				result.Info += ", pending " + strings.Join(handoff.pending, ", ")
			}
		}
		var capacity *engine.BridgeCapacityError
		switch {
		case errors.As(err, &capacity):
			result.Info += ". " + capacity.Error()
		case errors.Is(err, engine.ErrBridgePool):
			result.Info += ". " + engine.ErrBridgePool.Error()
		case errors.Is(err, engine.ErrNoAddress):
			result.Info += ". " + engine.ErrNoAddress.Error()
		}
		if r.Operation == "update" && result.State == agent.Failed && errors.Is(err, errYield) {
			return agent.Result{State: agent.Cancelled, Info: rolledBackInfo}
		}
		runtime := management.StageVerb(r.Operation) == "runtime"
		if (r.Operation == "promote" || r.Operation == "stage-promote") && result.State == agent.Review && promotionEnded(db, r) {
			var code agent.Refusal
			if errors.As(err, &code) && (site.FolderCode(string(code)) || code == "prepared_changed") || removing(db, r.Domain) {
				result = agent.Result{State: agent.Failed, Info: "inspect site status and backup history"}
			}
		}
		if r.PlanDigest != "" && result.State == agent.Failed && result.Info != inventory.UpdateReady {
			var code agent.Refusal
			var memory *engine.MemoryError
			switch {
			case errors.Is(err, errNotBack):
				result.Info = string(errNotBack) // The site is off, whatever the first reason was.
			case pullRefusal(err) != "":
				result.Info = pullRefusal(err)
			case errors.Is(err, engine.ErrImagePull) && errors.As(err, &code):
				result.Info = string(code) // It was downloaded, and cannot run on this site.
			case runtime && errors.As(err, &memory):
				result.Info = management.CapacityResult(memory.Needed, memory.Free)
			case runtime && errors.As(err, &code) && code == "readiness_failed":
				result.Info = "checks_failed"
			case errors.Is(err, engine.ErrImagePull):
				result.Info = "image_pull_failed"
			case errors.As(err, &code) && !(saving && code == "readiness_failed"):
				result.Info = string(code)
			case errors.As(err, &capacity) || errors.Is(err, engine.ErrBridgePool) || errors.Is(err, engine.ErrNoAddress):
				result.Info = "capacity"
			case storageError(err):
				result.Info = "storage"
			case removing(db, r.Domain):
				result.Info = string(errRemoving)
			}
			if migrated && result.Info != inventory.MigratedNotSwitched {
				result.Info = inventory.MigratedNotSwitched + ": " + result.Info
			}
		}
		var process *processOutcome
		moves := r.Operation == "activate" || r.Operation == "restart" || r.Operation == "update" || r.Operation == "publish" || r.Operation == management.ChangeMainName || runtime || saving
		if r.PlanDigest != "" && moves && result.State == agent.Failed && errors.As(err, &process) && process.code == "drain_pending" {
			result.Info = "worker_drain_pending"
		}
		// Every change waits for the jobs before it does something that could
		// not be left as it is.
		if errors.Is(err, errJobRunning) && requireSettled(db) == nil {
			result = agent.Result{State: agent.Failed, Info: string(errJobRunning)}
		}
		// Keep a stop's review hold and any committed switch intact.
		if r.PlanDigest != "" && (moves || r.Operation == "stop") && (result.State == agent.Failed || result.State == agent.Review) && errors.Is(err, errSchedulerDrain) {
			result.Info = "scheduler_drain_pending"
			if errors.Is(err, engine.ErrLegacyScheduler) {
				result.Info = "scheduler_legacy"
			}
		}
		var timeout *database.TimeoutError
		if errors.As(err, &timeout) && r.Operation != "update" {
			result.Info = timeout.Error() + ". " + result.Info
		}
		return result
	}
	return agent.Result{State: agent.Success, Info: info}
}

// rolledBackInfo is the result of an update that gave way to a rollback.
const rolledBackInfo = "stopped for a rollback of this site"

func switched(revision int64) agent.Result {
	return agent.Result{State: agent.Switched, Info: fmt.Sprintf("switched, follow-up needed at revision %d, inspect workers and cleanup before retrying", revision)}
}

// promotionEnded proves that a promotion changed nothing but its own release: it
// did not switch, none of its steps is open and no migration began.
func promotionEnded(db *inventory.Store, r agent.Request) bool {
	rev, err := db.RequestRevision(r.ID)
	if err != nil || rev > 0 || requireSettled(db) != nil {
		return false
	}
	if v, err := db.RequestVersion(r.ID); err != nil || v.ID != "" {
		return false // CommandsStopped tells it.
	}
	jobs, err := db.RequestJobs(r.ID)
	return err == nil && !slices.ContainsFunc(jobs, func(j inventory.JournalEntry) bool { return j.Open() || j.Operation == "site.migrate" })
}

// Classify an ordinary refusal only when all evidence is readable. A crash
// with missing intent remains ambiguous and goes through Recover instead.
func (m SiteManager) changeError(db *inventory.Store, r agent.Request) agent.Result {
	review := agent.Result{State: agent.Review, Info: "inspect journal and application state"}
	rev, err := db.RequestRevision(r.ID)
	if err != nil {
		return review
	}
	if rev > 0 {
		return switched(rev)
	}
	if runtime := management.StageVerb(r.Operation) == "runtime" || r.Operation == agent.FollowAddress; runtime || r.Operation == "update" || r.Operation == "publish" {
		outcome := db.UpdateOutcome
		switch {
		case runtime:
			outcome = db.RuntimeOutcome
		case r.Operation == "publish":
			outcome = db.PublishOutcome
		}
		if state, info, e := outcome(r.ID); e == nil {
			return agent.Result{State: state, Info: info}
		}
		return review
	}
	if management.NameAction(r.Operation) {
		if state, info, e := db.DomainOutcome(r.Operation, r.ID); e == nil && state != "" {
			return agent.Result{State: state, Info: info}
		}
		return review
	}
	if management.VariableAction(r.Operation) {
		if state, info, e := db.SaveOutcome(r.ID); e == nil && state != "" {
			return agent.Result{State: state, Info: info}
		}
		return review
	}
	if code, e := db.CommandsStopped(r.ID); e != nil {
		return review
	} else if code != "" {
		s, e := db.Site(r.Domain)
		if e != nil || (s.Candidate.Open() && s.Candidate.Step != "removing") != (code == inventory.UpdateReady) || requireSettled(db) != nil {
			return review
		}
		return agent.Result{State: agent.Failed, Info: code}
	}
	jobs, err := db.RequestJobs(r.ID)
	if err != nil {
		return review
	}
	if r.Operation == "rollback" && r.PlanDigest != "" {
		s, e := db.Site(r.Domain)
		if e != nil || s.Candidate.Open() && s.Candidate.Step != "removing" {
			return review
		}
	}
	if r.Operation == "start" || r.Operation == "stop" {
		for _, entry := range jobs {
			if entry.Step == "complete" || entry.Finished == "" || (entry.Operation == "site.drain" && entry.Step == "intent") {
				return review
			}
		}
	}
	if len(jobs) == 0 {
		attempts, e := m.BackupHistory()
		if e != nil {
			return review
		}
		for _, a := range attempts {
			if a.RequestID == r.ID {
				return review
			}
		}
		return agent.Result{State: agent.Failed, Info: "refused before changes"}
	}
	if (r.Operation == "promote" || r.Operation == "stage-promote") || r.Operation == "migrate" || requireSettled(db) != nil {
		return review
	}
	return agent.Result{State: agent.Failed, Info: "inspect site status and candidate"}
}

func (m SiteManager) CanAcknowledge(j agent.Job) error {
	retry := false
	check := func(db *inventory.Store, h inventory.Server) error {
		matches, err := db.MatchesInventory(j.Inventory)
		if err != nil {
			return err
		}
		if h.ID != j.Server || !matches {
			return errors.New("cannot verify request against a different inventory. For a reviewed pre-restore hold see job ack ID --after-host-restore")
		}
		if j.Operation == copyAction {
			p, err := db.PriorRequest(j.ID)
			if err != nil {
				return err
			}
			if p.State == "started" {
				op, err := db.RequestOperation(j.ID)
				if err != nil || op != copyAction || p.Target != j.Environment {
					return errUpload
				}
				if retry {
					return errors.New("upload recovery still pending, retry job ack after checking the request journal")
				}
				retry = true
			}
		}
		return db.CheckRequestSettled(j.ID)
	}
	if err := m.withInventory(false, check); err != nil || !retry {
		return err
	}
	// Reuse crash recovery outside the inventory read. It locks the exact
	// two-site ticket and never publishes scratch or repeats the copy.
	m.Recover(j)
	return m.withInventory(false, check)
}

// A full restore requires a schema-1 target. Its original init job is
// retained, so we can prove the hold belongs to this formerly empty host.
// Never waive settlement checks on the restored inventory.
func (m SiteManager) CanAcknowledgeRestored(j agent.Job) error {
	return m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		current, err := db.InventoryID()
		if err != nil {
			return err
		}
		if h.ID != j.Server || current == h.Job || j.Inventory != h.Job || j.Operation != "backup" || j.Domain != "" {
			return errors.New("expected a pre-restore full backup hold on this newly restored host")
		}
		state, _, err := db.RequestOutcome(j.ID)
		if err != nil {
			return err
		}
		if state != "" {
			return errors.New("request exists in the restored inventory, inspect its journal")
		}
		return nil
	})
}

var interrupted = agent.Result{State: agent.Review, Info: "interrupted request: inspect journal and site state"}

func registrationOutcome(db *inventory.Store, id string) agent.Result {
	if env, e := db.RegisteredRequest(id); e == nil {
		return agent.Result{State: agent.Success, Info: env}
	}
	if db.RegistrationUncommitted(id) {
		return agent.Result{State: agent.Failed, Info: "unavailable"}
	}
	return interrupted
}

func interruptedOutcome(db *inventory.Store, id string) (agent.Result, error) {
	if op, e := db.RequestOperation(id); e == nil && isSetup(op) {
		state, info, e := db.SetupOutcome(id)
		return agent.Result{State: state, Info: info}, e
	}
	if registration := registrationOutcome(db, id); registration.State != agent.Review {
		return registration, nil
	}
	rev, err := db.RequestRevision(id)
	if err != nil {
		return interrupted, err
	}
	op, e := db.RequestOperation(id)
	if e == nil && rev == 0 && op != "update" {
		if code, e := db.CommandsStopped(id); e != nil || code != "" {
			return agent.Result{State: agent.Failed, Info: code}, e
		}
	}
	if runtime := management.StageVerb(op) == "runtime"; e == nil && (op == "publish" || runtime) {
		outcome := db.PublishOutcome
		if runtime {
			outcome = db.RuntimeOutcome
		}
		state, info, e := outcome(id)
		if state == "" && e == nil {
			return switched(rev), nil
		}
		return agent.Result{State: state, Info: info}, e
	}
	if e == nil && management.NameAction(op) {
		state, info, e := db.DomainOutcome(op, id)
		if state == "" && e == nil {
			return switched(rev), nil
		}
		return agent.Result{State: state, Info: info}, e
	}
	if e == nil && op == management.ApplicationPassword {
		// Whatever is online, only a finished change is a success. Repeating
		// it continues it.
		if done, e := db.ApplicationChanged(id); e != nil || !done {
			return agent.Result{State: agent.Failed, Info: "user_incomplete"}, e
		}
		return agent.Result{State: agent.Success, Info: "complete"}, nil
	}
	if rev > 0 {
		return switched(rev), nil
	}
	if e != nil {
		return interrupted, e
	}
	if jobs, e := db.RequestJobs(id); op == management.WordPressPassword && e == nil && !slices.ContainsFunc(jobs, func(j inventory.JournalEntry) bool { return j.Operation != "site.run" }) {
		// Nobody can tell which password counts now. Another one settles it.
		return agent.Result{State: agent.Failed, Info: string(wordpressCommand)}, nil
	}
	if op == "update" {
		state, info, e := db.UpdateOutcome(id)
		return agent.Result{State: state, Info: info}, e
	}
	if op == "restart" || op == "rollback" || op == "stage-promote" {
		state, info, e := db.RestartOutcome(id)
		return agent.Result{State: state, Info: info}, e
	}
	if op == management.RoutingApply || op == management.SaveProtection || op == management.SaveCache {
		state, info, e := db.RoutingOutcome(id)
		return agent.Result{State: state, Info: info}, e
	}
	if management.VariableAction(op) {
		if state, info, e := db.SaveOutcome(id); e != nil || state != "" {
			return agent.Result{State: state, Info: info}, e
		}
	}
	if management.DatabaseUserAction(op) {
		if done, e := db.AccountComplete(id); e != nil || !done {
			return agent.Result{State: agent.Failed, Info: "user_incomplete"}, e
		}
		return agent.Result{State: agent.Success, Info: "complete"}, nil
	}
	if op == "database-create" {
		// Completion and journal success commit together. No earlier
		// provisioning steps prove that application grants are complete.
		return agent.Result{State: agent.Failed, Info: "database_incomplete"}, nil
	}
	if retiringAction(op) {
		if state, info := db.RetirementOutcome(id); state != "" {
			return agent.Result{State: state, Info: info}, nil
		}
		return interrupted, nil
	}
	// A copy or a promotion safety backup can precede the first linked job.
	if op == copyAction || management.BackupAction(op) || op == "stage-seed" || op == "stage-promote" {
		return interrupted, nil
	}
	if op == "stage-prepare" || op == "stage-create" {
		return cloneOutcome(db, id), nil
	}
	if management.DeploymentAction(op) {
		op = management.StageVerb(op)
		entries, e := db.RequestJobs(id)
		if e != nil {
			return interrupted, e
		}
		if len(entries) == 0 && op != "discard" {
			return agent.Result{State: agent.Failed, Info: "refused before changes"}, nil
		}
		if management.ConfigAction(op) && len(entries) > 0 {
			for _, job := range entries {
				if job.Operation == "site.env" || job.Operation == "site.uploads" && job.Step == "complete" {
					return agent.Result{State: agent.Success, Info: "complete"}, nil
				}
			}
			return interrupted, nil
		}
		if len(entries) == 1 {
			entry := entries[0]
			switch {
			case (op == "memory" && entry.Operation == "site.memory" || op == management.SaveCommands && entry.Operation == "site.commands" || op == management.SaveSource && entry.Operation == inventory.SaveSourceOp || management.CronAction(op) && entry.Operation == inventory.CronOperation || management.CIAction(op) && entry.Operation == inventory.CIOperation || management.SFTPAction(op) && entry.Operation == inventory.SFTPOperation || op == management.SaveFolders && entry.Operation == inventory.SaveFoldersOp || op == management.WordPressUpdates && entry.Operation == inventory.WordPressUpdatesOp || op == management.WordPressPassword && entry.Operation == inventory.WordPressPasswordOp || op == management.SaveOverlap && entry.Operation == inventory.OverlapOp || op == management.DeleteFolder && entry.Operation == inventory.DeleteFolderOp || (op == "approve-origin" || op == "approve-repository") && entry.Operation == "site.authorize") && entry.Step == "complete",
				op == "discard" && entry.Operation == "site.discard" && entry.Step == "discarded":
				return agent.Result{State: agent.Success, Info: "complete"}, nil
			case (op == "launch" || op == "root") && entry.Step == "failed":
				// It was to go online at once, and the version before is back.
				state, info, e := db.RestartOutcome(id)
				return agent.Result{State: state, Info: info}, e
			case (op == "launch" || op == "root") && entry.Operation == "site.private" && entry.Step == "ready":
				return agent.Result{State: agent.Success, Info: entry.ID}, nil
			}
		}
	}
	return interrupted, nil
}

// Reconcile also repairs journals left by older agents or a busy writer
// during restart. Never infer success from individual completed steps.
func reconcileRequests(db *inventory.Store, active ...string) error {
	ids, err := db.InterruptedRequests()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if slices.Contains(active, id) {
			continue
		}
		if err = db.SkipRequest(id); err != nil {
			return err
		}
		result, err := interruptedOutcome(db, id)
		if err != nil {
			return err
		}
		if err = db.FinishInterrupted(id, result.State, result.Info); err != nil {
			return err
		}
	}
	return db.SkipLeft(active...)
}

func (m SiteManager) Recover(j agent.Job) agent.Result {
	if j.Operation == copyAction && m.recoverUpload(j) != nil {
		return interrupted
	}
	if inStages(j.Operation) || j.Operation == "rollback" || j.Operation == "restart" || j.Operation == "stage-promote" || j.Operation == "publish" || management.StageVerb(j.Operation) == "runtime" || j.Operation == agent.FollowAddress || management.NameAction(j.Operation) || j.Operation == management.ApplicationPassword || j.Operation == management.WordPressPassword || j.Operation == management.RoutingApply || j.Operation == management.SaveProtection || j.Operation == management.SaveCache || management.VariableAction(j.Operation) && m.restarting(j.ID) {
		out := m.recoverUpdate(j, 30*time.Second)
		if j.Operation == "update" {
			m.endPush(j.ID, out, "", true)
		}
		return out
	}
	if m.stoppedInCommands(j.ID) || m.stoppedFirst(j.Environment) {
		return m.recoverUpdate(j, 30*time.Second)
	}
	if management.DatabaseUserAction(j.Operation) {
		m.completeLogin(j)
	}
	res := interrupted
	// A direct CLI writer may be busy when the agent restarts. In that case
	// read committed evidence immediately and let site reconcile persist it.
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	write := true
	recoverJob := func(db *inventory.Store, h inventory.Server) error {
		matches, err := db.MatchesInventory(j.Inventory)
		if err != nil || !matches || h.ID != j.Server {
			return err
		}
		state, info, err := db.RequestOutcome(j.ID)
		if err != nil {
			return err
		}
		if j.Operation == "register" && (state == agent.Success || state == "started") {
			outcome := registrationOutcome(db, j.ID)
			if state == agent.Success && (outcome.State != agent.Success || outcome.Info != info) {
				return nil
			}
			res = outcome
			if state == "started" && write {
				return db.FinishInterrupted(j.ID, res.State, res.Info)
			}
			return nil
		}
		switch state {
		case "":
			if management.DeploymentAction(j.Operation) && j.Action != "" {
				res = agent.Result{State: agent.Failed, Info: "refused before changes"}
			}
		case agent.Success, agent.Cancelled, agent.Failed, agent.Review, agent.Switched:
			res = agent.Result{State: state, Info: info}
		case "started":
			res, err = interruptedOutcome(db, j.ID)
			if err == nil && write {
				return db.FinishInterrupted(j.ID, res.State, res.Info)
			}
		}
		return err
	}
	if err := m.inventoryContext(ctx, true, recoverJob); err != nil {
		write = false
		_ = m.withInventory(false, recoverJob)
	}
	return res
}

func (m SiteManager) ServeAgent(ctx context.Context) error {
	m = m.forAgent()
	if err := m.supported(); err != nil {
		return err
	}
	l := m.host
	if err := l.directories(false); err != nil {
		return err
	}
	if err := os.Mkdir(l.run, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if err := private(l.run, true); err != nil {
		return err
	}
	guard, err := lock(l.run)
	if err != nil {
		return errors.New("agent already running")
	}
	defer guard.Close()
	if err = private(l.key(), false); err != nil {
		return err
	}
	key, err := os.ReadFile(l.key())
	if err != nil {
		return err
	}
	defer clear(key)
	m.sweepAtStart(ctx)
	q, err := agent.Open(filepath.Join(l.data, "queue.db"), key, m)
	if err != nil {
		return err
	}
	defer q.Close()
	// Checks of files go on without a page, and end with the agent.
	checking, stopChecking := context.WithCancel(ctx)
	checked := make(chan struct{})
	go func() {
		defer close(checked)
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		m.serveFiles(checking, tick.C)
	}()
	defer func() { stopChecking(); <-checked }()
	removing, stopRemoving := context.WithCancel(ctx)
	removed := make(chan struct{})
	go func() {
		defer close(removed)
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		m.keepRemoving(removing, tick.C)
	}()
	defer func() { stopRemoving(); <-removed }()
	returning, stopReturning := context.WithCancel(ctx)
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		m.keepVersions(returning, tick.C)
	}()
	defer func() { stopReturning(); <-returned }()
	keeping, stopKeeping := context.WithCancel(ctx)
	kept := make(chan struct{})
	go func() {
		defer close(kept)
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		m.serveDisks(keeping, tick.C)
	}()
	defer func() { stopKeeping(); <-kept }()
	sharing, stopSharing := context.WithCancel(ctx)
	shared := make(chan struct{})
	go func() {
		defer close(shared)
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		m.serveSFTP(sharing, tick.C)
	}()
	defer func() { stopSharing(); <-shared }()
	clearing, stopClearing := context.WithCancel(ctx)
	cleared := make(chan struct{})
	go func() {
		defer close(cleared)
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		m.keepClearing(clearing, tick.C)
	}()
	defer func() { stopClearing(); <-cleared }()
	// A stopped Composer can have left an access secret in memory.
	sweeping, stopSweeping := context.WithCancel(ctx)
	swept := make(chan struct{})
	go func() { defer close(swept); m.sweepPackagesAtStart(sweeping) }()
	defer func() { stopSweeping(); <-swept }()
	if l == production {
		optional, cancel := context.WithCancel(ctx)
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			authority := func() string {
				state, err := routing.ReadManagement()
				if err != nil || !state.Enabled() {
					return ""
				}
				return state.Host() + ":9443"
			}
			management.Watch(optional, agent.Version, func() bool { return authority() != "" }, q.Management(authority))
		}()
		defer func() { cancel(); <-stopped }()
		// A change of the dashboard's public address that was cut off.
		closing, stopClosing := context.WithCancel(ctx)
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			tick := time.NewTicker(time.Minute)
			defer tick.Stop()
			m.keepPanel(closing, tick.C)
		}()
		defer func() { stopClosing(); <-closed }()
		// One metric sample a minute for the server charts.
		recording, stopRecording := context.WithCancel(ctx)
		recorded := make(chan struct{})
		go func() {
			defer close(recorded)
			tick := time.NewTicker(time.Minute)
			defer tick.Stop()
			m.recordHistory(recording, tick.C)
		}()
		defer func() { stopRecording(); <-recorded }()
		// Old access logs go every hour.
		cleaning, stopCleaning := context.WithCancel(ctx)
		cleaned := make(chan struct{})
		go func() {
			defer close(cleaned)
			tick := time.NewTicker(time.Hour)
			defer tick.Stop()
			m.keepAccessLogsShort(cleaning, tick.C)
		}()
		defer func() { stopCleaning(); <-cleaned }()
		// Cloudflare publishes the networks for Cloudflare only.
		comparing, stopComparing := context.WithCancel(ctx)
		compared := make(chan struct{})
		go func() {
			defer close(compared)
			tick := time.NewTicker(time.Hour)
			defer tick.Stop()
			m.keepCloudflare(comparing, tick.C)
		}()
		defer func() { stopComparing(); <-compared }()
		// So does what uploads left.
		sweeping, stopSweeping := context.WithCancel(ctx)
		swept := make(chan struct{})
		go func() {
			defer close(swept)
			tick := time.NewTicker(time.Hour)
			defer tick.Stop()
			m.keepUploadsShort(sweeping, tick.C)
		}()
		defer func() { stopSweeping(); <-swept }()
		// Newer versions at wordpress.org, and the security releases of WordPress.
		watching, stopWatching := context.WithCancel(ctx)
		watched := make(chan struct{})
		go func() {
			defer close(watched)
			tick := time.NewTicker(10 * time.Minute)
			defer tick.Stop()
			m.watchWordPress(watching, tick.C, q)
		}()
		defer func() { stopWatching(); <-watched }()
		// The addresses of the services behind the proxies.
		following, stopFollowing := context.WithCancel(ctx)
		followed := make(chan struct{})
		go func() {
			defer close(followed)
			tick := time.NewTicker(proxyPeriod)
			defer tick.Stop()
			m.watchProxies(following, tick.C, q)
		}()
		defer func() { stopFollowing(); <-followed }()
		// Alerts by email and Slack.
		alerting, stopAlerting := context.WithCancel(ctx)
		alerted := make(chan struct{})
		go func() { defer close(alerted); m.newAlertWatch(q).run(alerting) }()
		defer func() { stopAlerting(); <-alerted }()
		// Cron jobs of the sites.
		starting, stopStarting := context.WithCancel(ctx)
		started := make(chan struct{})
		go func() { defer close(started); m.serveCron(starting) }()
		defer func() { stopStarting(); <-started }()
	}

	return q.Serve(ctx, filepath.Join(l.run, "agent.sock"))
}

// JobJournal works without the daemon, including during operator recovery.
type JobJournal struct {
	ID, State, Result string
	Jobs              []inventory.JournalEntry
	Backups           []Attempt
}

func (m SiteManager) JobJournal(id string) (j JobJournal, err error) {
	j.ID = id
	err = m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		j.State, j.Result, e = db.RequestOutcome(id)
		if e != nil {
			return e
		}
		j.Jobs, e = db.RequestJobs(id)
		return e
	})
	if err != nil {
		return
	}
	history, err := m.BackupHistory()
	for _, a := range history {
		if a.RequestID == id {
			j.Backups = append(j.Backups, a)
		}
	}
	return
}
