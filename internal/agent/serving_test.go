// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
)

type runtimeHost struct {
	*readHost
	revision int64
}

func (h *runtimeHost) ManagementRuntime(context.Context, string) (int64, management.Failure, error) {
	return h.revision, management.Failure{Port: 3000, Health: "/up"}, nil
}

// A failed change says where it was tried, or how much memory was missing.
func TestRuntimeJobRead(t *testing.T) {
	l, _, r := actionLab(t)
	id := l.saveVariable(r, "ONE", "accepted").Submission.JobID
	queued, e := l.s.lookup(id)
	must(t, e)
	h := &runtimeHost{readHost: &readHost{binding: queued.Binding}}
	for _, tc := range []struct {
		op         string
		out        Result
		code       string
		revision   int64
		at, needed bool
	}{
		{"runtime", Result{Failed, "checks_failed"}, "checks_failed", 0, true, false},
		{"runtime", Result{Failed, management.CapacityResult(768, 300)}, "capacity", 0, false, true},
		{"runtime", Result{Failed, "restart_failed"}, "restart_failed", 0, false, false},
		{"runtime", Result{Success, "complete"}, "completed", 7, false, false},
		{"runtime", Result{Switched, "switched"}, "review_required", 7, false, false},
		{"runtime", Result{Failed, "scheduler_drain_pending"}, "scheduler_drain_pending", 0, false, false},
		{"launch", Result{Failed, "readiness_failed"}, "readiness_failed", 0, true, false},
		{"launch", Result{Failed, "capacity"}, "capacity", 0, false, false},
		{"restart", Result{Failed, "readiness_failed"}, "readiness_failed", 0, false, false},
	} {
		h.revision = tc.revision
		_, e = l.s.db.Exec("UPDATE api_actions SET operation=?,state=?,outcome=? WHERE job=?", tc.op, tc.out.State, tc.out.Info, id)
		must(t, e)
		_, e = l.s.db.Exec("UPDATE requests SET operation=?,state=?,result=?,finished=?,payload=NULL WHERE id=?", tc.op, tc.out.State, tc.out.Info, now(), id)
		must(t, e)
		j, e := l.queue.managementJob(t.Context(), h, everything, id)
		must(t, e)
		if j.ResultCode != tc.code || j.CommittedRevision != tc.revision || (len(j.PendingFollowUps) > 0) != (tc.out.State == Switched) || (j.Failure != nil) != (tc.at || tc.needed) {
			t.Fatal(tc, j, j.Failure)
		}
		if tc.at && (j.Failure.Port != 3000 || j.Failure.Health != "/up" || j.Failure.Free != nil) || tc.needed && (j.Failure.Needed != 768 || *j.Failure.Free != 300 || j.Failure.Port != 0) {
			t.Fatal(tc, j.Failure)
		}
	}
}

// An older inventory answers with the command that root has to run.
func TestUpgradeCommand(t *testing.T) {
	l, h, r := actionLab(t)
	h.failure = Refusal("upgrade_required")
	r.Action, r.Key, r.Body = "runtime_preview", "", []byte(`{"graceSeconds":30}`)
	if out := l.check(r, "upgrade_required"); out.Command != "keelstead inventory upgrade --to=31" {
		t.Fatal(out)
	}
	// A setting that needs a later step brings its own command and its place.
	h.failure = &management.RoutingError{Code: "upgrade_required", Field: "basicAuth", Command: "run this"}
	if out := l.check(r, "upgrade_required"); out.Command != "" || out.Problem == nil || *out.Problem != (management.RoutingProblem{Code: "upgrade_required", Field: "basicAuth", Command: "run this"}) {
		t.Fatalf("%+v", out)
	}
	h.failure = nil
	if out := l.check(r, "deployment_preview"); out.Command != "" {
		t.Fatal(out)
	}
}
