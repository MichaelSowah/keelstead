// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// cronEngine adds containers of scheduled jobs that run until a test ends
// them. Everything else is the lab of the deployments. Many goroutines use it.
type cronEngine struct {
	*setupDocker
	mu      sync.Mutex
	jobs    map[string]*cronBox
	started []string // IDs, in order.
	refuse  error    // The answer to the next starts, before a container.
	lie     error    // The answer to a start that worked.
	at      func(step string)
	seen    func(site.Site, engine.CommandRun, site.Environment)
	// The container is made and never starts.
	unborn error
}

type cronBox struct {
	engine.CommandRun
	site string
	out  string
	res  engine.CommandResult
	over chan struct{}
}

func (d *cronEngine) step(s string) {
	if d.at != nil {
		d.at(s)
	}
}

func (d *cronEngine) StartCommand(ctx context.Context, s site.Site, env site.Environment, run engine.CommandRun) error {
	if run.Use != cronUse {
		return d.setupDocker.StartCommand(ctx, s, env, run)
	}
	d.step("create")
	if d.refuse != nil {
		return d.refuse
	}
	d.mu.Lock()
	if d.jobs[run.ID] != nil {
		d.mu.Unlock()
		return errors.New("container exists")
	}
	b := &cronBox{CommandRun: run, site: s.ID, out: strings.Join(env.Values, "\n"), over: make(chan struct{}), res: engine.CommandResult{State: engine.CommandCreated, Code: -1}}
	d.jobs[run.ID] = b
	d.mu.Unlock()
	if d.unborn != nil {
		return d.unborn
	}
	d.step("start")
	if d.seen != nil {
		d.seen(s, run, env)
	}
	d.mu.Lock()
	b.res.State, b.res.Started = engine.CommandRunning, time.Now()
	d.started = append(d.started, run.ID)
	d.mu.Unlock()
	d.step("started")
	return d.lie
}

// end ends a run as its program does.
func (d *cronEngine) end(id string, code int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if b := d.jobs[id]; b != nil && b.res.State == engine.CommandRunning {
		b.res.State, b.res.Code, b.res.Finished = engine.CommandDone, code, time.Now()
		close(b.over)
	}
}

func (d *cronEngine) box(id string) (*cronBox, engine.CommandResult) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if b := d.jobs[id]; b != nil {
		return b, b.res
	}
	return nil, engine.CommandResult{State: engine.CommandMissing, Code: -1}
}

func (d *cronEngine) InspectCommand(ctx context.Context, s site.Site, run engine.CommandRun) (engine.CommandResult, error) {
	if run.Use != cronUse {
		return d.setupDocker.InspectCommand(ctx, s, run)
	}
	b, r := d.box(run.ID)
	if b != nil && b.site != s.ID {
		return r, errors.New("container of another site")
	}
	return r, nil
}

func (d *cronEngine) WaitCommand(ctx context.Context, s site.Site, run engine.CommandRun) (engine.CommandResult, error) {
	if run.Use != cronUse {
		return d.setupDocker.WaitCommand(ctx, s, run)
	}
	b, r := d.box(run.ID)
	if r.State != engine.CommandRunning {
		return r, nil
	}
	select {
	case <-ctx.Done():
		return r, ctx.Err()
	case <-b.over:
	}
	_, r = d.box(run.ID)
	return r, nil
}

func (d *cronEngine) StopCommand(ctx context.Context, s site.Site, run engine.CommandRun) (engine.CommandResult, error) {
	if run.Use != cronUse {
		return d.setupDocker.StopCommand(ctx, s, run)
	}
	d.step("stop")
	d.end(run.ID, 143)
	return d.InspectCommand(ctx, s, run)
}

func (d *cronEngine) CommandOutput(ctx context.Context, s site.Site, run engine.CommandRun, mask []string) (string, bool, error) {
	if run.Use != cronUse {
		return d.setupDocker.CommandOutput(ctx, s, run, mask)
	}
	d.step("output")
	b, _ := d.box(run.ID)
	if b == nil {
		return "", false, nil
	}
	text := b.out
	for _, secret := range mask {
		text = strings.ReplaceAll(text, secret, "[redacted]")
	}
	return text, false, nil
}

func (d *cronEngine) RemoveCommand(ctx context.Context, s site.Site, run engine.CommandRun) error {
	if run.Use != cronUse {
		return d.setupDocker.RemoveCommand(ctx, s, run)
	}
	d.step("remove")
	d.mu.Lock()
	defer d.mu.Unlock()
	if b := d.jobs[run.ID]; b != nil && b.res.State == engine.CommandRunning {
		return errors.New("still runs")
	}
	delete(d.jobs, run.ID)
	return nil
}

func (d *cronEngine) LeftCommands(ctx context.Context, server string) ([]engine.LeftCommand, error) {
	left, err := d.setupDocker.LeftCommands(ctx, server)
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, b := range d.jobs {
		left = append(left, engine.LeftCommand{ID: id, Container: id, SiteID: b.site, Use: cronUse})
	}
	return left, err
}

func (d *cronEngine) EndCommand(ctx context.Context, l engine.LeftCommand) error {
	if l.Use != cronUse {
		return d.setupDocker.EndCommand(ctx, l)
	}
	d.end(l.ID, 137)
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.jobs, l.ID)
	return nil
}

func (d *cronEngine) running() (ids []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, b := range d.jobs {
		if b.res.State == engine.CommandRunning {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return
}

type cronHost struct {
	*setupHost
	engine *cronEngine
	site   site.Site
}

// cronLab has an online site of the commands lab, whose waits are short.
func cronLab(t *testing.T) *cronHost {
	t.Helper()
	h, s := commandsLab(t)
	return cronLabOn(t, h, s)
}

func cronLabOn(t *testing.T, h *setupHost, s site.Site) *cronHost {
	t.Helper()
	c := &cronHost{h, &cronEngine{setupDocker: h.docker, jobs: map[string]*cronBox{}}, s}
	h.connect = func() (candidateEngine, error) { return c.engine, nil }
	wait, poll := cronWait, cronPoll
	cronWait, cronPoll = 300*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { cronWait, cronPoll = wait, poll })
	return c
}

const reportLine = "php glueful reports:send"

func (h *cronHost) job(t *testing.T, name string, on bool) string {
	t.Helper()
	var id string
	must(t, h.writeSite(h.site.Domain, func(db *inventory.Store, s site.Site) (e error) {
		id, e = db.SaveCron(s, inventory.CronJob{Name: name, Schedule: "* * * * *", Command: site.Command{Text: reportLine, Limit: 60}, Enabled: on})
		return
	}))
	return id
}

func (h *cronHost) start(t *testing.T, job string, due time.Time, manual bool) (activity.Run, error) {
	t.Helper()
	return h.startCron(t.Context(), activity.Run{ID: uuid.NewString(), Job: job, Site: h.site.ID, Due: due, Manual: manual})
}

// history reads the runs of a job, the latest first, as state and reason.
func (h *cronHost) history(t *testing.T, job string) string {
	t.Helper()
	var out []string
	must(t, h.host.withActivity(func(a *activity.Store) error {
		list, e := a.JobRuns(job)
		for _, r := range list {
			out = append(out, strings.TrimSpace(fmt.Sprint(r.State, " ", r.Reason)))
		}
		return e
	}))
	return strings.Join(out, ", ")
}

// killedIn runs something that the test kills.
func killedIn(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		t.Helper()
		if got := recover(); got != "killed" {
			t.Fatal("not killed", got)
		}
	}()
	fn()
}

func (h *cronHost) paused(t *testing.T) (paused bool) {
	t.Helper()
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) (e error) { paused, e = db.CronPaused(h.site.ID); return }))
	return
}

var minute0 = time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

func TestCronRun(t *testing.T) {
	h := cronLab(t)
	job := h.job(t, "Reports", true)
	h.engine.seen = func(s site.Site, run engine.CommandRun, env site.Environment) {
		if s.Candidate.ID != s.Active.ID || s.Candidate.Image != h.site.Active.Image || !run.Network || run.Limit != time.Hour || strings.Join(run.Args, " ") != reportLine ||
			envValue(t, env, "DB_USERNAME") != s.Database.Role(false) || envValue(t, env, "MAIL_PASSWORD") != setupPassword {
			t.Errorf("%+v %+v", s.Candidate, run)
		}
	}
	r, e := h.start(t, job, minute0, false)
	must(t, e)
	if r.State != "running" || h.history(t, job) != "running" || len(h.engine.started) != 1 {
		t.Fatal(r, h.history(t, job))
	}
	// The same minute never starts twice, nor does the job beside itself.
	if _, e = h.start(t, job, minute0, false); !errors.Is(e, activity.ErrRecorded) {
		t.Fatal(e)
	}
	r2, e := h.start(t, job, minute0.Add(time.Minute), false)
	must(t, e)
	r3, e := h.start(t, job, minute0.Add(time.Minute), true)
	must(t, e)
	if r2.State != "skipped" || r2.Reason != "overlap" || r3.Reason != "overlap" || len(h.engine.started) != 1 {
		t.Fatal(r2, r3)
	}
	done := make(chan error)
	go func() { done <- h.followCron(t.Context(), r) }()
	time.Sleep(20 * time.Millisecond)
	h.engine.end(r.ID, 3)
	must(t, <-done)
	if got := h.history(t, job); got != "skipped overlap, skipped overlap, failed" || len(h.engine.jobs) != 0 {
		t.Fatal(got, len(h.engine.jobs))
	}
	must(t, h.host.withActivity(func(a *activity.Store) error {
		o, found, e := a.Output(r.ID, h.site.ID, time.Now())
		if text := string(o.Body); !found || strings.Contains(text, setupPassword) || !strings.Contains(text, "MAIL_PASSWORD=[redacted]") {
			t.Fatal(found, text)
		}
		got, _, _ := a.Run(r.ID)
		if got.Exit != 3 || got.Finished.IsZero() {
			t.Fatal(got)
		}
		return e
	}))
	// The same request again does not run again.
	again, e := h.startCron(t.Context(), r)
	if !errors.Is(e, activity.ErrRecorded) || again.State != "failed" || len(h.engine.started) != 1 {
		t.Fatal(again, e)
	}
}

func TestCronRefusals(t *testing.T) {
	h := cronLab(t)
	job, off := h.job(t, "Reports", true), h.job(t, "Off", false)
	nothing := func(e, want error, job string) {
		t.Helper()
		if !errors.Is(e, want) || h.history(t, job) != "" || len(h.engine.started) != 0 {
			t.Fatal(e, h.history(t, job))
		}
	}
	_, e := h.start(t, off, minute0, false)
	nothing(e, site.ErrMissing, off)
	_, e = h.start(t, uuid.NewString(), minute0, true)
	nothing(e, site.ErrMissing, off)
	labSQL(t, h.SiteManager, "UPDATE cron_jobs SET approved=0,enabled=0")
	_, e = h.start(t, job, minute0, true)
	nothing(e, errCronUnapproved, job)
	labSQL(t, h.SiteManager, "UPDATE cron_jobs SET approved=1,enabled=1")
	must(t, h.Lifecycle(t.Context(), h.site.Domain, "stop", 0))
	_, e = h.start(t, job, minute0, true)
	nothing(e, errCronOffline, job)
	must(t, h.Lifecycle(t.Context(), h.site.Domain, "start", 0))
	if h.paused(t) {
		t.Fatal("still paused")
	}
	// Nothing ran, so the reason is on the record at once.
	h.engine.refuse = engine.ErrProgramMissing
	r, e := h.start(t, job, minute0, true)
	must(t, e)
	h.engine.refuse = errors.New("docker says no")
	r2, e := h.start(t, job, minute0, true)
	must(t, e)
	h.engine.refuse = engine.ErrInsufficientMemory
	r3, e := h.start(t, job, minute0, true)
	must(t, e)
	if r.Reason != "program_missing" || r2.Reason != "start_failed" || r3.State != "skipped" || r3.Reason != "busy" ||
		h.history(t, job) != "skipped busy, failed start_failed, failed program_missing" {
		t.Fatal(r, r2, r3, h.history(t, job))
	}
	h.engine.refuse, h.engine.unborn = nil, errors.New("no address left")
	r, e = h.start(t, job, minute0, true)
	must(t, e)
	if b, _ := h.engine.box(r.ID); r.Reason != "start_failed" || b != nil {
		t.Fatal(r, "left its container")
	}
	// The answer to a start can be lost. The container knows better.
	h.engine.unborn, h.engine.lie = nil, errors.New("lost")
	r, e = h.start(t, job, minute0, true)
	must(t, e)
	if r.State != "running" || len(h.engine.running()) != 1 {
		t.Fatal(r)
	}
}

func TestCronPlaces(t *testing.T) {
	h := cronLab(t)
	var runs []activity.Run
	for i := range cronSlots {
		r, e := h.start(t, h.job(t, fmt.Sprint("Job ", i), true), minute0, false)
		must(t, e)
		runs = append(runs, r)
	}
	fifth := h.job(t, "Fifth", true)
	if r, e := h.start(t, fifth, minute0, false); e != nil || r.State != "skipped" || r.Reason != "busy" {
		t.Fatal(r, e)
	}
	// A place that gets free in time is used.
	time.AfterFunc(50*time.Millisecond, func() { h.engine.end(runs[2].ID, 0) })
	r, e := h.start(t, fifth, minute0.Add(time.Minute), false)
	must(t, e)
	if r.State != "running" || len(h.engine.running()) != cronSlots || h.history(t, runs[2].Job) != "ok" {
		t.Fatal(r, h.engine.running(), h.history(t, runs[2].Job))
	}
}

// changes are all the ways to another version, each done in full.
func (h *cronHost) changes(t *testing.T) map[string]func() (agent.Job, agent.Result) {
	do := func(op string, in management.Selection) func() (agent.Job, agent.Result) {
		return func() (agent.Job, agent.Result) {
			s, e := h.recorded(h.site.Domain)
			must(t, e)
			j, r := reviewDeployment(t, h.SiteManager, s, op, in)
			return j, h.Execute(t.Context(), j, r, func() bool { return true })
		}
	}
	return map[string]func() (agent.Job, agent.Result){
		"update": do("update", deploying()), "quiet": do("update", deploying(0, 1, 2)),
		"restart": do("restart", management.Selection{}), "stop": do("stop", management.Selection{}),
		"start": do("start", management.Selection{}),
		"activate": func() (agent.Job, agent.Result) {
			s, e := h.recorded(h.site.Domain)
			must(t, e)
			if !s.Candidate.Open() {
				t.Fatal("no private release")
			}
			return do("activate", management.Selection{Candidate: s.Candidate.ID, Visibility: s.Mode, Omit: []int{0}})()
		},
	}
}

// A change waits for a job. One that takes too long stops the change, which
// has changed nothing, and jobs start again.
func TestChangeWaitsForCron(t *testing.T) {
	h := cronLab(t)
	job := h.job(t, "Reports", true)
	due := minute0
	for _, op := range []string{"update", "quiet", "restart", "activate", "stop"} {
		due = due.Add(time.Minute)
		if op == "activate" {
			s, e := h.recorded(h.site.Domain)
			must(t, e)
			applyDeployment(t, h.SiteManager, s, "launch", management.Selection{Digest: "sha256:" + strings.Repeat("e", 64)})
		}
		r, e := h.start(t, job, due, false)
		must(t, e)
		h.docker.deploy.started = nil
		before, _ := h.recorded(h.site.Domain)
		j, out := h.changes(t)[op]()
		now, _ := h.recorded(h.site.Domain)
		if out != (agent.Result{State: agent.Failed, Info: "job_running"}) || now.Revision != before.Revision || now.Stopped || len(h.engine.running()) != 1 || h.docker.deploy.started != nil || h.paused(t) {
			t.Fatal(op, out, now.Revision, h.engine.running(), h.docker.deploy.started, h.paused(t))
		}
		if got := h.Recover(j); got.State != agent.Failed {
			t.Fatal(op, got)
		}
		if op == "activate" {
			// No command ran, so the private release waits for the second try.
			if !now.Candidate.Open() || now.Candidate.ID != before.Candidate.ID {
				t.Fatalf("threw the private release away: %+v", now.Candidate)
			}
		} else if now.Candidate.Open() {
			applyDeployment(t, h.SiteManager, now, "discard", management.Selection{Candidate: now.Candidate.ID})
		}
		// The same change with a job that ends in time.
		time.AfterFunc(60*time.Millisecond, func() { h.engine.end(r.ID, 0) })
		if _, out = h.changes(t)[op](); out.State != agent.Success || h.paused(t) {
			t.Fatal(op, out)
		}
		if op == "stop" {
			if _, out = h.changes(t)["start"](); out.State != agent.Success {
				t.Fatal(out)
			}
		}
	}
}

// The agent can be killed while Put it online waits for a job.
func TestKilledActivationKeepsRelease(t *testing.T) {
	h := cronLab(t)
	job := h.job(t, "Reports", true)
	s := applyDeployment(t, h.SiteManager, h.site, "launch", management.Selection{Digest: secondDigest})
	run, e := h.start(t, job, minute0, false)
	must(t, e)
	in := management.Selection{Candidate: s.Candidate.ID, Visibility: s.Mode, Omit: []int{0}}
	j, r := reviewDeployment(t, h.SiteManager, s, "activate", in)
	connect := h.connect
	h.connect = func() (candidateEngine, error) {
		if h.paused(t) {
			panic("killed")
		}
		return connect()
	}
	h.killed(t, j, r)
	h.connect = connect
	out := h.Recover(j)
	now, e := h.recorded(s.Domain)
	must(t, e)
	if out.State != agent.Failed || now.Candidate.ID != s.Candidate.ID || now.Candidate.Step != "ready" || h.docker.deploy.started != nil {
		t.Fatal(out, now.Candidate, h.docker.deploy.started)
	}
	h.engine.end(run.ID, 0)
	if s = applyDeployment(t, h.SiteManager, s, "activate", in); len(h.docker.deploy.started) != 2 || h.paused(t) {
		t.Fatal(s.Revision, h.docker.deploy.started, h.paused(t))
	}
}

func TestRollbackStopsCron(t *testing.T) {
	h := cronLab(t)
	job := h.job(t, "Reports", true)
	if _, out := h.changes(t)["quiet"](); out.State != agent.Success {
		t.Fatal(out)
	}
	_, e := h.start(t, job, minute0, false)
	must(t, e)
	cronWait = 5 * time.Second
	begin := time.Now()
	now, _ := h.recorded(h.site.Domain)
	must(t, h.Rollback(t.Context(), now.Domain, now.Revision))
	if time.Since(begin) > 4*time.Second {
		t.Fatal(time.Since(begin))
	}
	if got := h.history(t, job); got != "stopped rollback" || h.paused(t) {
		t.Fatal(got, h.paused(t))
	}
}

// Nothing starts while the migration, the commands or the switch run.
func TestNoCronDuringDeployment(t *testing.T) {
	h := cronLab(t)
	job := h.job(t, "Reports", true)
	due, tried := minute0, 0
	h.docker.deploy.did = func(string) engine.CommandResult {
		due, tried = due.Add(time.Minute), tried+1
		if r, e := h.start(t, job, due, false); e != nil || r.State != "skipped" || r.Reason != "deployment" {
			t.Error(r, e)
		}
		return ended(0)
	}
	if _, out := h.changes(t)["update"](); out.State != agent.Success || tried != 3 || len(h.engine.started) != 0 || h.paused(t) {
		t.Fatal(out, tried, h.paused(t))
	}
	if r, e := h.start(t, job, due.Add(time.Minute), false); e != nil || r.State != "running" {
		t.Fatal(r, e)
	}
}

// switchWatch looks at the jobs at the moment the visitors move.
type switchWatch struct {
	*testRoutes
	look func()
}

func (r *switchWatch) Install(ctx context.Context, before, after routing.Config, recovering bool) error {
	r.look()
	return r.testRoutes.Install(ctx, before, after, recovering)
}

// Many starts of six jobs, from eight programs, against one change of the site
// after the other. KS_CRON_STARTS=10000 takes two minutes. No job runs beside itself, beside a command of a
// deployment or during a switch, and at most four run at once.
func TestCronAgainstDeployments(t *testing.T) {
	starts := int64(1_000)
	if n, e := strconv.ParseInt(os.Getenv("KS_CRON_STARTS"), 10, 64); e == nil {
		starts = n
	}
	h := cronLab(t)
	cronWait, cronPoll = 5*time.Second, time.Millisecond
	quiet := func(when string) {
		if ids := h.engine.running(); len(ids) != 0 {
			t.Errorf("%d jobs run during %s", len(ids), when)
		}
	}
	h.router = &switchWatch{h.router.(*testRoutes), func() { quiet("a switch") }}
	h.docker.deploy.did = func(string) engine.CommandResult {
		quiet("a command")
		time.Sleep(time.Millisecond)
		quiet("a command")
		return ended(0)
	}
	var jobs []string
	for i := range 6 {
		jobs = append(jobs, h.job(t, fmt.Sprint("Job ", i), true))
	}
	owner := map[string]string{}
	var lock sync.Mutex
	h.engine.seen = func(_ site.Site, run engine.CommandRun, _ site.Environment) {
		lock.Lock()
		defer lock.Unlock()
		ids := h.engine.running()
		if len(ids) >= cronSlots {
			t.Error("too many jobs", len(ids))
		}
		for _, id := range ids {
			if owner[id] == owner[run.ID] {
				t.Error("a job runs twice")
			}
		}
	}
	var next atomic.Int64
	var states sync.Map
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			for {
				n := next.Add(1)
				if n > starts {
					return
				}
				r := activity.Run{ID: uuid.NewString(), Job: jobs[n%6], Site: h.site.ID, Due: minute0.Add(time.Duration(n/12) * time.Minute), Manual: n%5 == 0}
				lock.Lock()
				owner[r.ID] = r.Job
				lock.Unlock()
				got, e := h.startCron(t.Context(), r)
				key := got.State + " " + got.Reason
				if e != nil {
					key = e.Error()
				}
				count, _ := states.LoadOrStore(key, new(atomic.Int64))
				count.(*atomic.Int64).Add(1)
				if e == nil && got.State == "running" {
					all.Go(func() {
						time.Sleep(time.Duration(n%7) * time.Millisecond)
						h.engine.end(r.ID, 0)
						if e := h.followCron(t.Context(), got); e != nil {
							t.Error(e)
						}
					})
				}
			}
		})
	}
	changes := 0
	for next.Load() < starts && !t.Failed() {
		for _, op := range []string{"update", "restart", "stop", "start", "quiet"} {
			if _, out := h.changes(t)[op](); out.State != agent.Success {
				t.Error(op, out)
			}
			changes++
		}
	}
	all.Wait()
	states.Range(func(k, v any) bool { t.Log(k, v.(*atomic.Int64).Load()); return true })
	t.Log(changes, "changes,", len(h.engine.started), "runs")
	if h.paused(t) || len(h.engine.jobs) != 0 {
		t.Fatal("left over", h.paused(t), len(h.engine.jobs))
	}
}

// The agent is killed between any two writes of a run. The same start never
// happens again, no container stays, and the job can start the next time.
func TestCronCrash(t *testing.T) {
	h := cronLab(t)
	job := h.job(t, "Reports", true)
	due := minute0
	for step, want := range map[string]string{
		"create": "interrupted", "start": "interrupted", "started": "running",
		"output": "failed", "remove": "failed", "stop": "running operator",
	} {
		due = due.Add(time.Minute)
		r := activity.Run{ID: uuid.NewString(), Job: job, Site: h.site.ID, Due: due}
		count := len(h.engine.started)
		h.engine.at = func(at string) {
			if at == step {
				panic("killed")
			}
		}
		killedIn(t, func() {
			got, e := h.startCron(t.Context(), r)
			must(t, e)
			if step == "stop" {
				_ = h.stopRun(t.Context(), h.engine, h.site, got, cronOperator)
			}
			h.engine.end(r.ID, 1)
			_ = h.followCron(t.Context(), got)
		})
		h.engine.at = nil
		if _, e := h.startCron(t.Context(), r); !errors.Is(e, activity.ErrRecorded) {
			t.Fatal(step, e)
		}
		// The next agent finds what is left, and any start does as well.
		open, e := h.openRuns(t.Context(), h.engine, "")
		must(t, e)
		if got, _, _ := strings.Cut(h.history(t, job), ","); got != want || len(open) != len(h.engine.running()) {
			t.Fatal(step, got, open)
		}
		for _, o := range open {
			time.AfterFunc(10*time.Millisecond, func() { h.engine.end(o.ID, 0) })
			must(t, h.followCron(t.Context(), o))
		}
		next, e := h.start(t, job, due.Add(30*time.Second), true)
		must(t, e)
		if next.State != "running" || len(h.engine.jobs) != 1 {
			t.Fatal(step, next, len(h.engine.jobs))
		}
		h.engine.end(next.ID, 0)
		must(t, h.followCron(t.Context(), next))
		if n := len(h.engine.started) - count; step != "create" && step != "start" && n != 2 || n > 2 {
			t.Fatal(step, "started", n)
		}
	}
	if got := h.history(t, job); strings.Count(got, "stopped operator") != 1 {
		t.Fatal(got)
	}
}

// A run that nobody watched has an end that Docker may have made up.
func TestCronAfterRestart(t *testing.T) {
	h := cronLab(t)
	job := h.job(t, "Reports", true)
	for code, want := range map[int]string{0: "ok", 1: "failed", 255: "interrupted", 137: "interrupted", 143: "interrupted"} {
		r, e := h.start(t, job, minute0.Add(time.Duration(code)*time.Minute), false)
		must(t, e)
		h.engine.end(r.ID, code)
		must(t, h.followCron(t.Context(), r))
		must(t, h.host.withActivity(func(a *activity.Store) error {
			if got, _, e := a.Run(r.ID); e != nil || got.State != want {
				t.Fatal(code, got, e)
			}
			return nil
		}))
	}
}

// A killed change leaves its pause until it is repaired, however many other
// changes the host sees, and never longer.
func TestPauseSurvivesCrash(t *testing.T) {
	for _, step := range []string{"create", "start", "wait", "ended", "remove"} {
		h := cronLab(t)
		job := h.job(t, "Reports", true)
		j, r := reviewDeployment(t, h.SiteManager, h.site, "update", deploying())
		h.docker.deploy.at = func(at, line string) {
			if at == step && line == migrateLine {
				panic("killed")
			}
		}
		h.killed(t, j, r)
		h.docker.deploy.at = nil
		if !h.paused(t) {
			t.Fatal(step, "not paused")
		}
		if step != "remove" {
			// Its record is open. Another change of the host does not help.
			must(t, h.withInventory(true, func(*inventory.Store, inventory.Server) error { return nil }))
			if got, e := h.start(t, job, minute0, false); e != nil || got.Reason != "deployment" {
				t.Fatal(step, got, e)
			}
		}
		if step == "wait" {
			// The migration goes on, and the next agent waits for it.
			if _, done := h.WaitLate(t.Context(), j); !done {
				t.Fatal("no result")
			}
		}
		if out := h.Recover(j); out.State != agent.Failed || h.paused(t) {
			t.Fatal(step, out, h.paused(t))
		}
		if got, e := h.start(t, job, minute0.Add(time.Minute), false); e != nil || got.State != "running" {
			t.Fatal(step, got, e)
		}
	}
}

// A switch that is cut off is repaired by the next program, which also lets
// the jobs go on.
func TestPauseAcrossSwitch(t *testing.T) {
	h := cronLab(t)
	h.job(t, "Reports", true)
	routes := h.router.(*testRoutes)
	h.router = &switchWatch{routes, func() { panic("killed") }}
	killedIn(t, func() { _ = h.Lifecycle(t.Context(), h.site.Domain, "restart", 0) })
	h.router = routes
	must(t, h.withInventory(true, func(*inventory.Store, inventory.Server) error { return nil }))
	if !h.paused(t) {
		t.Fatal("not paused")
	}
	must(t, h.Reconcile(t.Context()))
	if h.paused(t) {
		t.Fatal("still paused")
	}
}

// The other two ways to another version wait as well.
func TestPromotionWaitsForCron(t *testing.T) {
	h, prod, st := stagedLab(t)
	c := cronLabOn(t, h, prod)
	job := c.job(t, "Reports", true)
	st = h.stageLaunch(t, st, secondDigest)
	applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	h.docker.deploy.started = nil
	r, e := c.start(t, job, minute0, false)
	must(t, e)
	promote := func() agent.Result {
		j, r := reviewDeployment(t, h.SiteManager, prod, "stage-promote", management.Selection{})
		out := h.Execute(t.Context(), j, r, func() bool { return true })
		if c.paused(t) {
			t.Fatal("still paused")
		}
		return out
	}
	if out := promote(); out != (agent.Result{State: agent.Failed, Info: "job_running"}) || h.docker.deploy.started != nil || len(c.engine.running()) != 1 {
		t.Fatal(out, h.docker.deploy.started)
	}
	if now, _ := h.recorded(prod.Domain); now.Candidate.Open() || now.Revision != prod.Revision {
		t.Fatal(now)
	}
	time.AfterFunc(50*time.Millisecond, func() { c.engine.end(r.ID, 0) })
	if out := promote(); out.State != agent.Success || len(h.docker.deploy.started) != 3 {
		t.Fatal(out, h.docker.deploy.started)
	}
}

func TestMainNameWaitsForCron(t *testing.T) {
	h, lab, before := moveLab(t)
	c := cronLabOn(t, h, before)
	job := c.job(t, "Reports", true)
	r, e := c.start(t, job, minute0, false)
	must(t, e)
	file := lab.file
	if _, out := lab.send(t, h.SiteManager, before, management.ChangeMainName, named("", newMain)); out != (agent.Result{State: agent.Failed, Info: "job_running"}) || c.paused(t) {
		t.Fatal(out, c.paused(t))
	}
	h.notMoved(t, before, lab, file)
	time.AfterFunc(50*time.Millisecond, func() { c.engine.end(r.ID, 0) })
	before = byID(t, h.SiteManager, before.ID)
	lab.done(t, h.SiteManager, before, management.ChangeMainName, named("", newMain))
	h.moved(t, before, lab)
	if c.paused(t) || c.history(t, job) != "ok" {
		t.Fatal(c.paused(t), c.history(t, job))
	}
}

func TestCronState(t *testing.T) {
	done := func(code int) engine.CommandResult {
		return engine.CommandResult{State: engine.CommandDone, Code: code}
	}
	late := done(0)
	late.TimedOut = true
	for _, tc := range []struct {
		result engine.CommandResult
		seen   bool
		want   string
	}{
		{done(0), false, "ok"},
		{late, true, "timed_out"},
		{done(3), true, "failed"},
		{done(3), false, "failed"},
		// Nobody watched, so a stop of Docker may have ended it.
		{done(137), false, "interrupted"},
		{done(137), true, "failed"},
		{engine.CommandResult{State: engine.CommandMissing, Code: -1}, true, "interrupted"},
	} {
		if got := cronState(tc.result, tc.seen); got != tc.want {
			t.Error(got, tc)
		}
	}
}
