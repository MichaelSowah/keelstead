// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// cronFixture remembers what it was asked, and answers with err.
type cronFixture struct {
	*actionFixture
	asked []string
	err   error
}

func (f *cronFixture) ask(words ...string) error {
	f.asked = append(f.asked, words...)
	return f.err
}
func (f *cronFixture) ManagementCron(_ context.Context, id string) (management.CronState, error) {
	return management.CronState{Jobs: []management.CronJob{{Name: "Reports"}}}, f.ask("jobs", id)
}
func (f *cronFixture) ManagementCronRuns(_ context.Context, id, job string) (management.CronRuns, error) {
	return management.CronRuns{Runs: []management.CronRun{{State: "ok"}}}, f.ask("runs", id, job)
}
func (f *cronFixture) ManagementCronRun(_ context.Context, id, job, run string) (management.CronRun, error) {
	return management.CronRun{ID: run, State: "running"}, f.ask("run", id, job, run)
}
func (f *cronFixture) ManagementCronStop(_ context.Context, id, job string) (management.CronRun, error) {
	return management.CronRun{ID: uuid.NewString(), State: "stopped"}, f.ask("stop", id, job)
}
func (f *cronFixture) ManagementCronLogs(_ context.Context, id string, _, _ time.Time, _ int) (management.LogPage, time.Time, error) {
	return management.LogPage{Status: "ok", Lines: []management.LogLine{{Stream: "cron", Text: "[Reports] done"}}}, time.Time{}, f.ask("logs", id)
}

func cronRequests(t *testing.T) (*authLab, *cronFixture, management.Request, string) {
	l, h, r := actionLab(t)
	f := &cronFixture{actionFixture: h}
	l.queue.host = f
	job := uuid.NewString()
	r.Action, r.Body = management.CronRunNow, []byte(`{"jobId":"`+job+`"}`)
	return l, f, r, job
}

// Run now and stop need the session and its token, and nothing else. They
// leave a line in the audit list and never a job in the queue.
func TestCronNow(t *testing.T) {
	l, f, r, job := cronRequests(t)
	for _, change := range []func(*management.Request){
		func(r *management.Request) { r.Key = "" },
		func(r *management.Request) { r.Body = []byte(`{"jobId":"x"}`) },
		func(r *management.Request) { r.Target = "x" },
		func(r *management.Request) { r.Password = []byte("x") },
	} {
		bad := r
		change(&bad)
		l.check(bad, "invalid")
	}
	bad := r
	bad.Proof = "other"
	l.check(bad, "csrf")
	bad = r
	bad.Session = "other"
	l.check(bad, "session")
	bad = r
	bad.Origin = ""
	l.check(bad, "origin")
	if f.asked != nil {
		t.Fatal(f.asked)
	}
	first := l.check(r, management.CronRunNow).CronRun
	if again := l.check(r, management.CronRunNow).CronRun; again.ID != first.ID {
		t.Fatal("the same request made another run")
	}
	other := r
	other.Key = uuid.NewString()
	if l.check(other, management.CronRunNow).CronRun.ID == first.ID {
		t.Fatal("another request got the old run")
	}
	stop := r
	stop.Action = management.CronStop
	l.check(stop, "invalid")
	stop.Key = ""
	l.check(stop, management.CronStop)
	if want := []string{"run", r.Target, job, first.ID}; !slices.Equal(f.asked[:4], want) || !slices.Equal(f.asked[12:], []string{"stop", r.Target, job}) {
		t.Fatal(f.asked)
	}
	for _, code := range []Refusal{"job_running", "not_online", "cron_unapproved", "not_running", "busy", "needs_32"} {
		f.err = code
		l.check(r, string(code))
	}
	f.err = site.ErrMissing
	l.check(r, "not_found")
	f.err = errors.New("private text")
	l.check(r, "unavailable")
	events, e := l.queue.store.auditEvents(t.Context(), everything, auditFilter{}, 25)
	must(t, e)
	raw, _ := json.Marshal(events)
	if bytes.Count(raw, []byte(`"cron.run"`)) != 3 || bytes.Count(raw, []byte(`"cron.stop"`)) != 1 {
		t.Fatal(string(raw))
	}
	var jobs int
	must(t, l.queue.store.db.QueryRow("SELECT count(*) FROM requests").Scan(&jobs))
	if jobs != 0 {
		t.Fatal("a job in the queue")
	}
}

// A purge is a run of the job that stands for the clear command of the site.
func TestPurgeNow(t *testing.T) {
	l, f, r, _ := cronRequests(t)
	r.Action, r.Body = management.CachePurge, []byte("{}")
	first := l.check(r, management.CachePurge).CronRun
	if again := l.check(r, management.CachePurge).CronRun; again.ID != first.ID || !slices.Equal(f.asked[:4], []string{"run", r.Target, management.PurgeJob(r.Target), first.ID}) {
		t.Fatal(f.asked)
	}
	bad := r
	bad.Key = ""
	l.check(bad, "invalid")
	bad = r
	bad.Proof = "other"
	l.check(bad, "csrf")
	f.err = Refusal("command_missing")
	l.check(r, "command_missing")
	events, e := l.queue.store.auditEvents(t.Context(), everything, auditFilter{}, 25)
	must(t, e)
	if raw, _ := json.Marshal(events); bytes.Count(raw, []byte(`"cache.purge"`)) != 2 {
		t.Fatal(string(raw))
	}
}

func TestCronReads(t *testing.T) {
	l, f, r, job := cronRequests(t)
	read := management.Request{Host: r.Host, Session: r.Session, Target: r.Target, Action: "cron"}
	if res := l.check(read, "cron"); len(res.Cron.Jobs) != 1 {
		t.Fatal(res.Cron)
	}
	read.Action, read.View = "cron_runs", job
	if res := l.check(read, "cron_runs"); len(res.CronRuns.Runs) != 1 || !slices.Equal(f.asked[2:], []string{"runs", r.Target, job}) {
		t.Fatal(res.CronRuns, f.asked)
	}
	read.View = "x"
	l.check(read, "invalid")
	read.Action, read.View = "logs", "today/100"+management.CronLogs
	if res := l.check(read, "logs"); len(res.Logs.Lines) != 1 || res.Logs.Lines[0].Stream != "cron" {
		t.Fatal(res.Logs)
	}
	f.err = site.ErrMissing
	read.Action, read.View = "cron", ""
	l.check(read, "not_found")
	read.Session = "other"
	l.check(read, "session")
}

// The command of a job is sealed in the queue and never in the audit list.
func TestSaveCronAdmission(t *testing.T) {
	l, _, r := actionLab(t)
	form := `{"cron":{"name":"Reports","schedule":"0 6 * * *","command":{"text":"php glueful reports:send","limit":60},"on":true}`
	r.Action, r.Body = "cron-save", []byte(form+`,"expectedRevision":3,"planDigest":"`+testDigest+`"}`)
	preview := r
	preview.Action, preview.Key, preview.Body = "cron-save_preview", "", []byte(form+"}")
	l.check(preview, "deployment_preview")
	l.check(r, "reauth_required")
	l.confirm(r, r.Target, "cron-save", testDigest)
	l.check(r, "accepted")
	events, e := l.queue.store.auditEvents(t.Context(), everything, auditFilter{}, 25)
	must(t, e)
	raw, _ := json.Marshal(events)
	if !bytes.Contains(raw, []byte("cron-save.accepted")) || bytes.Contains(raw, []byte("glueful")) {
		t.Fatal(string(raw))
	}
}

func TestSaveCacheAdmission(t *testing.T) {
	l, _, r := actionLab(t)
	form := `{"cache":{"state":"` + testDigest + `","engine":"Application","lifetime":"1 week","excluded":[],"command":{"text":"php artisan cache:clear","limit":5}}`
	r.Action, r.Body = "cache-save_preview", []byte(form+"}")
	submit := r
	r.Key = ""
	l.check(r, "deployment_preview")
	submit.Action, submit.Body = "cache-save", []byte(form+`,"expectedRevision":3,"planDigest":"`+testDigest+`"}`)
	l.check(submit, "accepted")
	var data []byte
	must(t, l.queue.store.db.QueryRow("SELECT payload FROM requests").Scan(&data))
	if bytes.Contains(data, []byte("artisan")) {
		t.Fatal("not sealed")
	}
}
