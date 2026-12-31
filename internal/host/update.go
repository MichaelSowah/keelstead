// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

func updateReview(s site.Site, image string) error {
	switch {
	case !s.Container() || s.Allows(image) != nil:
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
	err := m.runStages(ctx, db, r)
	if err == nil || pushOf(ctx) == nil {
		return err
	}
	if ctx.Value(captureKey{}).(*captureOwner).guard.writer == nil {
		return err // The recovery does the rest.
	}
	h, e := db.Server()
	if e == nil {
		e = m.dropPush(db, h.ID, r.ID)
	}
	return errors.Join(keyError(err), e)
}

func (m SiteManager) runStages(ctx context.Context, db *inventory.Store, r agent.Request) (err error) {
	guard, pushed := ctx.Value(captureKey{}).(*captureOwner).guard, pushOf(ctx)
	first, err := db.Site(r.Domain)
	if err != nil {
		return err
	}
	next := site.Release{Image: first.Repository + "@" + r.Selection.Digest, Folder: first.Active.Folder, Label: r.Selection.Label, Names: first.Active.Names, Serving: r.Selection.Answers()}
	var chosen nextSettings
	var public publicFiles
	direct, renews := false, false
	var change checkRecord
	if first.Type == "static" {
		if public, err = m.publicFor(ctx, db, first, r.Selection.Prepared, r.Selection.Folder, r.Selection.SPA); err == nil {
			err = m.verifiedTree(ctx, public.prepared.Files)
		}
		if err != nil {
			return err
		}
	} else if rec, _, parts, e := m.preparedParts(ctx, db, first, r.Selection.Prepared); e != nil {
		return e
	} else if parts {
		direct, change = true, rec
	} else if r.Selection.Prepared != "" {
		// The plan is the reviewed one, so these are the files it showed.
		f, e := m.chosenFiles(ctx, db, first, r.Selection.Prepared)
		if e == nil {
			e = f.verified(ctx, m)
		}
		if e != nil {
			return e
		}
		next, chosen, change = f.release(next), f.nextSettings, f.record
		renews = change.Mode != "" && (change.Kept != "" || slices.ContainsFunc(change.View.WordPress.Changes, func(c management.WordPressChange) bool { return c.Kind == wordpress.Core }))
	}
	if w := change.View.WordPress; w != nil {
		if err = m.themesUnused(ctx, r.Domain, w.Changes); err != nil {
			return err
		}
	}
	// Only commands leave no record of their own that proves their place in
	// the update. Every other update is read back from its steps.
	stage := func(name string, run func() error) error { return run() }
	saved, err := db.Commands(first.ID)
	if err != nil {
		return err
	}
	if pushed != nil && !pushed.commands {
		saved = inventory.SavedCommands{} // Left out, and the page says so.
	}
	changes := (r.Selection.Migrate || !saved.Empty()) && !direct
	if changes || renews || direct {
		options := "{}"
		if changes && !saved.Empty() {
			options = inventory.CommandOptions
		}
		c := inventory.PlannedChange{SiteID: first.ID, Kind: "update", Image: next.Image, Options: options, Digest: r.PlanDigest,
			Stages: []inventory.PlannedStage{{Name: "backup"}, {Name: "check"}, {Name: "migrate"}, {Name: "online"}}}
		if direct {
			c.Image, c.Stages = first.Active.Image, []inventory.PlannedStage{{Name: "backup"}, {Name: wordpressStage}}
		} else if renews {
			c.Stages = slices.Insert(c.Stages, 3, inventory.PlannedStage{Name: wordpressStage})
			if !changes {
				c.Stages = slices.Delete(c.Stages, 2, 3)
			}
		}
		if pushed != nil && !r.Selection.Backup {
			c.Stages = c.Stages[1:] // A staging copy has none.
		}
		if err = db.PlanChange(c); err != nil {
			return err
		}
		stage = func(name string, run func() error) error {
			if e := db.AdvanceStage(r.ID, name, "started"); e != nil {
				return e
			}
			if e := run(); e != nil {
				return e
			}
			return db.AdvanceStage(r.ID, name, "done")
		}
	}
	// Another change may have used the gap between two stages.
	unchanged := func(candidate string) error {
		if e := guard.takeTurn(ctx, m.host.data); e != nil {
			if guard.writer == nil {
				e = errors.Join(errLostHost, e)
			}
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
		return pushed.mayGoOn(db)
	}
	if err = pushed.mayGoOn(db); err != nil {
		return err // Stopped since the review.
	}
	if r.Selection.Backup {
		err = stage("backup", func() error {
			_, e := m.trackRequest(db.RequestID(), "manual", r.Domain, func() (Receipt, error) {
				return m.backup(ctx, r.Domain, agent.Version, "", "")
			})
			return e
		})
		if err != nil {
			if !storageError(err) {
				err = errors.Join(agent.Refusal("backup_failed"), err)
			}
			return err
		}
		if err = unchanged(""); err != nil {
			return err
		}
	}
	if direct {
		return m.partsStages(ctx, db, r, first, stage)
	}
	var c site.Candidate
	err = stage("check", func() error {
		return m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) (e error) {
			if s.Type == "static" {
				c, e = m.launchPublic(ctx, db, s, *r.Selection, public.next, r.ExpectedRevision)
				return e
			}
			if next.Tree.Files != "" {
				// Newer checks can have come during the backup, which gives the lock
				// away. From here on it stays until the version is recorded.
				f, e := m.chosenFiles(ctx, db, s, r.Selection.Prepared)
				if e != nil {
					return e
				}
				if f.Set != chosen.Set || f.of(site.Tree{}) != chosen.of(site.Tree{}) {
					return agent.Refusal("stale_plan")
				}
				if f.tree != next.Tree || f.image.Image != next.Image {
					return agent.Refusal("prepared_changed")
				}
				if change.Mode == wordpress.Standard && s.WordPress.Mode == wordpress.Managed {
					if e = m.dropOldParts(db, s); e != nil {
						return e
					}
				}
			}
			c, e = m.launchPrivate(inOneGo(ctx), db, s, next, r.ExpectedRevision, "")
			return e
		})
	})
	if err != nil {
		return err
	}
	defer func() {
		if err != nil && !errors.Is(err, errLostHost) && guard.writer != nil {
			err = m.dropWaiting(db, r.Domain, c.ID, err)
		}
	}()
	if err = unchanged(c.ID); errors.Is(err, errLostHost) {
		return err
	} else if err != nil {
		return errors.Join(m.dropUnmigrated(db, first.ServerID, r.ID, r.Domain), err)
	}
	if changes {
		err = stage("migrate", func() error {
			s, e := db.Site(r.Domain)
			if e != nil {
				return e
			}
			if !saved.Empty() {
				return m.deployCommands(ctx, db, s, saved, r.Selection.Omit, func() error { return unchanged(c.ID) })
			}
			// The password was given for exactly this after the new backup.
			return m.migrateLaravel(ctx, db, s, c, "update-"+r.ID, true)
		})
		if errors.Is(err, errLostHost) {
			return err
		}
		if err != nil {
			return errors.Join(m.dropUnmigrated(db, first.ServerID, r.ID, r.Domain), err)
		}
		if err = unchanged(c.ID); err != nil {
			return err
		}
	}
	if renews {
		err = stage(wordpressStage, func() error {
			s, e := db.Site(r.Domain)
			if e != nil {
				return e
			}
			return m.settleWordPress(ctx, db, s, c, change)
		})
		if err == nil {
			err = unchanged(c.ID)
		}
		if errors.Is(err, errLostHost) {
			return err
		} else if err != nil {
			return errors.Join(m.dropUnmigrated(db, first.ServerID, r.ID, r.Domain), err)
		}
	}
	err = stage("online", func() error { return m.Activate(ctx, r.Domain, c.ID, first.Mode, r.ExpectedRevision) })
	if err != nil || change.Mode == "" {
		return err
	}
	return m.switchedParts(ctx, r.Domain, r.ID, change.View.WordPress.Changes)
}

var laravelMigrate = []string{"php", "artisan", "migrate", "--force"}

// migrationTarget refuses migrations that would follow a connection of the
// developer. They would change a database Keelstead never backed up.
func migrationTarget(db *inventory.Store, s site.Site, names bool) error {
	saved, err := db.Settings(s, s.Config, nil)
	if err == nil && (!supplied(s.Database, names) || s.ConnectionNames(s.Database.Engine, saved) == nil) {
		err = agent.Refusal("migration_target")
	}
	return err
}

// migrateLaravel runs the one fixed command with the migration user, only in
// an image that has it and only in the site's managed database.
func (m SiteManager) migrateLaravel(ctx context.Context, db *inventory.Store, s site.Site, c site.Candidate, name string, reviewed bool) error {
	if err := migrationTarget(db, s, c.Names); err != nil {
		return err
	}
	if code := m.definition(ctx, s, c, laravelMigrate); code != "" {
		return agent.Refusal(code)
	}
	if err := m.confirmTarget(ctx, db, s, c); err != nil {
		return err
	}
	code, err := m.runLocked(ctx, db, s, RunOptions{Migration: true, BackupConfirmed: true, MigrationID: name, HistoryReviewed: reviewed,
		Image: c.Image, Names: c.Names, Args: laravelMigrate, version: &c}, io.Discard)
	if err == nil && code != 0 || errors.Is(err, engine.ErrCommandLimit) {
		err = errors.Join(agent.Refusal("migration_failed"), err)
	}
	if err != nil {
		return err
	}
	// Laravel always leaves its own table.
	empty, err := m.tools.on(s.Database.Engine).Empty(ctx, s.Database)
	if err != nil {
		return errors.Join(agent.Refusal("unavailable"), err)
	}
	if empty {
		return agent.Refusal("migration_failed")
	}
	return nil
}

// reply looks for one line and keeps nothing of what the image printed. The
// usual filter for secrets would hide the answer if a secret is a single digit.
type reply struct {
	want  string
	found bool
}

func (r *reply) Write(p []byte) (int, error) {
	for line := range bytes.Lines(p) {
		r.found = r.found || string(bytes.TrimSpace(line)) == r.want
	}
	return len(p), nil
}

//go:embed target.php
var targetScript string

func targetCommand(token string, d site.Database) []string {
	engine := site.PostgreSQL
	if d.MySQL() {
		engine = site.MySQL
	}
	return []string{"php", "-r", strings.TrimPrefix(targetScript, "<?php"), "--", token, d.Physical(), d.Role(true), engine}
}

// confirmTarget asks the image which database its migrations would use,
// before any of them runs. Tables that are already there prove nothing.
func (m SiteManager) confirmTarget(ctx context.Context, db *inventory.Store, s site.Site, c site.Candidate) error {
	token := uuid.NewString()
	sum := sha256.Sum256([]byte(token))
	out := reply{want: hex.EncodeToString(sum[:])}
	code, err := m.runLocked(ctx, db, s, RunOptions{probe: true, Image: c.Image, Names: c.Names, version: &c,
		Args: targetCommand(token, s.Database)}, &out)
	if errors.Is(err, engine.ErrCommandLimit) {
		return errors.Join(agent.Refusal("migration_target"), err)
	}
	if err != nil {
		return err
	}
	if code != 0 || !out.found {
		return agent.Refusal("migration_target")
	}
	return nil
}

// dropUnmigrated removes the private release of a request whose migration did
// not finish, so that nothing can put it online later. Continuing a setup
// starts it again.
func (m SiteManager) dropUnmigrated(db *inventory.Store, server, request, domain string) error {
	c, err := db.RequestChange(request)
	if err != nil || !c.Open || !stageOpen(c, "migrate") && !stageOpen(c, wordpressStage) {
		return err
	}
	u, err := db.UpdateSteps(request)
	if err != nil {
		return err
	}
	s, err := db.Site(domain)
	if err != nil || !s.Candidate.Open() || s.Candidate.Step != "ready" || c.Kind == "update" && s.Candidate.ID != u.Candidate || c.Kind == "setup" && s.Revision > 0 {
		return err
	}
	return m.discard(context.WithValue(context.Background(), writerKey{}, queuedWriter{db, inventory.Server{ID: server}}), domain, s.Candidate.ID)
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
		if c, e := db.RequestChange(j.ID); e != nil {
			return e
		} else if v, e := db.RequestVersion(j.ID); e != nil {
			return e
		} else if c.ID != "" || v.ID != "" {
			m.resumeStageCommand(db, j.Domain)
		} else if j.Operation == management.WordPressPassword {
			if e = m.endCommand(ctx, db, site.Site{Spec: site.Spec{Domain: j.Domain}}); e != nil {
				return e
			}
		}
		if err = db.SkipRequest(j.ID); err != nil {
			return err
		}
		repair := m.repairSite(db, h, j.Environment)
		if repair == nil {
			repair = m.dropUnmigrated(db, h.ID, j.ID, j.Domain)
		}
		if repair == nil {
			repair = m.dropPush(db, h.ID, j.ID)
		}
		if errors.Is(repair, site.ErrMissing) && j.Operation == "setup" {
			repair = nil // Stopped before its site was registered.
		}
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
	// Caddy itself refuses the repair if a file is still missing. The problem of
	// another site must not hold up this one, and site reconcile names it.
	_ = m.repairCertificates(db)
	reload, _ := m.repairProtection(db)
	if e, err := db.PendingRouteEdit(); err != nil {
		return err
	} else if e.SiteID == id {
		if err = m.repairRouteEdit(ctx, db, h, e, others); err != nil {
			return err
		}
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
	if reload {
		err = m.reloadProtection(ctx)
	}
	err = errors.Join(err, m.reconcileCandidates(db, h, others), m.reconcileMoves(ctx, db, h, others), m.reconcileParts(ctx, db, h, others), m.reconcileProcesses(ctx, db, h, others), m.sweepLeft(ctx, db, h, others), m.sweepPackages(ctx, h))
	// An unfinished archive is only wasted space. The next backup retries.
	_ = m.host.cleanCaptures()
	return err
}

// ManagementUpdate reads the stages of one update from the records they
// leave anyway. State and code are the queue's. It also returns what the
// operator can do next and, to continue, the private release this is about.
func (m SiteManager) ManagementUpdate(ctx context.Context, id string, planned management.Selection, state, code string) ([]management.Stage, string, string, error) {
	var u inventory.UpdateSteps
	var plan inventory.PlannedChange
	waiting, copied := false, false
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		if state == "queued" || state == "waiting" || state == "background" {
			// Nobody chose anything for a push. It will do what is saved.
			runs, backup, e := pushChanges(ctx, db, id)
			if e != nil {
				return e
			}
			planned.Backup, planned.Migrate = planned.Backup || backup, planned.Migrate || runs
		}
		sent, e := db.SentByCI(id)
		if e != nil {
			return e
		}
		copied = sent.Copy
		if plan, e = db.RequestChange(id); e != nil {
			return e
		}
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
	backup, tried, saved := planned.Backup, false, false
	for _, a := range attempts {
		if a.RequestID == id {
			backup, tried, saved = true, true, a.State == "complete"
		}
	}
	tested := u.Step == "ready" || u.Step == "discarded" || u.Switched
	stages := []management.Stage{{ID: "backup"}, {ID: "download"}, {ID: "test"}, {ID: "switch"}}
	reached := []bool{saved, u.Pulled, tested, u.Switched}
	has := func(name string) bool {
		return slices.ContainsFunc(plan.Stages, func(v inventory.PlannedStage) bool { return v.Name == name })
	}
	if has(wordpressStage) && !has("check") {
		stages, reached = []management.Stage{{ID: "backup"}, {ID: wordpressStage}}, []bool{saved, !stageOpen(plan, wordpressStage)}
		stageStates(stages, reached, state, code)
		return stages, "", "", nil
	}
	migrated := plan.ID != "" && !stageOpen(plan, "migrate")
	if has(wordpressStage) {
		stages = slices.Insert(stages, 3, management.Stage{ID: wordpressStage})
		reached = slices.Insert(reached, 3, !stageOpen(plan, wordpressStage))
	}
	if planned.Migrate || has("migrate") {
		stages = slices.Insert(stages, 3, management.Stage{ID: "migrate"})
		reached = slices.Insert(reached, 3, migrated)
	}
	if !backup {
		stages[0].State = "skipped"
	}
	if u.Candidate == "" && !tried && beforeStages(state, code) {
		for i := range stages {
			stages[i].State = "skipped"
		}
	}
	stageStates(stages, reached, state, code)
	if copied {
		stages = stages[1:] // Nobody makes a backup of a staging copy.
	}
	if state == agent.Failed || state == agent.Cancelled {
		if waiting {
			return stages, "continue", u.Candidate, nil
		}
		if !tested || plan.ID != "" && !migrated {
			return stages, "deploy", "", nil
		}
	}
	return stages, "", "", nil
}

// beforeStages reports a refusal that comes from the check of the reviewed plan.
// If no stage has left a record by then, none of them failed.
func beforeStages(state, code string) bool {
	return state == agent.Failed && slices.Contains([]string{"stale_plan", "prepared_changed", "candidate_pending", "removal_pending", "site_stopped"}, code)
}

// stageStates completes the stages of a joined request from what it reached
// and the state of its job. A stage that already has a state keeps it.
func stageStates(stages []management.Stage, reached []bool, state, code string) {
	open := false
	for i, done := range reached {
		s := &stages[i]
		switch {
		case s.State != "":
		case done:
			s.State = "done"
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
}
