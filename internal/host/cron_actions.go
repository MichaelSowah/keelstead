// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	errCronLimit      = agent.Refusal("cron_limit")
	errCronName       = agent.Refusal("name_taken")
	errCronNotRunning = agent.Refusal("not_running")
	errCronBusy       = agent.Refusal("busy")
)

// cronAnswer is how long run now and stop wait for what they started, so that
// the usual answer already is the result. It stays under the time limit of a
// request. Tests shorten it.
var cronAnswer = 3 * time.Second

// cronWork bounds the runs and stops that go on after their answer.
var cronWork = make(chan struct{}, 8)

// next shows the coming runs like the rest of the API.
func nextRuns(s site.Schedule, now time.Time) []string {
	out := []string{}
	for _, t := range s.Next(now, 3) {
		out = append(out, t.Format(time.RFC3339))
	}
	return out
}

// schedulerOn reports whether the scheduler of the application runs.
func schedulerOn(db *inventory.Store, s site.Site) (bool, error) {
	if s.Direct() || s.EnvironmentName != "production" || s.Revision == 0 {
		return false, nil
	}
	ps, err := db.Processes(s)
	return slices.ContainsFunc(ps, func(p site.Process) bool { return p.Role == "scheduler" && p.Enabled }), err
}

// runsTwice finds the command that the scheduler of Laravel already runs.
func runsTwice(scheduler bool, words []string) bool {
	return scheduler && (slices.Contains(words, "schedule:run") || slices.Contains(words, "schedule:work"))
}

// cronInput checks what a person entered and names the wrong field.
func cronInput(s site.Site, in management.CronInput) (j inventory.CronJob, schedule site.Schedule, words []string, err error) {
	const invalid = agent.Refusal("invalid")
	j = inventory.CronJob{ID: in.ID, SiteID: s.ID, Name: in.Name, Schedule: in.Schedule, Command: in.Command, Enabled: in.On, Approved: true}
	if schedule, err = site.ParseSchedule(in.Schedule); err != nil {
		return j, schedule, nil, site.InField(management.FieldCronSchedule, invalid)
	}
	if words, err = site.CommandWords(in.Command.Text); err != nil || in.Command.Limit < 1 || in.Command.Limit > inventory.MaxCronMinutes {
		return j, schedule, nil, site.InField(management.FieldCommand, invalid)
	}
	if _, _, err = j.Valid(); err != nil {
		return j, schedule, nil, site.InField(management.FieldCronName, invalid)
	}
	return j, schedule, words, nil
}

// cronPlan shows a job as it will be, with its next runs. The plan covers the
// job as it is now, so nobody changes one that they did not see.
func (m SiteManager) cronPlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	if !s.Container() {
		return p, agent.Refusal("invalid")
	}
	if ready, err := db.CommandsReady(); err != nil {
		return p, err
	} else if !ready {
		return p, needs32(db)
	}
	p.Scope = s.EnvironmentName
	id := in.CronJob
	if p.Action == management.SaveCron {
		id = in.Cron.ID
	}
	var old inventory.CronJob
	var err error
	if id != "" {
		if old, err = db.CronJob(s.ID, id); err != nil {
			return p, err
		}
	}
	j := old
	switch p.Action {
	case management.SaveCron:
		if j, _, _, err = cronInput(s, *in.Cron); err != nil {
			return p, err
		}
		jobs, err := db.CronJobs(s.ID)
		if err != nil {
			return p, err
		}
		if slices.ContainsFunc(jobs, func(o inventory.CronJob) bool { return o.Name == j.Name && o.ID != j.ID }) {
			return p, site.InField(management.FieldCronName, errCronName)
		}
		if id == "" && len(jobs) >= inventory.MaxCronJobs {
			return p, errCronLimit
		}
	case management.ResumeCron:
		if !j.Approved {
			return p, errCronUnapproved
		}
		j.Enabled = true
	case management.PauseCron:
		j.Enabled = false
	case management.RemoveCron:
		if running, err := m.jobRunning(id); err != nil {
			return p, err
		} else if running {
			return p, errJobRunning
		}
	}
	schedule, words, err := j.Valid()
	if err != nil {
		return p, err
	}
	on, err := schedulerOn(db, s)
	if err != nil {
		return p, err
	}
	from, _ := m.host.cronGoesOn(time.Now())
	p.Cron = &management.CronReview{ID: id, Name: j.Name, Schedule: schedule.String(), Template: schedule.Template(), On: j.Enabled, Next: nextRuns(schedule, from), RunsTwice: runsTwice(on, words)}
	line := site.NumberedCommand{Number: 1, Command: j.Command, Words: words}
	p.Commands = []management.PlannedCommand{{Position: 1, Text: j.Text, Words: words, Limit: j.Limit, Include: true}}
	p.Plan = planHash("cron/v1", b.Server, b.Inventory, p.Action, s.ID, s.Revision, old, in.Cron, in.CronJob)
	if p.Action == management.SaveCron {
		m.missing(ctx, s, []site.NumberedCommand{line}, func(int) { p.Commands[0].Missing = true })
	}
	return p, nil
}

// jobRunning reads the records only. A run that is over but not yet recorded
// counts as running for a few seconds.
func (m SiteManager) jobRunning(job string) (running bool, err error) {
	if !m.host.hasActivity() {
		return false, nil
	}
	err = m.host.withActivity(func(a *activity.Store) error {
		open, e := a.OpenRuns()
		running = slices.ContainsFunc(open, func(r activity.Run) bool { return r.Job == job })
		return e
	})
	return
}

// hasActivity keeps a read from making the file.
func (l layout) hasActivity() bool {
	_, err := os.Lstat(l.activity())
	return err == nil
}

func (m SiteManager) changeCron(ctx context.Context, r agent.Request) error {
	return m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error {
		switch r.Operation {
		case management.SaveCron:
			j, _, _, err := cronInput(s, *r.Selection.Cron)
			if err == nil {
				_, err = db.SaveCron(s, j)
			}
			return err
		case management.RemoveCron:
			return m.removeCron(ctx, db, s, r.Selection.CronJob)
		}
		return m.switchCron(db, s, r.Selection.CronJob, r.Operation == management.ResumeCron)
	})
}

func (m SiteManager) switchCron(db *inventory.Store, s site.Site, id string, on bool) error {
	err := db.EnableCron(s, id, on)
	if errors.Is(err, inventory.ErrCronUnapproved) {
		return errCronUnapproved
	}
	return err
}

// removeCron removes a job that does not run, and then its history. No start
// happens in between, because every start needs the lock. A kill before the
// history is gone leaves it to the next start of the agent.
func (m SiteManager) removeCron(ctx context.Context, db *inventory.Store, s site.Site, id string) error {
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	lock, err := m.host.lockRuns(wait, true)
	if err != nil {
		return errJobRunning // Another job is being started.
	}
	defer lock.Close()
	if running, err := m.jobRunning(id); err != nil {
		return err
	} else if running {
		return errJobRunning
	}
	if err = db.RemoveCron(s, id); err != nil {
		return err
	}
	_ = m.forgetJobs(db, s.ID)
	return nil
}

// forgetJobs removes the history of jobs that a site no longer has.
func (m SiteManager) forgetJobs(db *inventory.Store, siteID string) error {
	jobs, err := db.CronJobs(siteID)
	if err != nil || !m.host.hasActivity() {
		return err
	}
	if j, e := siteJob(db, siteID, management.PurgeJob(siteID)); e == nil {
		jobs = append(jobs, j)
	} else if !errors.Is(e, errNoClear) {
		return e
	}
	return m.host.withActivity(func(a *activity.Store) error {
		known, err := a.Jobs(siteID)
		for _, id := range known {
			if !slices.ContainsFunc(jobs, func(j inventory.CronJob) bool { return j.ID == id }) {
				err = errors.Join(err, a.ForgetJob(id))
			}
		}
		return err
	})
}

// forgetLeftJobs finishes the removals that a kill interrupted.
func (m SiteManager) forgetLeftJobs(ctx context.Context) {
	_ = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		if ready, err := db.CommandsReady(); err != nil || !ready {
			return err
		}
		items, err := db.Sites()
		for _, s := range items {
			err = errors.Join(err, m.forgetJobs(db, s.ID))
		}
		return err
	})
}

// managedRun is a record as the screens read it.
func managedRun(r activity.Run) management.CronRun {
	out := management.CronRun{ID: r.ID, Start: r.At().Format(time.RFC3339), Manual: r.Manual, State: r.State, Reason: r.Reason}
	if r.State != "running" && r.Exit >= 0 {
		out.ExitCode = &r.Exit
	}
	if !r.Started.IsZero() && !r.Finished.IsZero() {
		seconds := int64(r.Finished.Sub(r.Started) / time.Second)
		out.Duration = &seconds
	}
	return out
}

// ManagementCron reads the jobs of a site.
func (m SiteManager) ManagementCron(ctx context.Context, id string) (out management.CronState, err error) {
	out.Jobs, out.Max = []management.CronJob{}, inventory.MaxCronJobs
	var s site.Site
	var jobs []inventory.CronJob
	err = m.deploymentRead(ctx, id, func(db *inventory.Store, found site.Site) (e error) {
		if s = found; !s.Container() {
			return agent.Refusal("invalid")
		}
		ready, e := db.CommandsReady()
		if e != nil {
			return e
		}
		if !ready {
			out.Upgrade, e = db.NextStep()
			return
		}
		if out.Paused, e = db.CronPaused(s.ID); e != nil {
			return
		}
		if out.Scheduler, e = schedulerOn(db, s); e != nil {
			return
		}
		jobs, e = db.CronJobs(s.ID)
		return
	})
	from, waits := m.host.cronGoesOn(time.Now())
	if waits && out.Upgrade == "" {
		out.ClockBackUntil = from.Add(time.Minute).Format(time.RFC3339)
	}
	if err != nil || len(jobs) == 0 {
		return
	}
	last, failing := map[string]activity.Run{}, map[string]bool{}
	if m.host.hasActivity() {
		if err = m.host.withActivity(func(a *activity.Store) (e error) {
			if failing, e = a.FailingJobs(); e != nil {
				return
			}
			for _, j := range jobs {
				if r, found, e := a.LastRun(j.ID); e != nil {
					return e
				} else if found {
					last[j.ID] = r
				}
			}
			// A start that was skipped meanwhile does not hide the run.
			open, e := a.OpenRuns()
			for _, r := range open {
				last[r.Job] = r
			}
			return e
		}); err != nil {
			return
		}
	}
	var lines []site.NumberedCommand
	for _, j := range jobs {
		schedule, words, e := j.Valid()
		if e != nil {
			return out, e
		}
		job := management.CronJob{ID: j.ID, Name: j.Name, Schedule: schedule.String(), Template: schedule.Template(),
			Command: management.CommandLine{Text: j.Text, Words: words, Limit: j.Limit}, On: j.Enabled, Approved: j.Approved,
			Next: nextRuns(schedule, from), Failing: j.Enabled && failing[j.ID], RunsTwice: runsTwice(out.Scheduler, words)}
		if r, ok := last[j.ID]; ok {
			run := managedRun(r)
			job.Last, job.Running = &run, r.State == "running"
		}
		lines = append(lines, site.NumberedCommand{Number: len(lines), Command: j.Command, Words: words})
		out.Jobs = append(out.Jobs, job)
	}
	m.missing(ctx, s, lines, func(i int) { out.Jobs[i].Command.Missing = true })
	return
}

// cronRead finds a job for a read or a direct action.
func (m SiteManager) cronRead(ctx context.Context, siteID, id string, read func(*inventory.Store, site.Site, inventory.CronJob) error) error {
	return m.deploymentRead(ctx, siteID, func(db *inventory.Store, s site.Site) error {
		if ready, err := db.CommandsReady(); err != nil {
			return err
		} else if !ready {
			return needs32(db)
		}
		j, err := siteJob(db, s.ID, id)
		if err != nil || read == nil {
			return err
		}
		return read(db, s, j)
	})
}

// ManagementCronRuns reads the kept runs of a job with their output.
func (m SiteManager) ManagementCronRuns(ctx context.Context, siteID, id string) (out management.CronRuns, err error) {
	out.Runs = []management.CronRun{}
	if err = m.cronRead(ctx, siteID, id, nil); err != nil || !m.host.hasActivity() {
		return
	}
	err = m.host.withActivity(func(a *activity.Store) error {
		runs, e := a.JobRuns(id)
		if e != nil {
			return e
		}
		room := maxOutputs
		for _, r := range runs {
			run := managedRun(r)
			o, found, e := a.Output(r.ID, siteID, time.Now())
			if e != nil {
				return e
			}
			if found {
				run.Output, run.Cut = strings.ToValidUTF8(string(o.Body), "\uFFFD"), o.Cut
				size, _ := json.Marshal(run.Output)
				if len(size) > room {
					run.Output, run.Cut = "", true
				} else {
					room -= len(size)
				}
			}
			out.Runs = append(out.Runs, run)
		}
		return nil
	})
	return
}

// ManagementCronRun starts a job now. The answer is its record, or the state
// waiting if the server has no free place yet. The run goes on without the
// request. The same ID never starts a second run.
func (m SiteManager) ManagementCronRun(ctx context.Context, siteID, id, run string) (management.CronRun, error) {
	r := activity.Run{ID: run, Job: id, Site: siteID, Due: time.Now(), Manual: true}
	if err := m.cronRead(ctx, siteID, id, func(db *inventory.Store, _ site.Site, _ inventory.CronJob) error {
		_, _, _, e := cronTarget(db, r)
		return e
	}); err != nil {
		return management.CronRun{}, err
	}
	type answer struct {
		activity.Run
		err error
	}
	done := make(chan answer, 1)
	if !cronBackground(func() {
		ctx := context.WithoutCancel(ctx)
		made, err := m.startCron(ctx, r)
		if errors.Is(err, activity.ErrRecorded) {
			err = nil
		}
		done <- answer{made, err}
		if err == nil && made.State == "running" {
			go func() { _ = m.followCron(ctx, made) }()
		}
	}) {
		return management.CronRun{}, errCronBusy
	}
	select {
	case a := <-done:
		return managedRun(a.Run), a.err
	case <-time.After(cronAnswer):
		return management.CronRun{ID: run, Start: r.Due.UTC().Format(time.RFC3339), Manual: true, State: "waiting"}, nil
	}
}

func cronBackground(work func()) bool {
	select {
	case cronWork <- struct{}{}:
		go func() {
			defer func() { <-cronWork }()
			work()
		}()
		return true
	default:
		return false
	}
}

// ManagementCronStop stops the run of a job. The answer is its record, which
// still says running while the program takes its time to end.
func (m SiteManager) ManagementCronStop(ctx context.Context, siteID, id string) (management.CronRun, error) {
	var s site.Site
	if err := m.cronRead(ctx, siteID, id, func(_ *inventory.Store, found site.Site, _ inventory.CronJob) error {
		s = found
		return nil
	}); err != nil {
		return management.CronRun{}, err
	}
	r, err := m.openRun(id)
	if err != nil {
		return management.CronRun{}, err
	}
	d, runner, err := m.runner()
	if err != nil {
		return management.CronRun{}, err
	}
	// The reason is only written about a run that has begun.
	if got, e := runner.InspectCommand(ctx, s, cronRun(r, inventory.CronJob{}, nil)); e != nil || got.State != engine.CommandRunning && got.State != engine.CommandDone {
		d.Close()
		return management.CronRun{}, errors.Join(errCronBusy, e)
	}
	done := make(chan error, 1)
	if !cronBackground(func() {
		defer d.Close()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		done <- m.stopRun(ctx, runner, s, r, cronOperator)
	}) {
		d.Close()
		return management.CronRun{}, errCronBusy
	}
	select {
	case err = <-done:
	case <-time.After(cronAnswer):
	}
	if err != nil {
		return management.CronRun{}, err
	}
	err = m.host.withActivity(func(a *activity.Store) error {
		found, ok, e := a.Run(r.ID)
		if ok {
			r = found
		}
		return e
	})
	return managedRun(r), err
}

// openRun returns the run of a job that is in progress.
func (m SiteManager) openRun(job string) (r activity.Run, err error) {
	if !m.host.hasActivity() {
		return r, errCronNotRunning
	}
	err = m.host.withActivity(func(a *activity.Store) error {
		open, e := a.OpenRuns()
		if e != nil {
			return e
		}
		i := slices.IndexFunc(open, func(r activity.Run) bool { return r.Job == job })
		if i < 0 {
			return errCronNotRunning
		}
		r = open[i]
		return nil
	})
	return
}

// failingCron names the jobs whose last three runs failed, by site.
func (m SiteManager) failingCron(ctx context.Context) map[string][]string {
	out := map[string][]string{}
	if !m.host.hasActivity() {
		return out
	}
	var failing map[string]bool
	if m.host.withActivity(func(a *activity.Store) (e error) { failing, e = a.FailingJobs(); return }) != nil || len(failing) == 0 {
		return out
	}
	_ = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		jobs, err := db.CronJobs("")
		for _, j := range jobs {
			if j.Enabled && failing[j.ID] {
				out[j.SiteID] = append(out[j.SiteID], j.Name)
			}
		}
		return err
	})
	return out
}
