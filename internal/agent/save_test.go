// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
)

func (f *actionFixture) OpenReleases(ids []string) (map[string]bool, error) {
	open := map[string]bool{}
	for _, id := range ids {
		if f.open[id] {
			open[id] = true
		}
	}
	return open, f.openErr
}

// saveVariable reviews, confirms and submits one change.
func (l *authLab) saveVariable(r management.Request, name, want string) management.Response {
	l.t.Helper()
	fields := fmt.Sprintf(`"name":"%s","kind":"secret","mode":"add","restart":true`, name)
	r.Action, r.Key, r.Body = "env-set_preview", "", []byte(`{`+fields+`,"value":"x"}`)
	p := l.check(r, "deployment_preview").Deployment
	v, key := r, uuid.NewString()
	v.Action, v.Target, v.Body, v.Key = "reauth", "", nil, key
	v.Verification = &management.Verification{Environment: r.Target, Operation: "env-set", Plan: testDigest}
	v.Password = []byte(testPassword)
	l.check(v, "verified")
	r.Action, r.Key = "env-set", key
	// A deployment that ended after the review only changed the revision.
	r.Body = []byte(fmt.Sprintf(`{%s,"draftId":"%s","planDigest":"%s","expectedRevision":2}`, fields, p.Draft, testDigest))
	return l.check(r, want)
}

func activateBody(r management.Request) management.Request {
	r.Action, r.Key = "activate", uuid.NewString()
	r.Body = []byte(fmt.Sprintf(`{"candidateId":"%s","visibility":"local","expectedRevision":3,"planDigest":"%s"}`, uuid.NewString(), testDigest))
	return r
}

func TestVariableWaitsForDeployment(t *testing.T) {
	l, h, r := actionLab(t)
	h.open = map[string]bool{r.Target: true}
	id := l.saveVariable(r, "ONE", "accepted").Submission.JobID
	queued, e := l.s.lookup(id)
	must(t, e)
	reader := &saveHost{readHost: &readHost{binding: queued.Binding}}
	read := func() *management.JobStatus {
		t.Helper()
		j, e := l.queue.managementJob(t.Context(), reader, person(t, l.s), id)
		must(t, e)
		return j
	}
	waits := func() {
		t.Helper()
		if j := read(); j.State != "queued" || j.WaitCode != "deployment" || !j.CanCancel || j.BlocksLaterChanges || !reader.restart {
			t.Fatal(j, reader.restart)
		}
		if j, e := l.queue.lookup(id); e != nil || j.WaitReason != "waiting for the deployment of one.test to finish" {
			t.Fatal(j.WaitReason, e)
		}
	}
	waits()
	if did, e := l.queue.runOne(); did || e != nil {
		t.Fatal("did not wait", did, e)
	}
	// One change waits, not a list of them.
	l.saveVariable(r, "TWO", "change_pending")

	// Everything else goes ahead of it, first of all what ends the deployment.
	var ran []string
	h.execute = func(_ context.Context, j Job, _ Request, start func() bool) Result {
		if !start() {
			t.Fatal("not started")
		}
		ran = append(ran, j.Operation)
		return Result{Success, "complete"}
	}
	l.check(activateBody(r), "accepted")
	waits()
	run(t, l.queue)
	whole := request("backup")
	whole.Domain, whole.ExpectedRevision = "", 0
	_, e = l.queue.Submit(whole)
	must(t, e)
	run(t, l.queue)
	if did, e := l.queue.runOne(); did || e != nil {
		t.Fatal("did not wait", did, e)
	}
	// An unreadable inventory proves nothing about the deployment.
	h.open, h.openErr = nil, context.DeadlineExceeded
	waits()
	h.openErr = nil
	if j := read(); j.WaitCode != "none" || !j.BlocksLaterChanges {
		t.Fatal(j)
	}
	l.check(activateBody(r), "change_pending")
	run(t, l.queue)
	state(t, l.queue, id, Success)
	if !slices.Equal(ran, []string{"activate", "backup", "env-set"}) {
		t.Fatal(ran)
	}
}

func TestVariableDuringUpdate(t *testing.T) {
	l, h, r := actionLab(t)
	update := l.check(updateBody(r), "accepted").Submission.JobID
	id := l.saveVariable(r, "ONE", "accepted").Submission.JobID
	reason := func(want string) {
		t.Helper()
		if j, e := l.queue.lookup(id); e != nil || j.WaitReason != want {
			t.Fatal(j.WaitReason, e)
		}
	}
	reason("waiting for the deployment of one.test to finish")
	ok, e := l.s.claimData(t.Context(), update, "update")
	if must(t, e); !ok {
		t.Fatal("claim")
	}
	reason("waiting for the deployment of one.test to finish")
	must(t, l.s.finish(update, Result{Success, "complete"}))
	reason("ready for dispatch")
	// The host saw a private release that opened a moment ago.
	h.execute = func(context.Context, Job, Request, func() bool) Result { return Result{State: "waiting"} }
	run(t, l.queue)
	state(t, l.queue, id, "queued")
	// Withdrawn access ends it while it waits.
	must(t, l.admin.Revoke(t.Context(), ""))
	state(t, l.queue, id, Cancelled)

	// Any other pending change of the site still refuses it.
	l, _, r = actionLab(t)
	restart := r
	restart.Action, restart.Key = "restart", uuid.NewString()
	restart.Body = []byte(fmt.Sprintf(`{"expectedRevision":3,"planDigest":"%s"}`, testDigest))
	l.check(restart, "accepted")
	l.saveVariable(r, "ONE", "change_pending")
}

type saveHost struct {
	*readHost
	restart  bool
	code     string
	revision int64
}

func (h *saveHost) ManagementSave(_ context.Context, _ string, restart bool, _, code string) ([]management.Stage, int64, error) {
	h.restart, h.code = restart, code
	return []management.Stage{{ID: "save", State: "done"}}, h.revision, nil
}

func TestVariableJobRead(t *testing.T) {
	l, _, r := actionLab(t)
	id := l.saveVariable(r, "ONE", "accepted").Submission.JobID
	queued, e := l.s.lookup(id)
	must(t, e)
	h := &saveHost{readHost: &readHost{binding: queued.Binding}}
	for _, tc := range []struct {
		out      Result
		code     string
		revision int64
	}{
		{Result{Failed, "restart_failed"}, "restart_failed", 0},
		{Result{Failed, "deployment_required"}, "deployment_required", 0},
		{Result{Failed, "scheduler_drain_pending"}, "scheduler_drain_pending", 0},
		{Result{Success, "complete"}, "completed", 7},
		{Result{Switched, "switched"}, "review_required", 7},
	} {
		h.revision = tc.revision
		_, e = l.s.db.Exec("UPDATE requests SET state=?,result=?,finished=?,payload=NULL WHERE id=?", tc.out.State, tc.out.Info, now(), id)
		must(t, e)
		_, e = l.s.db.Exec("UPDATE api_actions SET state=?,outcome=? WHERE job=?", tc.out.State, tc.out.Info, id)
		must(t, e)
		j, e := l.queue.managementJob(t.Context(), h, person(t, l.s), id)
		must(t, e)
		if j.ResultCode != tc.code || j.CommittedRevision != tc.revision || len(j.Stages) != 1 || h.restart || (len(j.PendingFollowUps) > 0) != (tc.out.State == Switched) {
			t.Fatal(tc, j)
		}
	}
}

// A change that waits takes none of the two places for running work.
func TestWaitingVariableAdmission(t *testing.T) {
	l := newScopes(t)
	l.add("env-set", l.first)
	l.add("env-set", l.second)
	if !l.delay("restart", l.stage) {
		t.Fatal("missed two running changes")
	}
	open := map[string]bool{l.first.Environment: true, l.second.Environment: true}
	tx, e := l.s.db.Begin()
	must(t, e)
	defer tx.Rollback()
	for op, b := range map[string]Binding{"restart": l.stage, "database-create": l.first} {
		if n, e := actionDelay(t.Context(), tx, actionRow{Operation: op, Environment: &b.Environment}, b, open); e != nil || n != 0 {
			t.Fatal(op, n, e)
		}
	}
}

func TestVariableRestartInput(t *testing.T) {
	const body = `{"name":"ONE"%s}`
	for extra, ok := range map[string]bool{"": true, `,"restart":true`: true, `,"restart":false`: false, `,"restart":1`: false} {
		in, valid := management.ParseDeployment("env-unset_preview", []byte(fmt.Sprintf(body, extra)))
		if valid != ok || valid && in.Restart != (extra != "") {
			t.Fatal(extra, valid)
		}
		if raw, _ := json.Marshal(in.Selection); valid && string(raw) != fmt.Sprintf(body, extra) {
			t.Fatal(string(raw))
		}
	}
	if _, ok := management.ParseDeployment("restart_preview", []byte(`{"restart":true}`)); ok {
		t.Fatal("accepted for another change")
	}
}
