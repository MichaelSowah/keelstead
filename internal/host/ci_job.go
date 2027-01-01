// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// A push of CI goes online as a job of the agent, like Deploy update of the
// dashboard. CI names only the site, its key and what it sent. The job makes the
// review itself when it starts: nobody looked at it, so whatever needs a person
// refuses before anything changes.
//
// The ID of the job is that of the row in ci_files, which has what became of it.

// push is a job of CI while it runs.
type push struct {
	grant Grant
	// commands is the switch of the site, read when the job started. Without it
	// the commands that can change data are left out.
	commands bool
	// slot says that the job took the place of a backup before the lock.
	slot bool
	// command is the text of the command that a refusal is about.
	command string
}

type pushKey struct{}

func pushOf(ctx context.Context) *push {
	p, _ := ctx.Value(pushKey{}).(*push)
	return p
}

// pushLooked is only for tests: it is called between the look and the lock.
var pushLooked = func(context.Context) {}

var errNoSlot = errors.New("a backup needs its place first")

// BindPush makes the request of a job from what CI sent. It only looks it up: the
// job asks everything itself when it starts.
func (m SiteManager) BindPush(ctx context.Context, id string, in agent.CIDeployment) (r agent.Request, b agent.Binding, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		v, s, e := pushedTo(ctx, db, id, in)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return agent.Refusal("not_found")
		}
		if s.Revision != v.Expected {
			return agent.Refusal("stale_plan")
		}
		r = agent.Request{ID: id, Operation: "update", Domain: s.Domain, ExpectedRevision: v.Expected, CI: &in}
		b = agent.Binding{Server: h.ID, Environment: s.ID, Config: s.Config}
		b.Inventory, e = db.InventoryID()
		return e
	})
	return r, b, err
}

// pushedTo finds the row and the site of a job. Whoever sent it can have given it
// up, and then nothing may happen any more.
func pushedTo(ctx context.Context, db *inventory.Store, id string, in agent.CIDeployment) (v inventory.CIFiles, s site.Site, err error) {
	const missing = agent.Refusal("not_found")
	if v, err = db.SentByCI(id); err != nil {
		return v, s, err
	}
	if v.State != inventory.CIFilesRunning || v.SiteID != in.Site || v.Fingerprint != in.Key || v.Image != in.Image {
		return v, s, missing
	}
	if s, err = db.ActiveEnvironment(ctx, in.Site); errors.Is(err, site.ErrMissing) {
		err = errors.Join(missing, err)
	}
	return v, s, err
}

// isCopy reports a staging copy, the only kind of site whose commands CI may run
// without a backup. Every other kind, also a new one, has the rule of production.
func isCopy(s site.Site) bool { return s.EnvironmentName == "staging" }

// siteChanges reports that a push would run commands that can change data now, and
// that it makes a backup before them. Only a staging copy goes without one.
func siteChanges(ctx context.Context, db *inventory.Store, id string) (runs, backup bool, err error) {
	s, err := db.ActiveEnvironment(ctx, id)
	if err != nil {
		return false, false, err
	}
	on, err := db.CICommands(s.ID)
	if err != nil || !on {
		return false, false, err
	}
	set, err := db.Commands(s.ID)
	runs = err == nil && !set.Empty()
	return runs, runs && !isCopy(s), err
}

// pushChanges is the same for a request, and false for every other one.
func pushChanges(ctx context.Context, db *inventory.Store, id string) (runs, backup bool, err error) {
	v, err := db.SentByCI(id)
	if err != nil || v.ID == "" {
		return false, false, err
	}
	return siteChanges(ctx, db, v.SiteID)
}

// withoutBackup reports that a push ran commands of a staging copy, or will.
func withoutBackup(ctx context.Context, db *inventory.Store, s site.Site, v inventory.CIFiles) (bool, error) {
	if !isCopy(s) || v.ID == "" {
		return false, nil
	}
	c, err := db.RequestChange(v.ID)
	if err != nil || c.ID != "" || v.State != inventory.CIFilesRunning {
		return c.ID != "", err
	}
	runs, _, err := siteChanges(ctx, db, s.ID)
	return runs, err
}

// lookPush asks before the lock if the job needs the place of a backup.
func (m SiteManager) lookPush(ctx context.Context, in agent.CIDeployment) *push {
	p := &push{slot: true}
	_ = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		_, backup, err := siteChanges(ctx, db, in.Site)
		if err == nil {
			p.slot = backup
		}
		return err
	})
	pushLooked(ctx)
	return p
}

// reviewPush makes the request of a push complete, or refuses it. The caller holds
// the lock of the server and has compared the revision.
func (m SiteManager) reviewPush(ctx context.Context, db *inventory.Store, b agent.Binding, r *agent.Request, p *push) error {
	v, s, err := pushedTo(ctx, db, r.ID, *r.CI)
	if err != nil {
		return err
	}
	k, err := db.CIKey(s.ID, v.Fingerprint)
	if err != nil {
		return errors.Join(inventory.CIStoppedKey, err)
	}
	p.grant = Grant{Domain: s.Domain, SiteID: s.ID, Mode: s.Mode, Actor: v.Fingerprint, Listed: !k.Old}
	if err = p.grant.allowed(db); err != nil {
		return err
	}
	if v.Image == "" {
		err = takesFrom(db, s, "ci")
	} else if onlyFiles(s) {
		err = CIWrongKind
	}
	if err != nil {
		return err
	}
	if registrationReady(db) != nil || !s.Direct() && m.requireServices() != nil {
		return agent.Refusal("unavailable")
	}
	if doubt, err := db.MigrationDoubt(s.ID); err != nil {
		return err
	} else if doubt {
		return agent.Refusal("migration_doubt")
	}
	if p.commands, err = db.CICommands(s.ID); err != nil {
		return err
	}
	set, err := db.Commands(s.ID)
	if err != nil {
		return err
	}
	list, err := set.List()
	if err != nil {
		return err
	}
	in := management.Selection{Prepared: r.CI.Files, Pushed: true}
	if s.Type == "static" {
		// CI sends the finished site itself, see findPublic. It answers as before.
		top, spa := ".", s.SinglePage(s.Active)
		in.Folder, in.SPA = &top, &spa
	}
	if v.Image != "" {
		repository, digest, _ := strings.Cut(v.Image, "@")
		if repository != s.Repository {
			return agent.Refusal("invalid")
		}
		in.Digest = digest
	}
	runs, copied := p.commands && len(list) > 0, isCopy(s)
	if in.Backup = runs && !copied; !p.commands {
		for _, c := range list {
			in.Omit = append(in.Omit, c.Number)
		}
	}
	if in.Backup && !p.slot {
		return errNoSlot
	}
	if runs && copied {
		// Asked again in the write that starts each command.
		if err = errors.Join(wholeDatabases(s), db.CopyReady(s.ID)); err != nil {
			return err
		}
	}
	// It also refuses a stopped site, a version that waits and commands that nobody
	// approved.
	plan, err := m.deploymentPlan(ctx, db, s, b, "update", in)
	if err != nil {
		return err
	}
	if plan.Publish || len(plan.Missing) > 0 || plan.MissingKey || plan.MissingAdmin || management.Refused(plan) != "" {
		return agent.Refusal("invalid")
	}
	if i := slices.IndexFunc(plan.Commands, func(c management.PlannedCommand) bool { return c.Finished && c.Include }); i >= 0 {
		// The switch must not count as the second press of the dashboard.
		p.command = plan.Commands[i].Text
		return agent.Refusal("commands_finished")
	}
	r.Selection, r.PlanDigest = &in, plan.Plan
	return nil
}

// pushRefusal keeps every code, because nobody but CI and the dashboard reads it.
func pushRefusal(err error) agent.Result {
	if errors.Is(err, errNoSlot) {
		return agent.Result{State: "waiting"}
	}
	return agent.Result{State: agent.Failed, Info: pushCode(err)}
}

func pushCode(err error) string {
	var reason CIReason
	var code agent.Refusal
	var known inventory.CIRefusal
	var route *management.RoutingError
	switch {
	case errors.Is(err, inventory.CIStoppedKey):
		return string(CIStopped)
	case errors.As(err, &reason):
		return string(reason)
	case errors.As(err, &code):
		return string(code)
	case errors.As(err, &known):
		return string(known)
	case errors.As(err, &route):
		return route.Code
	case storageError(err):
		return "storage"
	}
	return "unavailable"
}

// mayGoOn asks the key again between two steps of a push.
func (p *push) mayGoOn(db *inventory.Store) error {
	if p == nil {
		return nil
	}
	return keyError(p.grant.allowed(db))
}

// keyError gives the refusal of the inventory a code for the job.
func keyError(err error) error {
	for _, code := range []inventory.CIRefusal{inventory.CIStoppedKey, inventory.CISwitchedOff, inventory.CIBackupMissing, inventory.CICopyNotReady, inventory.CINoRecord} {
		if errors.Is(err, code) {
			return errors.Join(agent.Refusal(code), err)
		}
	}
	return err
}

// dropPush removes the private version of a push that did not go online, so that
// the next one can come. One whose commands all finished stays for its owner,
// unless its key was stopped.
func (m SiteManager) dropPush(db *inventory.Store, server, request string) error {
	v, err := db.SentByCI(request)
	if err != nil || v.ID == "" {
		return err
	}
	u, err := db.UpdateSteps(request)
	if err != nil || u.Candidate == "" || u.Switched {
		return err
	}
	s, err := db.ActiveEnvironment(context.Background(), v.SiteID)
	if err != nil || s.Candidate.ID != u.Candidate || s.Candidate.Step != "ready" {
		return err
	}
	// Without the way back, the repair needs this version.
	if p, err := db.PendingRoute(); err != nil || p.ID != "" {
		return err
	}
	k, err := db.CIKey(v.SiteID, v.Fingerprint)
	if err != nil && !errors.Is(err, inventory.CIKeyMissing) {
		return err
	}
	if err == nil && k.State == inventory.KeyActive {
		ran, err := db.RequestVersion(request)
		if err != nil {
			return err
		}
		done := func(c inventory.CommandStep) bool { return c.State == inventory.StepOK }
		if len(ran.Steps) > 0 && !slices.ContainsFunc(ran.Steps, func(c inventory.CommandStep) bool { return !done(c) }) {
			return nil
		}
	}
	return m.discard(context.WithValue(context.Background(), writerKey{}, queuedWriter{db, inventory.Server{ID: server}}), s.Domain, s.Candidate.ID)
}

var ciExact = regexp.MustCompile(`^[a-z0-9_]{1,48}$`)

// pushEnd says what became of a push. It reads the records that it left, not only
// the answer of its job, so that the reason is always true about the data. Command
// is the text for a refusal that has no record.
func pushEnd(db *inventory.Store, id string, out agent.Result, command string, killed bool) (end inventory.CIEnd, err error) {
	rev, err := db.RequestRevision(id)
	if err != nil {
		return end, err
	}
	u, err := db.UpdateSteps(id)
	if err != nil {
		return end, err
	}
	if rev > 0 || out.State == agent.Success || out.State == agent.Switched {
		return inventory.CIEnd{Job: u.Candidate}, nil
	}
	code := out.Info
	switch {
	case out.State == agent.Cancelled && code == rolledBackInfo:
		code = "rolled_back"
	case code == agent.BackupStorageFailure:
		code = "storage"
	case out.State == agent.Review:
		code = "needs_review"
	case code == errStaleBinding.Error():
		code = "stale_plan"
	case !ciExact.MatchString(code):
		code = ""
	}
	end.Code = code
	v, err := db.RequestVersion(id)
	if err != nil {
		return end, err
	}
	ran := false
	for _, c := range v.Steps {
		if c.State == inventory.StepOK {
			ran = true
			continue
		}
		if c.State == inventory.StepPlanned || c.State == inventory.StepSkipped {
			continue
		}
		set, err := db.CommandSet(v.SiteID, v.Set)
		if err != nil {
			return end, err
		}
		list, err := set.List()
		if err != nil {
			return end, err
		}
		if i := slices.IndexFunc(list, func(n site.NumberedCommand) bool { return n.Number == c.Number }); i >= 0 {
			end.Command = list[i].Text
		}
		if end.Code = inventory.StepCode(c.State); end.Code == "" {
			end.Code = inventory.StepCode(inventory.StepUnknown) // Nobody saw its end.
		}
		end.Reason = string(CICommandFailed)
		if c.State == inventory.StepMissing && !ran {
			end.Reason = string(CIStartFailed)
		}
		return end, nil
	}
	if ran {
		end.Reason = string(CINotSwitched)
		return end, nil
	}
	runs, err := db.RequestFileRuns(id)
	if err != nil {
		return end, err
	}
	for _, r := range runs {
		if bad := inventory.StepCode(r.State); bad != "" {
			return inventory.CIEnd{Reason: string(pushReason(code, killed, true)), Code: bad, Command: r.Command}, nil
		}
	}
	end.Command = command
	end.Reason = string(pushReason(code, killed, u.Candidate != ""))
	return end, nil
}

// pushReason is for a push that ran no command that can change data.
func pushReason(code string, killed, made bool) CIReason {
	switch code {
	case string(CIStopped):
		return CIStopped
	case string(CIOldRevision), string(inventory.CISwitchedOff), "stale_plan", "prepared_changed", "rolled_back":
		return CIOldRevision
	case "storage", "disk_full":
		return CIDiskFull
	case string(CIBackupFailed):
		return CIBackupFailed
	case "job_running", "change_pending", "busy":
		return CIBusy
	case "wrong_kind", string(site.FilesImage), string(site.FilesType):
		return CIWrongKind
	case "image_pull_failed", "capacity", "network_capacity":
		return CIStartFailed
	case "interrupted":
		return CIInterrupted
	case "needs_review", string(inventory.CIBackupMissing), string(inventory.CICopyNotReady):
		return CINeedsOperator
	}
	switch {
	case killed:
		return CIInterrupted
	case made:
		return CIStartFailed
	}
	return CINeedsOperator
}

// endPush records it for status and the dashboard. If that fails, status derives
// it from the same records.
func (m SiteManager) endPush(id string, out agent.Result, command string, killed bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var v inventory.CIFiles
	if err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (err error) {
		v, err = db.SentByCI(id)
		return err
	}); err != nil || v.State != inventory.CIFilesRunning {
		return
	}
	_ = m.atOnce(ctx, func(db *inventory.Store) error {
		end, err := pushEnd(db, id, out, command, killed)
		if err != nil {
			return err
		}
		return db.EndCIFiles(id, end)
	})
}

// pushView is what the dashboard shows of it, or nil for nothing.
func pushView(ctx context.Context, db *inventory.Store, s site.Site, v inventory.CIFiles) (*management.CIPush, error) {
	bare, err := withoutBackup(ctx, db, s, v)
	if err != nil || v.ID == "" {
		return nil, err
	}
	// Only a word for the page. What a key may do is never decided here.
	key, err := db.CIKey(v.SiteID, v.Fingerprint)
	if err != nil && !errors.Is(err, inventory.CIKeyMissing) {
		return nil, err
	}
	out := &management.CIPush{EnvironmentID: v.SiteID, Domain: s.Domain, KeyName: key.Name, Commit: v.Revision, Image: v.Image, State: v.State,
		Reason: v.Reason, Message: ciMessage(v.Reason, v.Code), Code: v.Code, Command: v.Command, SentAt: utc(v.Created)}
	if v.Handed {
		out.JobID = v.ID
	}
	if bare {
		out.NoBackup = management.CINoBackup
	}
	return out, nil
}

// ManagementPush reads it for the job of a push.
func (m SiteManager) ManagementPush(ctx context.Context, id string) (out *management.CIPush, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		v, err := db.SentByCI(id)
		if err != nil || v.ID == "" {
			return err
		}
		s, err := db.ActiveEnvironment(ctx, v.SiteID)
		if err == nil {
			out, err = pushView(ctx, db, s, v)
		}
		return err
	})
	return out, err
}
