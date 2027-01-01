// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
)

const updateImage = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func updateBody(r management.Request) management.Request {
	r.Action = "update"
	r.Body = []byte(fmt.Sprintf(`{"digest":"%s","backup":true,"expectedRevision":3,"planDigest":"%s"}`, updateImage, testDigest))
	return r
}

// One update runs in its own lane. A rollback never waits for it, and other
// changes to the same site do.
func TestUpdateLane(t *testing.T) {
	l := newScopes(t)
	a := l.add("update", l.first)
	if ok, e := changed(l.s.db.Exec(claimWaiting, a.Job)); e != nil || ok {
		t.Fatal("update entered the ordinary lane", e)
	}
	if j, e := l.s.next(blockers{}); e == nil {
		t.Fatal("ordinary dispatcher selected the update", j.ID)
	}
	l.claim(a, true)
	must(t, checkActions(l.s))
	l.claim(a, false)
	assertCount(t, l.s.db, 1, "requests WHERE state='background' AND step='update'")
	if _, e := l.queue.Cancel(a.Job); e == nil {
		t.Fatal("cancelled after claim")
	}
	second := l.add("update", l.second)
	l.wait(second, nil, "executor busy")
	l.claim(second, false)
	l.wait(l.add("restart", l.first), nil, "earlier job")
	l.wait(l.add("restart", l.second), nil, "earlier job "+second.Job)
	r := l.add("rollback", l.second)
	l.wait(r, nil, "ready")
	l.waitClaim(r.Job, true)
	// A verification reads archives only and has nothing to wait for.
	l.claim(l.add("site-verify", l.second), true)
	must(t, l.s.finish(a.Job, Result{Switched, "switched"}))
	l.claim(second, true)
}

// The update releases the queue while it runs, so a rollback of another site
// starts and finishes in between.
func TestRollbackDuringUpdate(t *testing.T) {
	l, h, r := actionLab(t)
	id := l.check(updateBody(r), "accepted").Submission.JobID
	entered, resume, rolled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	h.execute = func(_ context.Context, j Job, _ Request, start func() bool) Result {
		if !start() {
			return Result{State: "waiting"}
		}
		if j.Operation == "rollback" {
			close(rolled)
			return Result{Success, "complete"}
		}
		close(entered)
		<-resume
		return Result{Success, "complete"}
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- l.queue.run(ctx) }()
	defer func() { stop(); must(t, <-done) }()
	wait := func(ch chan struct{}, what string) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatal(what)
		}
	}
	wait(entered, "update not started")
	urgent := request("rollback")
	urgent.Domain = "other.test"
	_, e := l.queue.Submit(urgent)
	must(t, e)
	wait(rolled, "rollback waited for the update")
	j, e := l.queue.lookup(id)
	must(t, e)
	if j.State != background {
		t.Fatal(j.State)
	}
	close(resume)
	for range 500 {
		if j, e = l.queue.lookup(id); e == nil && j.State == Success {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(j.State, e)
}

// A second change to the same site is refused with its own reason. An urgent
// rollback and work that changes nothing are still accepted.
func TestSecondChangeRefused(t *testing.T) {
	l, _, r := actionLab(t)
	l.check(updateBody(r), "accepted")
	again := updateBody(r)
	again.Key = "5a2ff3d0-3f41-4c0b-9a39-3d1f7c2f6a11"
	l.check(again, "change_pending")
}

// An interrupted update keeps the exact result the host proved.
func TestUpdateRecovery(t *testing.T) {
	for _, want := range []Result{{Failed, "ready_to_continue"}, {Failed, "nothing switched"}, {Switched, "switched"}, {Review, "interrupted"}} {
		l, h, r := actionLab(t)
		id := l.check(updateBody(r), "accepted").Submission.JobID
		if ok, e := l.s.claimData(t.Context(), id, "update"); e != nil || !ok {
			t.Fatal("claim", e)
		}
		h.recovered = want
		must(t, l.queue.recover())
		state(t, l.queue, id, want.State)
	}
}

type stageHost struct {
	kept []management.KeptWarning
	*readHost
	asked   []any
	release string
	migrate bool
}

func (h *stageHost) ManagementJobBackup(string) (management.KeptWarnings, error) {
	return management.KeptWarnings{Kept: h.kept, KeptMore: len(h.kept)}, nil
}

func (h *stageHost) ManagementUpdate(_ context.Context, id string, planned management.Selection, state, code string) ([]management.Stage, string, string, error) {
	h.asked = []any{id, planned.Backup, state, code, planned.Migrate}
	stages := []management.Stage{{ID: "switch", State: "failed", Code: code}}
	if h.migrate {
		stages = append([]management.Stage{{ID: "migrate", State: "done"}}, stages...)
	}
	return stages, "continue", h.release, nil
}
func (h *stageHost) ManagementSafety(context.Context, string) (string, error) { return h.release, nil }

// The progress page reads one job. It gets the stages, the reason for
// waiting and what the operator can do next.
func TestUpdateJobRead(t *testing.T) {
	l, _, r := actionLab(t)
	id := l.check(updateBody(r), "accepted").Submission.JobID
	queued, e := l.s.lookup(id)
	must(t, e)
	h := &stageHost{readHost: &readHost{binding: queued.Binding}, release: uuid.NewString()}
	read := func() *management.JobStatus {
		t.Helper()
		j, e := l.queue.managementJob(t.Context(), h, person(t, l.s), id)
		must(t, e)
		return j
	}
	j := read()
	if j.Operation != "update" || j.WaitCode != "none" || !j.CanCancel || !j.BlocksLaterChanges || len(j.Stages) != 1 || h.asked[1] != true || h.asked[2] != "queued" {
		t.Fatal(j, h.asked)
	}
	urgent := request("rollback")
	urgent.Domain = "other.test"
	other, e := l.queue.Submit(urgent)
	must(t, e)
	_, e = l.s.db.Exec("UPDATE requests SET state='running' WHERE id=?", other.ID)
	must(t, e)
	if j = read(); j.WaitCode != "another_site" {
		t.Fatal(j.WaitCode)
	}
	l.queue.paused = true
	if j = read(); j.WaitCode != "paused" {
		t.Fatal(j.WaitCode)
	}
	l.queue.paused = false
	ok, e := l.s.claimData(t.Context(), id, "update")
	if must(t, e); !ok {
		t.Fatal("claim")
	}
	if j = read(); j.State != "running" || !j.BlocksLaterChanges || j.CommittedRevision != 0 {
		t.Fatal(j)
	}
	for _, tc := range []struct {
		out      Result
		code     string
		revision int64
	}{
		{Result{Failed, "ready_to_continue"}, "ready_to_continue", 0},
		{Result{Failed, "scheduler_drain_pending"}, "scheduler_drain_pending", 0},
		{Result{Failed, "worker_drain_pending"}, "worker_drain_pending", 0},
		{Result{Failed, "image_pull_failed"}, "image_pull_failed", 0},
		{Result{Failed, "nothing switched"}, "failed", 0},
		{Result{Success, ""}, "completed", j.Revision + 1},
		{Result{Switched, "switched"}, "review_required", j.Revision + 1},
	} {
		_, e = l.s.db.Exec("UPDATE requests SET state=?,result=?,finished=?,payload=NULL WHERE id=?", tc.out.State, tc.out.Info, now(), id)
		must(t, e)
		_, e = l.s.db.Exec("UPDATE api_actions SET state=?,outcome=? WHERE job=?", tc.out.State, tc.out.Info, id)
		must(t, e)
		if j = read(); j.ResultCode != tc.code || j.CommittedRevision != tc.revision || j.Next != "continue" || j.CandidateID != h.release {
			t.Fatal(tc, j)
		}
	}
}

func TestSiteActivity(t *testing.T) {
	l, _, r := actionLab(t)
	id := l.check(updateBody(r), "accepted").Submission.JobID
	for range 5 {
		urgent := request("rollback")
		urgent.Domain = "other.test"
		_, e := l.queue.Submit(urgent)
		must(t, e)
	}
	queued, e := l.s.lookup(id)
	must(t, e)
	h := &readHost{binding: queued.Binding}
	_, e = l.s.db.Exec("UPDATE requests SET binding=json_set(binding,'$.Environment',?) WHERE operation='rollback'", uuid.NewString())
	must(t, e)
	page, e := l.queue.siteActivity(t.Context(), h, r.Target)
	must(t, e)
	if len(page.Items) != 1 || page.Items[0].Operation != "update" || page.Items[0].EnvironmentID != r.Target {
		t.Fatal(page.Items)
	}
	_, e = l.s.db.Exec("UPDATE requests SET binding=(SELECT binding FROM requests WHERE operation='update')")
	must(t, e)
	page, e = l.queue.siteActivity(t.Context(), h, r.Target)
	must(t, e)
	if len(page.Items) != 4 || page.Items[0].Operation != "rollback" {
		t.Fatal(page.Items)
	}
}

// A promotion that stopped after its migration says so, why it stopped and
// which backup was made before.
func TestStoppedPromotionRead(t *testing.T) {
	l, f, r := actionLab(t)
	l.queue.host = &pairedFixture{f}
	r.Action = "stage-promote"
	r.Body = []byte(`{"schemaUnchanged":true,"typedDomain":"one.test","expectedRevision":3,"planDigest":"` + testDigest + `"}`)
	id := l.check(r, "accepted").Submission.JobID
	queued, e := l.s.lookup(id)
	must(t, e)
	h := &stageHost{readHost: &readHost{binding: queued.Binding}, release: uuid.NewString()}
	for _, c := range []struct{ state, result, code, cause, backup string }{
		{Failed, "migrated_not_switched", "migrated_not_switched", "", h.release},
		{Failed, "migrated_not_switched: capacity", "migrated_not_switched", "capacity", h.release},
		{Failed, "migrated_not_switched: credential_refused", "migrated_not_switched", "credential_refused", h.release},
		{Failed, "migrated_not_switched: folder_missing", "migrated_not_switched", "folder_missing", h.release},
		{Failed, "migrated_not_switched: something else", "migrated_not_switched", "", h.release},
		{Failed, "command_failed", "command_failed", "", h.release},
		{Failed, "migrated_not_switchedcapacity", "failed", "", h.release},
		{Review, "migrated_not_switched", "review_required", "", ""},
	} {
		_, e = l.s.db.Exec("UPDATE requests SET state=?,result=?,finished=?,payload=NULL WHERE id=?", c.state, c.result, now(), id)
		must(t, e)
		_, e = l.s.db.Exec("UPDATE api_actions SET state=?,outcome=? WHERE job=?", c.state, c.result, id)
		must(t, e)
		j, e := l.queue.managementJob(t.Context(), h, person(t, l.s), id)
		must(t, e)
		if j.ResultCode != c.code || j.Cause != c.cause || j.SafetyBackup != c.backup || j.CommittedRevision != 0 {
			t.Errorf("%+v: %+v", c, j)
		}
		// Its commands tell what ran. The stages are those of an update, in
		// another order, and would say that the migration is still to come.
		if j.Stages != nil || h.asked != nil {
			t.Error("a promotion has the stages of an update", j.Stages)
		}
	}
}

// An update that changes tables names the backup made for it.
func TestMigratingUpdateRead(t *testing.T) {
	l, _, r := actionLab(t)
	review := r
	review.Body = []byte(`{"digest":"` + updateImage + `","label":"2.0","backup":true,"migrate":true}`)
	review.Action, review.Key, review.Revision = "update_preview", "", nil
	p := l.check(review, "deployment_preview").Deployment
	if !slices.Equal(p.Requires, []string{"password"}) {
		t.Fatal(p.Requires)
	}
	r = updateBody(r)
	r.Body = []byte(`{"digest":"` + updateImage + `","label":"2.0","backup":true,"migrate":true,"expectedRevision":3,"planDigest":"` + testDigest + `"}`)
	l.check(r, "reauth_required")
	v := r
	v.Action, v.Target, v.Body, v.Revision = "reauth", "", nil, nil
	v.Verification = &management.Verification{Environment: r.Target, Operation: "update", Plan: testDigest}
	v.Password = []byte(testPassword)
	l.check(v, "verified")
	id := l.check(r, "accepted").Submission.JobID
	queued, e := l.s.lookup(id)
	must(t, e)
	h := &stageHost{readHost: &readHost{binding: queued.Binding}, release: uuid.NewString(), migrate: true}
	j, e := l.queue.managementJob(t.Context(), h, person(t, l.s), id)
	must(t, e)
	if h.asked[1] != true || h.asked[4] != true || j.SafetyBackup != h.release || j.Kept != nil {
		t.Fatal(h.asked, j.SafetyBackup, j.Kept)
	}
	h.kept = []management.KeptWarning{{Folder: "storage", Count: 3, NotSaved: 1, Changed: 2}}
	if j, e = l.queue.managementJob(t.Context(), h, person(t, l.s), id); e != nil || !reflect.DeepEqual(j.Kept, h.kept) || j.KeptMore != 1 {
		t.Fatal(j, e)
	}
	h.migrate = false
	if j, e = l.queue.managementJob(t.Context(), h, person(t, l.s), id); e != nil || j.SafetyBackup != "" {
		t.Fatal(j, e)
	}
}
