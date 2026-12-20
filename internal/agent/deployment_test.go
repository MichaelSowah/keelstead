// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"testing"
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
