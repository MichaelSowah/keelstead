// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"testing"
	"time"
)

func (f *actionFixture) ManagementDeployment(ctx context.Context, id, op string, in management.Selection) (management.DeploymentPlan, Binding, error) {
	b := f.binding
	b.Environment = id
	return management.DeploymentPlan{Domain: "one.test", Action: op, Revision: 3, Plan: testDigest}, b, f.failure
}
func TestDeploymentAdmission(t *testing.T) {
	l, h, r := actionLab(t)
	r.Action = "activate_preview"
	r.Key = ""
	candidate := uuid.NewString()
	r.Body = []byte(fmt.Sprintf(`{"candidateId":"%s","visibility":"local"}`, candidate))
	l.check(r, "deployment_preview")
	r.Action = "activate"
	r.Key = uuid.NewString()
	fill := func(domain string) {
		r.Body = []byte(fmt.Sprintf(`{"candidateId":"%s","visibility":"local","typedDomain":"%s","expectedRevision":3,"planDigest":"%s"}`, candidate, domain, testDigest))
	}
	fill("bad.test")
	l.check(r, "invalid")
	fill("one.test")
	id := l.check(r, "accepted").Submission.JobID
	if l.check(r, "replayed").Submission.JobID != id {
		t.Fatal("duplicate")
	}
	r.Key = uuid.NewString()
	l.check(r, "action_limit")
	h.execute = func(_ context.Context, j Job, r Request, start func() bool) Result {
		if r.Selection.Candidate != candidate || !start() {
			t.Fatal("candidate")
		}
		return Result{Success, "complete"}
	}
	run(t, l.queue)
	state(t, l.queue, id, Success)
	assertCount(t, l.s.db, 1, "audit WHERE event='activate.accepted'")
}

func TestDeploymentVerification(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		l, h, r := actionLab(t)
		r.Action = "approve-repository"
		set := func(domain, repo string) {
			r.Body = []byte(fmt.Sprintf(`{"repository":"ghcr.io/team/demo","typedRepository":"%s","typedDomain":"%s","planDigest":"%s","expectedRevision":3}`, repo, domain, testDigest))
		}
		set("other.test", "ghcr.io/team/demo")
		l.check(r, "invalid")
		set("one.test", "ghcr.io/team/other")
		l.check(r, "invalid")
		set("one.test", "ghcr.io/team/demo")
		l.check(r, "reauth_required")
		v := r
		v.Action = "reauth"
		v.Body = nil
		v.Target = ""
		v.Verification = &management.Verification{Environment: r.Target, Operation: r.Action, Plan: testDigest}
		v.Password = []byte("wrong")
		l.check(v, "reauth_denied")
		l.check(l.credentials(), "throttled")
		l.at = l.at.Add(time.Second)
		v.Password = []byte(testPassword)
		l.check(v, "verified")
		l.at = l.at.Add(120 * time.Second)
		l.check(r, "reauth_required")
		l.check(v, "verified")
		other := r
		other.Key = uuid.NewString()
		l.check(other, "reauth_required")
		l.check(v, "verified")
		id := l.check(r, "accepted").Submission.JobID
		l.at = l.at.Add(5 * time.Minute)
		if l.check(r, "replayed").Submission.JobID != id {
			t.Fatal("retry")
		}
		logout := req("logout")
		logout.Session = r.Session
		logout.Proof = r.Proof
		l.check(logout, "logout_ok")
		if revoke {
			must(t, l.admin.password(t.Context(), true, []byte(testPassword), testHash))
			state(t, l.queue, id, Cancelled)
			continue
		}
		h.execute = func(_ context.Context, j Job, r Request, start func() bool) Result {
			if r.Selection.Repository != "ghcr.io/team/demo" || !start() {
				t.Fatal("grant expired after admission")
			}
			return Result{Success, "complete"}
		}
		run(t, l.queue)
		state(t, l.queue, id, Success)
		assertCount(t, l.s.db, 1, "audit WHERE event='approve-repository.accepted'")
	}
}
