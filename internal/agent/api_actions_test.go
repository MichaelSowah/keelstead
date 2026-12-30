// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type actionFixture struct {
	*submissionHost
	taken   bool
	publish bool
	migrate bool
	missing []string
	setups  []management.Setup
	preview string
	dns     string
	open    map[string]bool
	openErr error
	empty   bool
	loosens []string
	image   func(context.Context, string) (management.ImageLookup, error)
}

var testDigest = strings.Repeat("a", 64)

func (f *actionFixture) ManagementRollback(ctx context.Context, id string) (management.RollbackPlan, Binding, error) {
	b := f.binding
	b.Environment = id
	return management.RollbackPlan{Publish: f.publish, Domain: "one.test", Eligible: true, EmptyFolders: f.empty, CurrentRevision: 3, Digest: testDigest}, b, f.failure
}
func (f *actionFixture) ManagementRegistration(ctx context.Context, in management.Application) (management.RegistrationPlan, Binding, error) {
	b := f.binding
	b.Environment = ""
	return management.RegistrationPlan{Application: in, Available: !f.taken, Digest: testDigest}, b, nil
}
func (f *actionFixture) ManagementImage(ctx context.Context, image string) (management.ImageLookup, error) {
	return f.image(ctx, image)
}
func actionLab(t *testing.T) (*authLab, *actionFixture, management.Request) {
	l, h, r := backupLab(t)
	f := &actionFixture{submissionHost: h}
	l.queue.host = f
	r.Action = "rollback"
	r.Revision = nil
	r.Body = []byte(fmt.Sprintf(`{"expectedRevision":3,"typedDomain":"one.test","planDigest":"%s"}`, testDigest))
	return l, f, r
}
func registration(r management.Request, name string) management.Request {
	r.Action = "register"
	r.Target = ""
	r.Key = uuid.NewString()
	r.Body = []byte(fmt.Sprintf(`{"domain":"%s.test","type":"proxy","planDigest":"%s"}`, name, testDigest))
	return r
}
func TestActionRollback(t *testing.T) {
	l, h, r := actionLab(t)
	wrong := r
	wrong.Proof = ""
	l.check(wrong, "csrf")
	wrong = r
	wrong.Body = []byte(strings.Replace(string(r.Body), "one.test", "two.test", 1))
	l.check(wrong, "invalid")
	must(t, l.queue.pause(true))
	l.check(r, "dispatch_paused")
	must(t, l.queue.pause(false))
	l.queue.reason = "blocked"
	l.check(r, "dispatch_blocked")
	l.queue.reason = ""
	// Empty folders are only for a plan that offers them.
	r.Body = []byte(strings.Replace(string(r.Body), "{", `{"emptyFolders":true,`, 1))
	l.check(r, "stale_plan")
	assertCount(t, l.s.db, 0, "requests")
	h.empty = true
	id := l.check(r, "accepted").Submission.JobID
	if l.check(r, "replayed").Submission.JobID != id {
		t.Fatal("changed job")
	}
	l.check(wrong, "conflict")
	next := r
	next.Key = uuid.NewString()
	if l.check(next, "action_limit").Retry != 5 {
		t.Fatal("active limit")
	}
	h.execute = func(_ context.Context, j Job, r Request, start func() bool) Result {
		if j.Priority != 1 || !r.EmptyFolders || r.PlanDigest != testDigest || !start() {
			t.Fatal("rollback lost priority or plan")
		}
		return Result{Switched, "private"}
	}
	run(t, l.queue)
	state(t, l.queue, id, Switched)
	detail := req("job")
	detail.Target = id
	detail.Session = r.Session
	got := l.check(detail, "job").Job
	if got.CommittedRevision != 4 || len(got.PendingFollowUps) != 3 || got.State != Switched {
		t.Fatal(got)
	}
	assertCount(t, l.s.db, 1, "audit WHERE event='rollback.accepted'")
	if l.check(r, "replayed").Submission.State != Switched {
		t.Fatal("lost outcome")
	}
}
func TestActionLimitsAndRevocation(t *testing.T) {
	l, _, r := actionLab(t)
	one := registration(r, "one")
	id := l.check(one, "accepted").Submission.JobID
	l.check(registration(r, "one"), "action_limit")
	l.check(registration(r, "two"), "accepted")
	l.check(registration(r, "three"), "action_limit")
	l.check(r, "accepted")
	if l.check(one, "replayed").Submission.JobID != id {
		t.Fatal("retry at quota")
	}
	must(t, l.admin.Control(t.Context(), "operator.revoke"))
	assertCount(t, l.s.db, 3, "api_actions WHERE state='cancelled'")
	assertCount(t, l.s.db, 3, "requests WHERE state='cancelled' AND payload IS NULL")
	l.check(one, "session")
}
func TestActionRaceAndCooldown(t *testing.T) {
	l, h, r := actionLab(t)
	one := registration(r, "one")
	res := make(chan management.Response, 8)
	for range 8 {
		go func() { res <- l.handle(t.Context(), one) }()
	}
	var id string
	for range 8 {
		v := <-res
		if v.Code != "accepted" && v.Code != "replayed" || id != "" && v.Submission.JobID != id {
			t.Fatal(v)
		}
		id = v.Submission.JobID
	}
	assertCount(t, l.s.db, 1, "requests")
	env := uuid.NewString()
	h.execute = func(_ context.Context, j Job, r Request, start func() bool) Result {
		if r.Application == nil || r.Application.Health != "/" || !start() {
			t.Fatal("lost registration")
		}
		return Result{Success, env}
	}
	run(t, l.queue)
	state(t, l.queue, id, Success)
	h.taken = true
	l.check(one, "replayed")
	l.check(registration(r, "one"), "domain_taken")
	h.taken = false
	for i := 1; i < 5; i++ {
		v := l.check(registration(r, fmt.Sprint(i)), "accepted")
		_, e := l.queue.Cancel(v.Submission.JobID)
		must(t, e)
	}
	if l.check(registration(r, "last"), "action_limit").Retry != 900 {
		t.Fatal("rolling limit")
	}
	l.at = l.at.Add(-time.Minute)
	if got := l.check(registration(r, "skew"), "action_limit").Retry; got != 900 {
		t.Fatal(got)
	}
	l.at = l.at.Add(960 * time.Second)
	l.check(registration(r, "last"), "accepted")
}

func TestActionPrecedence(t *testing.T) {
	l, h, r := actionLab(t)
	first := registration(r, "first")
	id := l.check(first, "accepted").Submission.JobID
	must(t, l.queue.pause(true))
	l.check(registration(r, "paused"), "dispatch_paused")
	if l.check(first, "replayed").Submission.JobID != id {
		t.Fatal("paused replay changed job")
	}
	must(t, l.queue.pause(false))
	l.queue.reason = "blocked"
	l.check(registration(r, "blocked"), "dispatch_blocked")
	l.queue.reason = ""
	l.check(registration(r, "second"), "accepted")
	h.taken = true
	l.check(registration(r, "taken"), "domain_taken")
	h.taken = false
	stale := registration(r, "stale")
	stale.Body = []byte(strings.Replace(string(stale.Body), testDigest, strings.Repeat("b", 64), 1))
	l.check(stale, "stale_plan")
	l.check(r, "accepted")
	r.Key = uuid.NewString()
	h.failure = site.ErrMissing
	l.check(r, "not_found")
	assertCount(t, l.s.db, 3, "requests")
}

func TestActionHoldScope(t *testing.T) {
	l, h, r := actionLab(t)
	h.execute = func(_ context.Context, j Job, _ Request, start func() bool) Result {
		if !start() {
			t.Fatal("did not start")
		}
		switch j.Operation {
		case "rollback":
			return Result{Switched, "inspect"}
		case "register":
			return Result{Review, "inspect"}
		}
		return Result{Success, "ok"}
	}
	q := l.queue
	rb := l.check(r, "accepted").Submission.JobID
	run(t, q)
	state(t, q, rb, Switched)
	reg := l.check(registration(r, "other"), "accepted").Submission.JobID
	run(t, q)
	state(t, q, reg, Review)
	same := l.check(registration(r, "other"), "accepted").Submission.JobID
	third := l.check(registration(r, "third"), "accepted").Submission.JobID
	run(t, q)
	state(t, q, same, "queued")
	state(t, q, third, Review)
	waits, e := q.waits(blockers{}, same)
	must(t, e)
	if len(waits) != 1 || !strings.Contains(waits[0].WaitReason, reg) {
		t.Fatal(waits)
	}
	_, e = q.acknowledge(rb, false)
	must(t, e)
	job := submit(t, q, request("backup"))
	run(t, q)
	state(t, q, job.ID, Success)
}

func TestMalformedWriteChecksOriginAndSession(t *testing.T) {
	l, _, r := actionLab(t)
	bad := req("invalid_post")
	bad.Origin = ""
	l.check(bad, "origin")
	bad.Origin = r.Origin
	l.check(bad, "session")
	bad.Session = r.Session
	l.check(bad, "invalid")
	assertCount(t, l.s.db, 0, "requests")
}
