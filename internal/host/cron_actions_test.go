// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func cronForm(id, name, schedule, command string) management.Selection {
	return management.Selection{Cron: &management.CronInput{ID: id, Name: name, Schedule: schedule, Command: site.Command{Text: command, Limit: 90}, On: true}}
}

func (h *cronHost) jobs(t *testing.T) management.CronState {
	t.Helper()
	out, e := h.ManagementCron(t.Context(), h.site.ID)
	must(t, e)
	return out
}

func TestCronActions(t *testing.T) {
	h := cronLab(t)
	if state := h.jobs(t); state.Jobs == nil || len(state.Jobs) != 0 || state.Max != 20 || state.Upgrade != "" {
		t.Fatal(state)
	}
	h.docker.deploy.missing = "bin/console"
	in := cronForm("", "Reports", " 0  6 * * mon", `bin/console "two words"`)
	p, _, e := h.ManagementDeployment(t.Context(), h.site.ID, management.SaveCron, in)
	must(t, e)
	if !slices.Equal(management.Requires(p), []string{"password"}) || p.Cron.Schedule != "0 6 * * mon" || p.Cron.Template != "Custom" || len(p.Cron.Next) != 3 || !strings.HasSuffix(p.Cron.Next[0], "T06:00:00Z") ||
		len(p.Commands) != 1 || !p.Commands[0].Missing || !slices.Equal(p.Commands[0].Words, []string{"bin/console", "two words"}) || p.Commands[0].Limit != 90 {
		t.Fatalf("%+v %+v", p.Cron, p.Commands)
	}
	applyDeployment(t, h.SiteManager, h.site, management.SaveCron, in)
	state := h.jobs(t)
	j := state.Jobs[0]
	if len(state.Jobs) != 1 || j.Name != "Reports" || !j.On || !j.Approved || j.Running || j.Last != nil || !j.Command.Missing || j.Command.Limit != 90 || len(j.Next) != 3 {
		t.Fatalf("%+v", j)
	}
	h.docker.deploy.missing = ""
	// Two people changed the same job. The second one saw another job.
	change := cronForm(j.ID, "Reports", "*/5 * * * *", reportLine)
	first, a := reviewDeployment(t, h.SiteManager, h.site, management.SaveCron, change)
	second, b := reviewDeployment(t, h.SiteManager, h.site, management.PauseCron, management.Selection{CronJob: j.ID})
	if out := h.Execute(t.Context(), first, a, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	if out := h.Execute(t.Context(), second, b, func() bool { t.Fatal("started"); return true }); out.Info != "stale_plan" {
		t.Fatal(out)
	}
	if j = h.jobs(t).Jobs[0]; j.Template != "Every 5 minutes" || j.Command.Text != reportLine {
		t.Fatalf("%+v", j)
	}
	one := management.Selection{CronJob: j.ID}
	applyDeployment(t, h.SiteManager, h.site, management.PauseCron, one)
	if h.jobs(t).Jobs[0].On {
		t.Fatal("still on")
	}
	applyDeployment(t, h.SiteManager, h.site, management.ResumeCron, one)
	if !h.jobs(t).Jobs[0].On {
		t.Fatal("still off")
	}
	// After a restore only the password turns it on.
	labSQL(t, h.SiteManager, "UPDATE cron_jobs SET approved=0,enabled=0")
	if _, _, e = h.ManagementDeployment(t.Context(), h.site.ID, management.ResumeCron, one); !errors.Is(e, errCronUnapproved) || h.jobs(t).Jobs[0].Approved {
		t.Fatal(e)
	}
	if _, e = h.ManagementCronRun(t.Context(), h.site.ID, j.ID, uuid.NewString()); !errors.Is(e, errCronUnapproved) {
		t.Fatal(e)
	}
	applyDeployment(t, h.SiteManager, h.site, management.SaveCron, change)
	if j = h.jobs(t).Jobs[0]; !j.On || !j.Approved {
		t.Fatalf("%+v", j)
	}
	// A kill after the change finds it, one before finds nothing.
	job, r := reviewDeployment(t, h.SiteManager, h.site, management.PauseCron, one)
	h.Execute(t.Context(), job, r, func() bool { return true })
	labSQL(t, h.SiteManager, "UPDATE request_journal SET state='started',result='',finished_at=NULL WHERE id='"+job.ID+"'")
	if out := h.Recover(job); out != (agent.Result{State: agent.Success, Info: "complete"}) {
		t.Fatal(out)
	}
	if out := h.Recover(agent.Job{ID: uuid.NewString(), Operation: job.Operation, Domain: job.Domain, Binding: job.Binding}); out.Info != "refused before changes" {
		t.Fatal(out)
	}
}

func TestCronFormRefusals(t *testing.T) {
	h := cronLab(t)
	h.job(t, "Reports", true)
	review := func(op string, in management.Selection) error {
		_, _, e := h.ManagementDeployment(t.Context(), h.site.ID, op, in)
		return e
	}
	for field, in := range map[string]management.Selection{
		"schedule": cronForm("", "New", "61 * * * *", reportLine),
		"command":  cronForm("", "New", "* * * * *", "php 'open"),
		"name":     cronForm("", " New", "* * * * *", reportLine),
	} {
		if e := review(management.SaveCron, in); site.RefusedField(e) != field || !errors.Is(e, agent.Refusal("invalid")) {
			t.Error(field, e)
		}
	}
	long := cronForm("", "New", "* * * * *", reportLine)
	long.Cron.Command.Limit = 1441
	if e := review(management.SaveCron, long); site.RefusedField(e) != "command" {
		t.Error(e)
	}
	if e := review(management.SaveCron, cronForm("", "Reports", "* * * * *", reportLine)); site.RefusedField(e) != "name" || !errors.Is(e, errCronName) {
		t.Error(e)
	}
	for _, op := range []string{management.RemoveCron, management.PauseCron, management.ResumeCron} {
		if e := review(op, management.Selection{CronJob: uuid.NewString()}); !errors.Is(e, site.ErrMissing) {
			t.Error(op, e)
		}
	}
	if e := review(management.SaveCron, cronForm(uuid.NewString(), "New", "* * * * *", reportLine)); !errors.Is(e, site.ErrMissing) {
		t.Error(e)
	}
	for i := range 19 {
		h.job(t, fmt.Sprint("job ", i), false)
	}
	if e := review(management.SaveCron, cronForm("", "New", "* * * * *", reportLine)); !errors.Is(e, errCronLimit) {
		t.Error(e)
	}
}

func TestCronNeedsSchema(t *testing.T) {
	h := setupHostLab(t, 30)
	id := uuid.NewString()
	if _, out := h.run(t, id, "setup", laravelForm()); out.State != agent.Success {
		t.Fatal(out)
	}
	if _, _, e := h.ManagementDeployment(t.Context(), id, management.SaveCron, cronForm("", "New", "* * * * *", reportLine)); !errors.Is(e, errNeeds32) {
		t.Fatal(e)
	}
	if state, e := h.ManagementCron(t.Context(), id); e != nil || state.Upgrade != "keelstead inventory upgrade --to=32" || state.Jobs == nil {
		t.Fatal(state, e)
	}
	if _, e := h.ManagementCronRun(t.Context(), id, uuid.NewString(), uuid.NewString()); !errors.Is(e, errNeeds32) {
		t.Fatal(e)
	}
}

func TestCronRunNow(t *testing.T) {
	h := cronLab(t)
	job := h.job(t, "Reports", false)
	key := uuid.NewString()
	run := func(key string) management.CronRun {
		t.Helper()
		r, e := h.ManagementCronRun(t.Context(), h.site.ID, job, key)
		must(t, e)
		return r
	}
	if r := run(key); r.ID != key || r.State != "running" || !r.Manual || r.Start == "" || r.ExitCode != nil {
		t.Fatalf("%+v", r)
	}
	// The same request again, and another one.
	if r := run(key); r.State != "running" || len(h.engine.started) != 1 {
		t.Fatalf("%+v", r)
	}
	if r := run(uuid.NewString()); r.State != "skipped" || r.Reason != "overlap" {
		t.Fatalf("%+v", r)
	}
	// Removing waits for nobody, and nothing is lost.
	if _, _, e := h.ManagementDeployment(t.Context(), h.site.ID, management.RemoveCron, management.Selection{CronJob: job}); !errors.Is(e, errJobRunning) {
		t.Fatal(e)
	}
	if state := h.jobs(t); !state.Jobs[0].Running {
		t.Fatalf("%+v", state)
	}
	r, e := h.ManagementCronStop(t.Context(), h.site.ID, job)
	must(t, e)
	if r.ID != key || r.State != "stopped" || r.Reason != "operator" || r.Duration == nil {
		t.Fatalf("%+v", r)
	}
	if _, e = h.ManagementCronStop(t.Context(), h.site.ID, job); !errors.Is(e, errCronNotRunning) {
		t.Fatal(e)
	}
	// The server has no memory for longer than anybody waits for an answer.
	answer := cronAnswer
	cronAnswer = 20 * time.Millisecond
	defer func() { cronAnswer = answer }()
	h.engine.mu.Lock()
	h.engine.refuse = engine.ErrInsufficientMemory
	h.engine.mu.Unlock()
	key = uuid.NewString()
	if r = run(key); r.State != "waiting" || r.ID != key {
		t.Fatalf("%+v", r)
	}
	for limit := time.Now().Add(5 * time.Second); !strings.HasPrefix(h.history(t, job), "skipped busy"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(limit) {
			t.Fatal(h.history(t, job))
		}
	}
	// Another site's job is not this one's.
	if _, e = h.ManagementCronRun(t.Context(), h.site.ID, uuid.NewString(), key); !errors.Is(e, site.ErrMissing) {
		t.Fatal(e)
	}
}

func TestCronRemoval(t *testing.T) {
	h := cronLab(t)
	job, other := h.job(t, "Reports", true), h.job(t, "Other", true)
	for _, id := range []string{job, other} {
		r, e := h.start(t, id, minute0, false)
		must(t, e)
		h.engine.end(r.ID, 0)
		must(t, h.followCron(t.Context(), r))
	}
	in := management.Selection{CronJob: job}
	// It starts between the review and the change.
	j, req := reviewDeployment(t, h.SiteManager, h.site, management.RemoveCron, in)
	r, e := h.start(t, job, minute0.Add(time.Minute), false)
	must(t, e)
	if out := h.Execute(t.Context(), j, req, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "job_running"}) || len(h.jobs(t).Jobs) != 2 {
		t.Fatal(out)
	}
	h.engine.end(r.ID, 0)
	must(t, h.followCron(t.Context(), r))
	applyDeployment(t, h.SiteManager, h.site, management.RemoveCron, in)
	if h.history(t, job) != "" || h.history(t, other) != "ok" || len(h.jobs(t).Jobs) != 1 {
		t.Fatal(h.history(t, job), h.history(t, other))
	}
	if _, e = h.ManagementCronRuns(t.Context(), h.site.ID, job); !errors.Is(e, site.ErrMissing) {
		t.Fatal(e)
	}
	// A kill after the change leaves the history to the next agent.
	labSQL(t, h.SiteManager, "DELETE FROM cron_jobs")
	h.forgetLeftJobs(t.Context())
	if h.history(t, other) != "" {
		t.Fatal(h.history(t, other))
	}
}

func TestCronRunsAndLogs(t *testing.T) {
	h := cronLab(t)
	job := h.job(t, "Reports", true)
	at := time.Now().UTC().Truncate(24 * time.Hour).Add(-12 * time.Hour)
	must(t, h.host.withActivity(func(a *activity.Store) error {
		for i := range 3 {
			begin := at.Add(time.Duration(i/2) * time.Minute) // Two in the same second.
			r := activity.Run{ID: uuid.NewString(), Job: job, Site: h.site.ID, Due: at.Add(time.Duration(i) * time.Minute), Started: begin}
			must(t, a.BeginRun(r))
			must(t, a.SaveOutput(r.ID, h.site.ID, activity.Output{Body: fmt.Appendf(nil, "a%d\nb%d\n", i, i)}, time.Now()))
			must(t, a.EndRun(r.ID, "failed", "", 3, begin.Add(5*time.Second)))
		}
		return a.SkipRun(activity.Run{ID: uuid.NewString(), Job: job, Site: h.site.ID, Due: at.Add(5 * time.Minute)}, "offline", time.Now())
	}))
	runs, e := h.ManagementCronRuns(t.Context(), h.site.ID, job)
	must(t, e)
	if len(runs.Runs) != 4 || runs.Runs[0].State != "skipped" || runs.Runs[0].Duration != nil || runs.Runs[1].Output != "a2\nb2\n" || *runs.Runs[1].ExitCode != 3 || *runs.Runs[1].Duration != 5 {
		t.Fatalf("%+v", runs.Runs)
	}
	if s := h.jobs(t); !s.Jobs[0].Failing || s.Jobs[0].Last.State != "skipped" {
		t.Fatalf("%+v", s.Jobs[0])
	}
	list, e := h.ManagementList(t.Context(), "", 10)
	must(t, e)
	if i := slices.IndexFunc(list, func(s management.SiteItem) bool { return s.ID == h.site.ID }); i < 0 || !slices.Equal(list[i].CronFailing, []string{"Reports"}) {
		t.Fatalf("%+v", list)
	}
	// Every line once, whatever the size of the page.
	want := "a0 b0 X a1 b1 X a2 b2 X S"
	read := func(size int) string {
		var all []string
		for until := time.Now(); ; {
			page, before, e := h.ManagementCronLogs(t.Context(), h.site.ID, at.Add(-time.Hour), until, size)
			must(t, e)
			if len(page.Lines) == 0 || page.Truncated {
				t.Fatalf("%+v", page)
			}
			var lines []string
			for _, l := range page.Lines {
				text := strings.TrimPrefix(l.Text, "[Reports] ")
				text = strings.Replace(text, "failed with exit code 3 after 5s", "X", 1)
				lines = append(lines, strings.Replace(text, "skipped, Keelstead was not running", "S", 1))
			}
			all = append(lines, all...)
			if before.IsZero() {
				return strings.Join(all, " ")
			}
			until = before
		}
	}
	for _, size := range []int{1, 2, 3, 4, 100} {
		if got := read(size); got != want {
			t.Error(size, got)
		}
	}
}

// The scheduler of the application already runs schedule:run every minute.
func TestCronRunsTwice(t *testing.T) {
	h := cronLab(t)
	in := cronForm("", "Laravel", "* * * * *", "php artisan schedule:run")
	twice := func() bool {
		t.Helper()
		p, _, e := h.ManagementDeployment(t.Context(), h.site.ID, management.SaveCron, in)
		must(t, e)
		return p.Cron.RunsTwice
	}
	if !twice() {
		t.Fatal("no warning")
	}
	applyDeployment(t, h.SiteManager, h.site, management.SaveCron, in)
	if s := h.jobs(t); !s.Scheduler || !s.Jobs[0].RunsTwice {
		t.Fatalf("%+v", s)
	}
	applyDeployment(t, h.SiteManager, h.site, "scheduler-disable", management.Selection{})
	if s := h.jobs(t); s.Scheduler || s.Jobs[0].RunsTwice {
		t.Fatalf("%+v", s)
	}
}

func TestCronTerminal(t *testing.T) {
	h := cronLab(t)
	job := h.job(t, "Reports", true)
	ctx := t.Context()
	go func() {
		for len(h.engine.running()) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		h.engine.end(h.engine.running()[0], 4)
	}()
	r, e := h.RunCron(ctx, h.site.Domain, "Reports")
	must(t, e)
	if r.State != "failed" || *r.ExitCode != 4 || !strings.HasPrefix(CronSummary(r), "failed with exit code 4 after") {
		t.Fatalf("%+v", r)
	}
	must(t, h.SwitchCron(ctx, h.site.Domain, job, false))
	if h.jobs(t).Jobs[0].On {
		t.Fatal("still on")
	}
	if e = h.SwitchCron(ctx, h.site.Domain, "Other", true); e == nil || !strings.Contains(e.Error(), "Other") {
		t.Fatal(e)
	}
	labSQL(t, h.SiteManager, "UPDATE cron_jobs SET approved=0")
	if e = h.SwitchCron(ctx, h.site.Domain, "Reports", true); e == nil || !strings.Contains(e.Error(), "came from a backup") {
		t.Fatal(e)
	}
	// Nobody waits for it any more, and it goes on.
	labSQL(t, h.SiteManager, "UPDATE cron_jobs SET approved=1")
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if r, e = h.RunCron(short, h.site.Domain, "Reports"); e != nil || r.State != "running" || len(h.engine.running()) != 1 {
		t.Fatal(r, e)
	}
}
