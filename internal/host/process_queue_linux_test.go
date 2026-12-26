// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
)

func TestDashboardProcessQueue(t *testing.T) {
	requireBackupLab(t)
	processQueue(t, func(SiteManager, string, []string) {})
}
func TestDashboardProcessOutcomes(t *testing.T) {
	requireBackupLab(t)
	processQueue(t, nil)
}
func processQueue(t *testing.T, offline func(SiteManager, string, []string)) {
	m, s, d := runtimeFixture(t)
	ctx := t.Context()
	q, call, token, submit := stageSession(t, m)
	a := agentLab{t, filepath.Join(m.host.run, "process.sock")}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- q.Serve(run, a.path) }()
	for range 200 {
		if _, e := os.Stat(a.path); e == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if offline == nil {
		defer func() { cancel(); must(t, <-done); must(t, q.Close()) }()
		perform := func(op string, in management.Selection, state, code string) {
			t.Helper()
			id, _ := submit(op, s, in)
			a.wait(id, state)
			job := call(ctx, management.Request{Host: stageAuthority, Action: "job", Session: token, Target: id})
			if job.Job == nil || job.Job.ResultCode != code {
				t.Fatal(op, job.Job, code)
			}
		}
		in := management.Selection{Group: "imports", Definition: "app-worker-v1", Replicas: 4, Drain: 1}
		id, _ := submit("worker-enable", s, in)
		a.wait(id, agent.Success)
		d.stuck["imports/4"] = true
		for _, n := range []int{3, 1} {
			want := agent.Failed
			if n == 1 {
				want = agent.Success
			}
			perform("worker-scale", management.Selection{Group: "imports", Replicas: n}, want, "drain_pending")
			g, e := m.WorkerGroup(ctx, s.Domain, "imports")
			must(t, e)
			if g.Desired != n || g.Draining != 1 {
				t.Fatal(g)
			}
		}
		perform("worker-disable", management.Selection{Group: "imports"}, agent.Failed, "drain_pending")
		for _, op := range []string{"worker-disable", "worker-enable"} {
			if _, _, e := m.ManagementDeployment(ctx, s.ID, op, in); e != agent.Refusal("drain_pending") {
				t.Fatal(op, e)
			}
		}
		delete(d.stuck, "imports/4")
		d.fail = "jobs/1"
		in.Group = "jobs"
		in.Replicas = 1
		perform("worker-enable", in, agent.Failed, "start_failed")
		perform("scheduler-enable", management.Selection{Definition: "app-scheduler-v1", Drain: 5}, agent.Failed, "start_failed")
		return
	}
	var ids []string
	var replay []management.Request
	secret := uuid.NewString()
	perform := func(op string, in management.Selection) {
		t.Helper()
		id, r := submit(op, s, in)
		if bytes.Contains(r.Body, []byte(secret)) {
			t.Fatal("secret in submit")
		}
		a.wait(id, agent.Success)
		ids = append(ids, id)
		replay = append(replay, r)
		job := call(ctx, management.Request{Host: stageAuthority, Action: "job", Session: token, Target: id})
		if job.Job == nil || job.Job.Operation != op {
			t.Fatal(op, job.Code, job.Job)
		}
		raw, _ := json.Marshal(job)
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("secret in response")
		}
		var e error
		s, e = m.recorded(s.Domain)
		must(t, e)
	}
	perform("worker-enable", management.Selection{Group: "imports", Definition: "app-worker-v1", Replicas: 1, Drain: 30})
	perform("scheduler-enable", management.Selection{Definition: "app-scheduler-v1", Drain: 30})
	perform("worker-scale", management.Selection{Group: "imports", Replicas: 2})
	perform("worker-disable", management.Selection{Group: "imports"})
	perform("scheduler-disable", management.Selection{})
	perform("env-set", management.Selection{Name: "PASSWORD", Value: &secret, Kind: "secret", Mode: "add"})
	perform("env-unset", management.Selection{Name: "PASSWORD"})
	perform("uploads-enable", management.Selection{})
	perform("worker-enable", management.Selection{Group: "default", Definition: "laravel-queue-v1", Replicas: 2, Drain: 8, Queues: "high,default"})
	before := replicas(t, m)
	a.call("pause", "", nil)
	cancel()
	must(t, <-done)
	must(t, q.Close())
	queue := filepath.Join(m.host.data, "queue.db")
	for _, file := range []string{queue, m.host.database()} {
		if bytes.Contains(read(t, file), []byte(secret)) {
			t.Fatal("plaintext persisted")
		}
	}
	offline(m, token, ids)
	q, e := agent.Open(queue, read(t, m.host.key()), m)
	must(t, e)
	defer q.Close()
	call, _ = q.Management(func() string { return stageAuthority })
	for i, r := range replay {
		out := call(ctx, r)
		if out.Code != "replayed" || out.Submission.JobID != ids[i] {
			t.Fatal(r.Action, out.Code)
		}
		if r.Action == "env-set" {
			r.Action = "env-set_lookup"
			r.Body = []byte("{}")
			if out = call(ctx, r); out.Code != "replayed" || out.Submission.JobID != ids[i] {
				t.Fatal("lookup", out.Code)
			}
			r.Target = uuid.NewString()
			if out = call(ctx, r); out.Code != "not_found" {
				t.Fatal("foreign lookup", out.Code)
			}
		}
	}
	after, e := m.recorded(s.Domain)
	must(t, e)
	if after.Config != s.Config || !after.Uploads || replicas(t, m)[0].Generation != before[0].Generation {
		t.Fatal("return changed data")
	}
}

// Follow the refusal through the request journal, queue and redacted read.
// In particular a stop must keep its hold without losing the reason.
func TestDashboardSchedulerResults(t *testing.T) {
	requireBackupLab(t)
	for _, op := range []string{"activate", "stop"} {
		t.Run(op, func(t *testing.T) {
			m, s, d := runtimeFixture(t)
			s = applyDeployment(t, m, s, "scheduler-enable", management.Selection{Definition: "laravel-scheduler-v1", Drain: 1})
			in := management.Selection{}
			state := agent.Review
			if op == "activate" {
				s = applyDeployment(t, m, s, "launch", management.Selection{Digest: "sha256:" + strings.Repeat("b", 64)})
				in = management.Selection{Candidate: s.Candidate.ID, Visibility: "local"}
				state = agent.Failed
			}
			d.stuck["/0"] = true
			q, call, token, submit := stageSession(t, m)
			a := agentLab{t, filepath.Join(m.host.run, "scheduler.sock")}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- q.Serve(ctx, a.path) }()
			defer func() { cancel(); must(t, <-done); must(t, q.Close()) }()
			for range 200 {
				if _, e := os.Stat(a.path); e == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			id, _ := submit(op, s, in)
			a.wait(id, state)
			got := call(ctx, management.Request{Host: stageAuthority, Action: "job", Session: token, Target: id})
			if got.Job == nil || got.Job.ResultCode != "scheduler_drain_pending" || got.Job.State != state {
				t.Fatal(got.Code, got.Job)
			}
		})
	}
}
