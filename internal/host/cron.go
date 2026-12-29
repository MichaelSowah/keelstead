// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// A scheduled job never runs twice at the same time and never across a change
// of the version. Three rules make that true whatever is killed when:
//
//   - One start at a time on the whole server, under the lock of the runs. The
//     run is recorded first, and its container is named after the record. An
//     open record without a container has a dead starter if the lock is free.
//   - A start reads the pause after its record. A change writes the pause
//     before it reads the records. So one of the two always sees the other.
//   - A run never holds the host. Whoever finds an open record can end it.

// cronUse marks the containers of scheduled jobs.
const cronUse = "cron"

// cronSlots is how many jobs run at once on the server.
const cronSlots = 4

// Tests shorten these.
var (
	// cronWait is how long a start waits for a free place or memory, and how
	// long a change waits for a job that runs.
	cronWait = 60 * time.Second
	cronPoll = time.Second
)

const (
	errJobRunning = agent.Refusal("job_running")
	// errCronOffline refuses a job whose site has no version online.
	errCronOffline = agent.Refusal("not_online")
)

// The fixed codes that a record of a run can have. The program is missing uses
// the word of the deploy commands.
const (
	cronOverlap     = "overlap"
	cronBusy        = "busy"
	cronMissed      = "offline"
	cronClock       = "clock_back"
	cronDeployment  = "deployment"
	cronOperator    = "operator"
	cronRollback    = "rollback"
	cronStartFailed = "start_failed"
)

// lockRuns lets one start at a time happen. The system drops the lock when its
// holder dies. It returns nil at once if wait is false and another one has it.
func (l layout) lockRuns(ctx context.Context, wait bool) (*os.File, error) {
	return lockFile(ctx, filepath.Join(l.data, "cron.lock"), wait)
}

func lockFile(ctx context.Context, name string, wait bool) (*os.File, error) {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if err == unix.EWOULDBLOCK && !wait {
			f.Close()
			return nil, nil
		}
		if err != unix.EWOULDBLOCK && err != unix.EINTR {
			f.Close()
			return nil, err
		}
		if err = sleep(ctx, 25*time.Millisecond); err != nil {
			f.Close()
			return nil, err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func cronRun(r activity.Run, j inventory.CronJob, words []string) engine.CommandRun {
	return engine.CommandRun{ID: r.ID, Use: cronUse, Args: words, Network: true, Limit: time.Duration(j.Limit) * time.Minute}
}

// siteByID finds a site for a run that only knows its ID.
func siteByID(db *inventory.Store, id string) (site.Site, error) {
	items, err := db.Sites()
	if err != nil {
		return site.Site{}, err
	}
	i := slices.IndexFunc(items, func(s site.Site) bool { return s.ID == id })
	if i < 0 {
		return site.Site{}, site.ErrMissing
	}
	return items[i], nil
}

// runsJobs reports a site whose active version can run commands now.
func runsJobs(s site.Site) bool {
	return s.Container() && s.Revision > 0 && s.Active.ID != "" && !s.Stopped && !s.Recovery
}

// startCron makes one start of a job. It waits for a place on the server, and
// returns the record of the run: running, skipped, or failed at once. The
// caller chose the ID and the time it was due. A start that is already recorded
// is returned as it is, with activity.ErrRecorded.
func (m SiteManager) startCron(ctx context.Context, r activity.Run) (activity.Run, error) {
	deadline := time.Now().Add(cronWait)
	for {
		made, again, err := m.tryCron(ctx, r)
		if !again {
			return made, err
		}
		if time.Now().After(deadline) {
			return m.skipCron(r, cronBusy)
		}
		if err = sleep(ctx, cronPoll); err != nil {
			return r, err
		}
	}
}

func (m SiteManager) skipCron(r activity.Run, reason string) (activity.Run, error) {
	now := time.Now()
	r.State, r.Reason, r.Exit, r.Finished = "skipped", reason, -1, now
	return r, m.host.withActivity(func(a *activity.Store) error { return a.SkipRun(r, reason, now) })
}

// tryCron reports again when the server has no place, no memory or no answer.
func (m SiteManager) tryCron(ctx context.Context, r activity.Run) (_ activity.Run, again bool, err error) {
	lock, err := m.host.lockRuns(ctx, true)
	if err != nil {
		return r, ctx.Err() == nil, err
	}
	defer lock.Close()
	var known bool
	if err = m.host.withActivity(func(a *activity.Store) (e error) {
		var before activity.Run
		if before, known, e = a.Run(r.ID); known {
			r = before
		}
		return
	}); err != nil {
		return r, true, err
	}
	if known {
		return r, false, activity.ErrRecorded
	}
	d, runner, err := m.runner()
	if err != nil {
		return r, true, err
	}
	defer d.Close()
	open, err := m.settleRuns(ctx, runner, "", true)
	if err != nil {
		return r, true, err
	}
	if slices.ContainsFunc(open, func(o activity.Run) bool { return o.Job == r.Job }) {
		r, err = m.skipCron(r, cronOverlap)
		return r, false, err
	}
	if len(open) >= cronSlots {
		return r, true, nil
	}
	// The record comes first. From here on nobody makes this start again.
	r.State, r.Exit, r.Started = "running", -1, time.Now()
	if err = m.host.withActivity(func(a *activity.Store) error { return a.BeginRun(r) }); err != nil {
		return r, !errors.Is(err, activity.ErrRecorded), err
	}
	var s site.Site
	var env site.Environment
	var run engine.CommandRun
	var paused bool
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (e error) {
		// Never before the record: a change that begins now waits for it.
		if paused, e = db.CronPaused(r.Site); e != nil || paused {
			return
		}
		var j inventory.CronJob
		if s, run, j, e = cronTarget(db, r); e != nil {
			return
		}
		if !r.Manual && !j.Enabled {
			return site.ErrMissing
		}
		s.Candidate = s.Active
		env, e = m.commandEnvironment(db, s, s.Active, false)
		return
	})
	if err != nil {
		// An answer that may be another one in a second is worth a second try.
		never := errors.Is(err, site.ErrMissing) || errors.Is(err, errCronOffline) || errors.Is(err, errCronUnapproved)
		return r, !never, errors.Join(err, m.host.withActivity(func(a *activity.Store) error { return a.DropStart(r.ID) }))
	}
	if paused {
		r.State, r.Reason, r.Finished = "skipped", cronDeployment, time.Now()
		return r, false, m.host.withActivity(func(a *activity.Store) error { return a.SkipStart(r.ID, cronDeployment, r.Finished) })
	}
	return m.launchCron(ctx, runner, s, env, run, r)
}

// cronTarget reads what a run needs. The version that is online runs it.
func cronTarget(db *inventory.Store, r activity.Run) (s site.Site, run engine.CommandRun, j inventory.CronJob, err error) {
	if j, err = siteJob(db, r.Site, r.Job); err != nil {
		return
	}
	if !j.Approved {
		return s, run, j, errCronUnapproved
	}
	if s, err = siteByID(db, r.Site); err != nil {
		return
	}
	if p, e := db.PendingRetirement(); e != nil || p.SiteID == s.ID || !runsJobs(s) {
		return s, run, j, errors.Join(errCronOffline, e)
	}
	_, words, err := j.Valid()
	return s, cronRun(r, j, words), j, err
}

const errCronUnapproved = agent.Refusal("cron_unapproved")

func (m SiteManager) launchCron(ctx context.Context, d commandRunner, s site.Site, env site.Environment, run engine.CommandRun, r activity.Run) (activity.Run, bool, error) {
	// An agent that stops leaves the job running.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	defer cancel()
	err := d.StartCommand(ctx, s, env, run)
	if err == nil {
		return r, false, nil
	}
	reason := cronStartFailed
	if errors.Is(err, engine.ErrProgramMissing) {
		reason = inventory.StepMissing
	} else {
		// Docker's answer may be lost. The container knows whether it started.
		got, e := d.InspectCommand(ctx, s, run)
		if e != nil || got.State == engine.CommandRunning || got.State == engine.CommandDone {
			return r, false, nil // Whoever follows the run records its end.
		}
		if got.State == engine.CommandCreated {
			if e = d.RemoveCommand(ctx, s, run); e != nil {
				return r, false, nil
			}
		}
		if errors.Is(err, engine.ErrInsufficientMemory) {
			return r, true, m.host.withActivity(func(a *activity.Store) error { return a.DropStart(r.ID) })
		}
	}
	r.State, r.Reason, r.Finished = "failed", reason, time.Now()
	return r, false, m.host.withActivity(func(a *activity.Store) error { return a.EndRun(r.ID, r.State, reason, -1, r.Finished) })
}

// settleRuns records the end of every run that is over and returns those that
// go on, of one site or of all. It waits for none of them. Only a caller with
// the lock knows that a run without a container was never started: without it
// somebody may be about to make the container.
func (m SiteManager) settleRuns(ctx context.Context, d commandRunner, siteID string, locked bool) ([]activity.Run, error) {
	var open []activity.Run
	if err := m.host.withActivity(func(a *activity.Store) (e error) { open, e = a.OpenRuns(); return }); err != nil {
		return nil, err
	}
	all := open
	if siteID != "" {
		open = slices.DeleteFunc(slices.Clone(open), func(r activity.Run) bool { return r.Site != siteID })
	}
	var items []site.Site
	var server string
	if len(open) > 0 || locked {
		if err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) (e error) {
			server = h.ID
			items, e = db.Sites()
			return
		}); err != nil {
			return nil, err
		}
	}
	if locked {
		if err := endLeftCron(ctx, d, server, all); err != nil {
			return nil, err
		}
	}
	var still []activity.Run
	for _, r := range open {
		i := slices.IndexFunc(items, func(s site.Site) bool { return s.ID == r.Site })
		if i < 0 {
			// The site was removed for good, and its containers with it.
			if locked {
				_ = m.host.withActivity(func(a *activity.Store) error { return a.EndRun(r.ID, "interrupted", "", -1, time.Now()) })
			}
			continue
		}
		run := engine.CommandRun{ID: r.ID, Use: cronUse}
		got, err := d.InspectCommand(ctx, items[i], run)
		over := err == nil && (got.State == engine.CommandDone || locked && got.State != engine.CommandRunning)
		if !over || m.endRun(ctx, d, items[i], run, got, false) != nil {
			still = append(still, r)
		}
	}
	return still, nil
}

// endLeftCron ends a container whose record is gone or closed. The caller has
// the lock, so nobody is between a record and its container.
func endLeftCron(ctx context.Context, d commandRunner, server string, open []activity.Run) error {
	left, err := d.LeftCommands(ctx, server)
	if err != nil {
		return err
	}
	for _, l := range left {
		if l.Use == cronUse && !slices.ContainsFunc(open, func(r activity.Run) bool { return r.ID == l.ID }) {
			err = errors.Join(err, d.EndCommand(ctx, l))
		}
	}
	return err
}

// endRun keeps the output, records the end and only then removes the
// container, as endStep does. Several programs may do this for the same run at
// once. The first record counts. Watched means that the caller saw the run
// before it ended.
func (m SiteManager) endRun(ctx context.Context, d commandRunner, s site.Site, run engine.CommandRun, r engine.CommandResult, watched bool) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if r.State == engine.CommandDone {
		if secrets := m.cronSecrets(ctx, s); secrets != nil {
			if text, cut, err := d.CommandOutput(ctx, s, run, *secrets); err == nil && text != "" {
				_ = m.host.withActivity(func(a *activity.Store) error {
					return a.SaveOutput(run.ID, s.ID, activity.Output{Body: []byte(text), Cut: cut}, time.Now())
				})
			}
		}
	}
	over := func(a *activity.Store) (r activity.Run, over bool, err error) {
		r, found, err := a.Run(run.ID)
		return r, err == nil && (!found || r.State != "running"), err
	}
	err := m.host.withActivity(func(a *activity.Store) error {
		record, known, e := over(a)
		if e != nil || known {
			return e
		}
		state, reason := cronState(r, watched), ""
		if record.Reason != "" && r.State == engine.CommandDone {
			state, reason = "stopped", record.Reason
		}
		ended := r.Finished
		if ended.IsZero() || ended.Before(record.Started) {
			ended = time.Now()
		}
		if e = a.EndRun(run.ID, state, reason, r.Status(), ended); e != nil {
			// Another program may have been faster by a moment.
			if _, known, _ = over(a); known {
				return nil
			}
		}
		return e
	})
	if err != nil {
		return err
	}
	_ = d.RemoveCommand(ctx, s, run)
	return nil
}

func cronState(r engine.CommandResult, watched bool) string {
	switch {
	case r.State != engine.CommandDone:
		return "interrupted"
	case r.TimedOut:
		return "timed_out"
	case r.Code == 0:
		return "ok"
	case watched:
		return "failed"
	}
	if settledState(r) == inventory.StepFailed {
		return "failed"
	}
	return "interrupted"
}

// cronSecrets returns what the output of a run may not show, also when the
// settings were saved again since the version went online.
func (m SiteManager) cronSecrets(ctx context.Context, s site.Site) (secrets *[]string) {
	_ = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		found := m.stepSecrets(db, s)
		if found == nil {
			return nil
		}
		env, err := m.commandEnvironment(db, s, s.Active, false)
		if err == nil {
			all := append(*found, env.Mask...)
			secrets = &all
		}
		return err
	})
	return
}

// followCron waits for the end of a run and records it. It works for a run
// that an earlier agent or a person at the terminal started. A cancelled
// context leaves the run and its record as they are.
func (m SiteManager) followCron(ctx context.Context, r activity.Run) error {
	d, runner, err := m.runner()
	if err != nil {
		return err
	}
	defer d.Close()
	var s site.Site
	if err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (e error) {
		s, e = siteByID(db, r.Site)
		return
	}); err != nil {
		return err
	}
	run := engine.CommandRun{ID: r.ID, Use: cronUse}
	got, err := runner.InspectCommand(ctx, s, run)
	if err == nil && (got.State == engine.CommandMissing || got.State == engine.CommandCreated) {
		// Its starter may be at work. Whoever has the lock knows.
		lock, e := m.host.lockRuns(ctx, true)
		if e != nil {
			return e
		}
		if got, err = runner.InspectCommand(ctx, s, run); err != nil || got.State != engine.CommandRunning {
			defer lock.Close()
		} else {
			lock.Close()
		}
	}
	if err != nil {
		return err
	}
	watched := got.State == engine.CommandRunning
	if watched {
		if got, err = runner.WaitCommand(ctx, s, run); err != nil {
			return err
		}
	}
	return m.endRun(ctx, runner, s, run, got, watched)
}

// stopRun ends a run and records why. The reason is written before the signal,
// so that whoever sees the end first records the same.
func (m SiteManager) stopRun(ctx context.Context, d commandRunner, s site.Site, r activity.Run, reason string) error {
	if err := m.host.withActivity(func(a *activity.Store) error { _, e := a.StopRun(r.ID, reason); return e }); err != nil {
		return err
	}
	run := engine.CommandRun{ID: r.ID, Use: cronUse}
	got, err := d.StopCommand(ctx, s, run)
	if err != nil {
		return err
	}
	if got.State != engine.CommandDone {
		return fmt.Errorf("the job is %s", got.State)
	}
	return m.endRun(ctx, d, s, run, got, true)
}

// pauseCron keeps new jobs of a site from starting until its change is over,
// and waits for those that run. A rollback stops them instead. The pause is in
// the inventory, so every program respects it, and it stays after a crash until
// the change is repaired. See releasePauses.
func (m SiteManager) pauseCron(ctx context.Context, db *inventory.Store, s site.Site) error {
	jobs, err := db.CronJobs(s.ID)
	if err != nil || len(jobs) == 0 && clearOf(s) == nil {
		return err
	}
	if err = db.PauseCron(s.ID); err != nil {
		return err
	}
	back, err := db.RollingBack(s.ID)
	if err != nil {
		return err
	}
	d, runner, err := m.runner()
	if err != nil {
		return err
	}
	defer d.Close()
	for deadline := time.Now().Add(cronWait); ; {
		open, err := m.openRuns(ctx, runner, s.ID)
		if err == nil && len(open) == 0 {
			return nil
		}
		if err == nil && back {
			var all sync.WaitGroup
			for _, r := range open {
				all.Go(func() { _ = m.stopRun(ctx, runner, s, r, cronRollback) })
			}
			all.Wait()
		}
		if time.Now().After(deadline) {
			return errors.Join(errJobRunning, errors.New("a cron job or the clear command of this site still runs; wait for it or stop it, then try again"), err)
		}
		if err = sleep(ctx, min(cronPoll, 250*time.Millisecond)); err != nil {
			return err
		}
	}
}

// openRuns is settleRuns for a caller that must not wait for a start.
func (m SiteManager) openRuns(ctx context.Context, d commandRunner, siteID string) ([]activity.Run, error) {
	lock, err := m.host.lockRuns(ctx, false)
	if err != nil {
		return nil, err
	}
	if lock != nil {
		defer lock.Close()
	}
	return m.settleRuns(ctx, d, siteID, lock != nil)
}

// releasePauses clears the pauses of changes that are over. The caller has the
// host, so no change is in progress but its own. A rollback may have the host
// only for a while, from a deployment that goes on after it: it clears what it
// set itself. An unfinished change keeps its pause until it is repaired.
func (m SiteManager) releasePauses(ctx context.Context, db *inventory.Store) error {
	paused, err := db.CronPaused("")
	if err != nil || !paused {
		return err
	}
	if err = requireSettled(db); err != nil {
		return err
	}
	if p, err := db.PendingRetirement(); err != nil || p.ID != "" {
		return err
	}
	return db.ReleaseCron(ctx.Value(callerKey{}) != emergency)
}
