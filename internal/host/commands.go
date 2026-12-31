// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// deployUse marks the containers of migrations and deploy commands.
const deployUse = "deploy"

// errLostHost ends a request that gave the host to a rollback and could not
// take it back. It must not write any more.
var errLostHost = errors.New("lost the host between two commands")

const (
	errNeeds32    = agent.Refusal("needs_32")
	errUnapproved = agent.Refusal("commands_unapproved")
	errUntested   = agent.Refusal("migration_untested")
	errNoBackup   = agent.Refusal("migration_needs_deployment")
	errMigrates   = agent.Refusal("migration_target")
)

// olderInventory is errNeeds32 with what to do for whoever reads it in the
// terminal. The dashboard gets the code.
type olderInventory struct{ step string }

func (e olderInventory) Error() string { return "run " + e.step + " first" }
func (olderInventory) Unwrap() error   { return errNeeds32 }

func needs32(db *inventory.Store) error {
	step, err := db.NextStep()
	if err != nil {
		return err
	}
	return olderInventory{step}
}

// versionRun runs the saved commands of one version, each of them once. The
// inventory decides what may start: a command that has a record of its start is
// never started again, whatever happened to it.
type versionRun struct {
	m  SiteManager
	db *inventory.Store
	// Candidate is the version, whose image and settings the commands get.
	site site.Site
	// running has a web container with that image. It is the version itself,
	// or for a promotion the staging site.
	running  site.Site
	version  string
	commands []site.NumberedCommand
	// turn lets a waiting rollback go first, between two commands.
	turn func() error
}

// planVersion records every command of a version before the first one starts.
// The caller has reviewed the set and what is left out of it.
func (m SiteManager) planVersion(db *inventory.Store, s, running site.Site, candidate string, set inventory.SavedCommands, omit []int, turn func() error) (versionRun, error) {
	x := versionRun{m: m, db: db, site: s, running: running, turn: turn}
	list, err := set.List()
	if err != nil {
		return x, err
	}
	if x.version, err = db.NewVersion(s, candidate, set, omit); err != nil {
		if errors.Is(err, inventory.ErrCommandsChanged) {
			err = errors.Join(agent.Refusal("stale_plan"), err)
		}
		return x, err
	}
	for _, c := range list {
		if !slices.Contains(omit, c.Number) {
			x.commands = append(x.commands, c)
		}
	}
	return x, nil
}

// reviewCommands adds the saved commands to the review of a deployment, and
// refuses what could not run. It returns the set, which is empty if there is
// nothing to run or to leave out. Next is the version that they would run in,
// and stage the copy that a promotion takes it from.
func reviewCommands(db *inventory.Store, s site.Site, next site.Candidate, stage string, p *management.DeploymentPlan, omit []int) (inventory.SavedCommands, error) {
	set, err := db.Commands(s.ID)
	if err != nil {
		return set, err
	}
	list, err := set.List()
	if err != nil {
		return set, err
	}
	for i, n := range omit {
		if slices.Contains(omit[:i], n) || !slices.ContainsFunc(list, func(c site.NumberedCommand) bool { return c.Number == n }) {
			return set, agent.Refusal("stale_plan")
		}
	}
	if set.Empty() {
		return set, nil
	}
	if runs := listCommands(p, set, list, omit); runs && !set.Approved {
		return set, errUnapproved
	}
	finished, err := db.FinishedCommands(s, next, stage, list)
	if err != nil {
		return set, err
	}
	for i := range p.Commands {
		c := &p.Commands[i]
		c.Finished = !c.File && slices.Contains(finished, c.Position)
	}
	if !migrates(*p) {
		return set, nil
	}
	if err = commandTarget(db, s); err != nil {
		return set, err
	}
	p.Database, p.NoUndo, p.BackupRequired = s.Database.Name, s.Database.MySQL(), true
	p.RetryMigration, err = db.MigrationDoubt(s.ID)
	return set, err
}

// commandsChanged reports saved commands that the active version did not run.
func commandsChanged(db *inventory.Store, s site.Site) (bool, error) {
	set, err := db.Commands(s.ID)
	if err != nil || set.Empty() {
		return false, err
	}
	used, err := db.VersionSet(s.Active.ID)
	return used != set.Number, err
}

// listCommands shows a set in a review and reports whether any of it runs.
func listCommands(p *management.DeploymentPlan, set inventory.SavedCommands, list []site.NumberedCommand, omit []int) (runs bool) {
	p.Set, p.Approved = set.Number, set.Approved
	for _, c := range list {
		include := !slices.Contains(omit, c.Number)
		runs = runs || include
		p.Commands = append(p.Commands, management.PlannedCommand{Position: c.Number, Migration: isMigration(c), Text: c.Text, Words: c.Words, Limit: c.Limit, Include: include})
	}
	return
}

func migrates(p management.DeploymentPlan) bool {
	return slices.ContainsFunc(p.Commands, func(c management.PlannedCommand) bool { return c.Migration && c.Include })
}

func isMigration(c site.NumberedCommand) bool { return c.Number == 0 }
func isDeploy(c site.NumberedCommand) bool    { return c.Number > 0 }

// all checks and runs everything. Whatever did not start by then never will.
func (x versionRun) all(ctx context.Context) error {
	err := x.check(ctx)
	if err == nil {
		err = x.run(ctx, func(site.NumberedCommand) bool { return true })
	}
	if errors.Is(err, errLostHost) {
		return err // Another program may write now. The recovery skips the rest.
	}
	return errors.Join(err, x.db.SkipRest(x.version))
}

// check looks for every program and for the database of the migration before
// the first command starts, so that a refusal has changed nothing.
func (x versionRun) check(ctx context.Context) error {
	d, runner, err := x.m.runner()
	if err != nil {
		return err
	}
	defer d.Close()
	probe := x.running
	probe.Active = probe.Candidate
	for _, c := range x.commands {
		look, cancel := context.WithTimeout(ctx, 10*time.Second)
		code := runner.CheckProgram(look, probe, c.Words)
		cancel()
		// What cannot be verified is not missing. Then its start decides.
		if code == inventory.StepMissing {
			return errors.Join(agent.Refusal(code), x.db.MissingStep(x.version, c.Number))
		}
	}
	if len(x.commands) == 0 || !isMigration(x.commands[0]) {
		return nil
	}
	if err = commandTarget(x.db, x.site); err != nil {
		return err
	}
	if !artisan(x.commands[0].Words) {
		return nil
	}
	if code := x.m.definition(ctx, probe, probe.Candidate, laravelMigrate); code != "" {
		return agent.Refusal(code)
	}
	return x.m.confirmTarget(ctx, x.db, x.site, x.site.Candidate)
}

// artisan reports a command of Laravel, whose database we can ask for.
func artisan(words []string) bool {
	return path.Base(words[0]) == "artisan" || len(words) > 1 && path.Base(words[0]) == "php" && path.Base(words[1]) == "artisan"
}

// commandTarget refuses a migration that would follow a connection of the
// developer. It would change a database that Keelstead never backed up.
func commandTarget(db *inventory.Store, s site.Site) error {
	if s.Database.State != "complete" || s.Config < s.Database.Config {
		return errMigrates
	}
	saved, err := db.Settings(s, s.Config, nil)
	if err != nil {
		return err
	}
	// Any type of site can read these names, if somebody set them.
	names := site.Spec{Type: "php"}
	if names.ConnectionNames(s.Database.Engine, saved) == nil {
		return errMigrates
	}
	return nil
}

// run starts the wanted commands in their order and stops at the first one
// that does not end well.
func (x versionRun) run(ctx context.Context, want func(site.NumberedCommand) bool) error {
	// An agent that stops leaves the command running. Nothing else may end it
	// but its own limit, and above all not the request of an activation or a
	// promotion, which can be cancelled. See TestActivationSurvivesCancel.
	ctx = context.WithoutCancel(ctx)
	d, runner, err := x.m.runner()
	if err != nil {
		return err
	}
	defer d.Close()
	first := true
	for _, c := range x.commands {
		if !want(c) {
			continue
		}
		if !first && x.turn != nil {
			if err = x.turn(); err != nil {
				return err
			}
		}
		first = false
		if err = x.step(ctx, runner, c); err != nil {
			return err
		}
	}
	return nil
}

func deployRun(job string, c site.NumberedCommand) engine.CommandRun {
	return engine.CommandRun{ID: job, Use: deployUse, Args: c.Words, Network: !isMigration(c), Limit: c.Duration()}
}

func (x versionRun) step(ctx context.Context, d commandRunner, c site.NumberedCommand) error {
	// Only a migration gets the owner of the tables, and it has no network.
	env, err := x.m.commandEnvironment(x.db, x.site, x.site.Candidate, isMigration(c))
	if err != nil {
		return err
	}
	if err = x.db.OwnFolders(x.site); err != nil {
		return err
	}
	job, err := x.db.BeginStep(x.version, c.Number)
	if err != nil {
		return err
	}
	run := deployRun(job, c)
	start := d.StartCommand(ctx, x.site, env, run)
	if errors.Is(start, engine.ErrProgramMissing) {
		return errors.Join(agent.Refusal(inventory.StepMissing), x.db.FinishStep(job, inventory.StepMissing, -1))
	}
	// Docker's answer to the start may be lost. The container knows. Without
	// an answer the record stays open, because nobody knows.
	r, err := d.WaitCommand(ctx, x.site, run)
	if err != nil {
		return fmt.Errorf("command %d has no known end: %w", c.Number, errors.Join(err, start))
	}
	state := inventory.StepOK
	switch {
	case r.State == engine.CommandMissing && start == nil:
		state = inventory.StepUnknown // It started, and somebody removed it.
	case r.State != engine.CommandDone:
		state = inventory.StepFailed // It has not started.
	case r.TimedOut:
		state = inventory.StepTimedOut
	case r.Code != 0 || isMigration(c) && x.elsewhere(ctx, c):
		state = inventory.StepFailed
	}
	if err = x.m.endStep(ctx, x.db, d, x.site, run, r, state, &env.Mask); err != nil {
		return err
	}
	if state != inventory.StepOK {
		return errors.Join(agent.Refusal(inventory.StepCode(state)), start)
	}
	return nil
}

// elsewhere reports a migration of Laravel that left our database empty. It
// always makes a table of its own, so it used another connection.
func (x versionRun) elsewhere(ctx context.Context, c site.NumberedCommand) bool {
	if !artisan(c.Words) || !slices.Contains(c.Words, "migrate") {
		return false
	}
	empty, err := x.m.tools.on(x.site.Database.Engine).Empty(ctx, x.site.Database)
	return err == nil && empty
}

// endStep keeps the output, records the end and only then removes the
// container. A kill before the record finds everything in the container again,
// and a container that is left after it has no open record and is swept. The
// output is dropped when nobody can say which secrets to hide.
func (m SiteManager) endStep(ctx context.Context, db *inventory.Store, d commandRunner, s site.Site, run engine.CommandRun, r engine.CommandResult, state string, secrets *[]string) error {
	// Losing the text of a command must not change what is recorded about it.
	if secrets != nil {
		if text, cut, err := d.CommandOutput(ctx, s, run, *secrets); err == nil && text != "" {
			_ = m.host.withActivity(func(a *activity.Store) error {
				return a.SaveOutput(run.ID, s.ID, activity.Output{Body: []byte(text), Cut: cut}, time.Now())
			})
		}
	}
	if err := db.FinishStep(run.ID, state, r.Status()); err != nil {
		return err
	}
	clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_ = d.RemoveCommand(clean, s, run)
	return nil
}

func (m SiteManager) runner() (candidateEngine, commandRunner, error) {
	d, err := m.connect()
	if err != nil {
		return nil, nil, err
	}
	r, ok := d.(commandRunner)
	if !ok {
		d.Close()
		return nil, nil, errors.New("Docker cannot run commands")
	}
	return d, r, nil
}

// turn returns what happens between two commands: a rollback that waits goes
// first, and nothing about the site may change meanwhile.
func (m SiteManager) turn(ctx context.Context, db *inventory.Store, s site.Site) func() error {
	owner, ok := ctx.Value(captureKey{}).(*captureOwner)
	if !ok || owner.guard == nil {
		return nil
	}
	return func() error {
		err := owner.guard.takeTurn(ctx, m.host.data)
		if owner.guard.writer == nil {
			return errors.Join(errLostHost, err)
		}
		if err != nil {
			return err
		}
		now, err := db.Site(s.Domain)
		if err == nil && !now.Equal(s) {
			err = agent.Refusal("stale_plan")
		}
		return err
	}
}

// deployCommands runs the commands of the private version that waits on a site
// and checks its health once more. The caller takes the version away if this
// fails, and switches to it at once if it does not.
func (m SiteManager) deployCommands(ctx context.Context, db *inventory.Store, s site.Site, set inventory.SavedCommands, omit []int, turn func() error) error {
	if !set.Approved {
		return nil // The review allowed this because every command is left out.
	}
	if err := m.pauseCron(ctx, db, s); err != nil {
		return err
	}
	x, err := m.planVersion(db, s, s, s.Candidate.ID, set, omit, turn)
	if err != nil {
		return err
	}
	if err = x.all(ctx); err != nil {
		return err
	}
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	// A cancelled request must not throw away a version whose commands all
	// ended well.
	if err = checkReady(context.WithoutCancel(ctx), d, s); err != nil {
		return notReady(db, s, err)
	}
	return nil
}

// newVersion reports a private release whose commands belong to its switch. One
// that already ran them does not, nor one that only changes the root folder, the
// port or the health path of the version that is online.
func newVersion(db *inventory.Store, s site.Site) (bool, error) {
	c := s.Candidate
	if !s.Container() || !c.Open() {
		return false, nil
	}
	_, known, err := db.VersionDone(c.ID)
	return !known && !movedOnly(s, c), err
}

func movedOnly(s site.Site, c site.Candidate) bool {
	return s.Revision > 0 && c.SameCode(s.Active) && (c.Folder != s.Active.Folder || s.Moves(c.Serving))
}

// reviewActivation adds the commands that run before a private release goes
// online. A migration of production needs a backup, and a site with a private
// release cannot have one, so it only runs with a deployment. Staging works on
// copies and needs no backup.
func reviewActivation(db *inventory.Store, s site.Site, p *management.DeploymentPlan, in management.Selection, stage bool) error {
	runs, err := newVersion(db, s)
	if err != nil {
		return err
	}
	if runs {
		if _, err = reviewCommands(db, s, s.Candidate, "", p, in.Omit); err != nil {
			return err
		}
		// A first migration of a copy asks for nothing. RetryMigration tells the
		// two apart, here and in the review of an update.
		p.Migrate = p.RetryMigration
	}
	if p.Set == 0 && len(in.Omit) > 0 {
		return agent.Refusal("stale_plan")
	}
	if p.BackupRequired && !stage {
		return errNoBackup
	}
	p.BackupRequired = false
	return nil
}

// activateVersion puts a private release online. A new version runs its
// commands first, and is removed if one of them began and they do not all end
// well.
func (m SiteManager) activateVersion(ctx context.Context, db *inventory.Store, r agent.Request) error {
	s, err := db.Site(r.Domain)
	if err != nil {
		return err
	}
	runs, err := newVersion(db, s)
	if err != nil {
		return err
	}
	set, err := db.Commands(s.ID)
	if err != nil {
		return err
	}
	if runs && !set.Empty() {
		if err = m.deployCommands(ctx, db, s, set, r.Selection.Omit, nil); err != nil {
			// A cron job that still runs, or Docker that is away, says nothing
			// about the release. Without an answer it stays too: site reconcile
			// removes it if a command began.
			if kept, e := db.ForgetVersion(s.Candidate.ID); kept || e != nil {
				return errors.Join(err, e)
			}
			return errors.Join(m.discard(context.WithoutCancel(ctx), r.Domain, s.Candidate.ID), err)
		}
	}
	return m.Activate(ctx, r.Domain, r.Selection.Candidate, r.Selection.Visibility, r.ExpectedRevision)
}

// reviewPromotion returns the commands of production that a promotion runs.
// The same migration must have ended well in staging, with this exact code.
func reviewPromotion(db *inventory.Store, prod, stage site.Site, target site.Candidate) (management.CommandReview, error) {
	var p management.DeploymentPlan
	if !prod.Container() || target.SameCode(prod.Active) {
		return p.CommandReview, nil // Only another root folder, port or health path.
	}
	set, err := reviewCommands(db, prod, target, stage.ID, &p, nil)
	if err != nil {
		if errors.Is(err, errUnapproved) {
			err = errors.Join(err, errors.New("confirm the saved commands of production with your password first"))
		}
		return management.CommandReview{}, err
	}
	if migrates(p) {
		tested, err := db.Tested(stage.ID, target, *set.Migration)
		if err != nil {
			return management.CommandReview{}, err
		}
		if !tested {
			return management.CommandReview{}, errors.Join(errUntested, errors.New("deploy this version in staging with the same migration command first"))
		}
	}
	return p.CommandReview, nil
}

// promoteMigration plans the commands of a promotion after its safety backup
// and runs the migration, while the old version still serves. It returns nil
// if there are none.
func (m SiteManager) promoteMigration(ctx context.Context, db *inventory.Store, p PromotionPlan, d candidateEngine) (*versionRun, error) {
	if p.Commands.Set == 0 {
		return nil, nil
	}
	prod, stage := p.Production, p.Stage
	set, err := db.Commands(prod.ID)
	if err != nil {
		return nil, err
	}
	pull, cancel := context.WithTimeout(ctx, 15*time.Minute+p.Target.Tree.CommandTime())
	defer cancel()
	image, err := d.Pull(withLogins(engine.Keeping(pull, prod, p.Target), db, nil), p.Target.Image)
	if err != nil {
		return nil, err
	}
	// Its release does not exist yet. The web container of staging has the
	// same image, and tells which programs are in it.
	prod.Candidate = site.Candidate{Image: p.Target.Image, ImageID: image, Folder: p.Target.Folder, Config: prod.Config, Names: prod.Active.Names, Serving: prod.Serve(p.Target.Serving), Tree: p.Target.Tree.Choice()}
	done, err := m.openCommands(pull, db, d, &prod)
	defer done()
	if err != nil {
		return nil, folderRefusal(err)
	}
	stage.Candidate = stage.Active
	x, err := m.planVersion(db, prod, stage, "", set, nil, nil)
	if err == nil {
		if err = x.check(ctx); err == nil {
			err = x.run(ctx, isMigration)
		}
	}
	if err != nil {
		return nil, errors.Join(err, db.SkipRest(x.version))
	}
	return &x, nil
}

// promoted runs the deploy commands in the healthy release of a promotion. If
// one does not end well the release is removed, and what ran before it stays.
func (x *versionRun) promoted(ctx context.Context, d candidateEngine, s site.Site) error {
	x.site = s
	err := x.db.BindVersion(s, x.version, s.Candidate.ID)
	if err == nil {
		err = x.run(ctx, isDeploy)
	}
	if err == nil {
		if err = checkReady(context.WithoutCancel(ctx), d, s); err == nil {
			return nil
		}
		err = notReady(x.db, s, err)
	}
	return errors.Join(err, x.db.SkipRest(x.version), x.m.removeCandidate(x.db, d, s, "discarded"))
}

var errStillRuns = errors.New("a command of a deployment still runs; Keelstead waits for it")

// settleStep records the end of a command that outlived its agent. It starts
// nothing: the commands after it are skipped. With wait it stays until the
// command has ended or reached its limit. A context that is cancelled leaves
// the command and its open record as they are.
func (m SiteManager) settleStep(ctx context.Context, db *inventory.Store, s site.Site, job string, wait bool) error {
	v, number, err := db.StepVersion(job)
	if err != nil {
		return err
	}
	set, err := db.CommandSet(s.ID, v.Set)
	if err != nil {
		return err
	}
	list, err := set.List()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(c site.NumberedCommand) bool { return c.Number == number })
	if v.SiteID != s.ID || i < 0 {
		return errors.New("command of another site")
	}
	d, runner, err := m.runner()
	if err != nil {
		return err
	}
	defer d.Close()
	run := deployRun(job, list[i])
	s.Candidate = site.Candidate{ID: job}
	r, err := runner.InspectCommand(ctx, s, run)
	if !wait && (err != nil || r.State == engine.CommandRunning && time.Since(r.Started) < run.Limit) {
		return errors.Join(errStillRuns, err)
	}
	if err != nil || r.State == engine.CommandRunning {
		if r, err = runner.WaitCommand(ctx, s, run); err != nil {
			return err
		}
	}
	state := settledState(r)
	if err = m.endStep(ctx, db, runner, s, run, r, state, m.stepSecrets(db, s)); err != nil {
		return err
	}
	// Nothing resumes a version today, so its other commands could not start
	// anyway. If one is ever resumed from the inventory, this is the only guard.
	if err = db.SkipRest(v.ID); err != nil || state == inventory.StepOK {
		return err
	}
	return fmt.Errorf("command %d of the last deployment of %s did not finish: %s", number, s.Domain, state)
}

// settledState reads the end of a command that nobody watched. Docker reports
// 255 for a program that it lost, as in a power failure, and PHP for a fatal
// error, so 255 says nothing. A stop signal means that the server went down.
func settledState(r engine.CommandResult) string {
	switch {
	case r.State == engine.CommandCreated:
		return inventory.StepInterrupted
	case r.State != engine.CommandDone || r.Code == 255:
		return inventory.StepUnknown
	case r.TimedOut:
		return inventory.StepTimedOut
	case r.Code == 0:
		return inventory.StepOK
	case r.Code == 130 || r.Code == 137 || r.Code == 143:
		return inventory.StepInterrupted
	}
	return inventory.StepFailed
}

// stepSecrets returns what the output of any command of a site may not show, or
// nil if it cannot be read.
func (m SiteManager) stepSecrets(db *inventory.Store, s site.Site) *[]string {
	secrets := []string{}
	c := site.Candidate{Config: s.Config, Names: true}
	for _, owner := range []bool{true, false} {
		if owner && s.Database.State != "complete" {
			continue
		}
		env, err := m.commandEnvironment(db, s, c, owner)
		if err != nil {
			return nil
		}
		secrets = append(secrets, env.Mask...)
	}
	return &secrets
}

// stoppedInCommands reports a request that ended among its commands, or while a
// promotion started its release after them. An update or a setup knows this
// from its stages.
func (m SiteManager) stoppedInCommands(request string) (stopped bool) {
	_ = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		v, err := db.RequestVersion(request)
		if err != nil || v.ID == "" {
			return err
		}
		stopped = slices.ContainsFunc(v.Steps, func(c inventory.CommandStep) bool {
			return c.State != inventory.StepOK && c.State != inventory.StepSkipped
		})
		jobs, err := db.RequestJobs(request)
		stopped = stopped || slices.ContainsFunc(jobs, func(j inventory.JournalEntry) bool { return j.Operation == "site.private" && j.Finished == "" })
		return err
	})
	return
}

// StillRuns reports that a command of this job goes on although its agent
// stopped, or that Docker does not say. Then its end has to wait, too.
func (m SiteManager) StillRuns(j agent.Job) (runs bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		s, job, err := lateStep(db, j)
		if err != nil || job == "" {
			return err
		}
		d, runner, err := m.runner()
		if err != nil {
			runs = true
			return err
		}
		defer d.Close()
		r, err := runner.InspectCommand(ctx, s, engine.CommandRun{ID: job, Use: deployUse})
		runs = err != nil || r.State == engine.CommandRunning
		return err
	})
	return runs || m.needsDocker(ctx, j)
}

// lateStep returns the command of a job that has no recorded end.
func lateStep(db *inventory.Store, j agent.Job) (site.Site, string, error) {
	p, err := db.PendingCommand()
	if err != nil || !p.Deploy {
		return site.Site{}, "", err
	}
	v, err := db.RequestVersion(j.ID)
	if err != nil || !slices.ContainsFunc(v.Steps, func(c inventory.CommandStep) bool { return c.Job == p.ID }) {
		return site.Site{}, "", err
	}
	s, err := db.Site(p.Domain)
	s.Candidate = site.Candidate{ID: p.ID}
	return s, p.ID, err
}

// WaitLate waits for the command of an earlier agent, up to its own limit, and
// then ends its job. No later command starts. It holds the host as the
// deployment did. If this agent stops too, it reports false and the next one
// waits again.
func (m SiteManager) WaitLate(ctx context.Context, j agent.Job) (agent.Result, bool) {
	m.waitForDocker(ctx, j)
	for ctx.Err() == nil {
		err := m.inventoryContext(asCaller(ctx, agentWriter), true, func(db *inventory.Store, _ inventory.Server) error {
			s, job, err := lateStep(db, j)
			if err != nil || job == "" {
				return err
			}
			return m.settleStep(ctx, db, s, job, true)
		})
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errReserved) {
			// Somebody else still has the host.
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
			continue
		}
		break
	}
	if ctx.Err() != nil {
		return agent.Result{}, false
	}
	// Whatever is known now is all there is to know.
	return m.Recover(j), true
}
