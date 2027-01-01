// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestSubmitFollow(t *testing.T) {
	l, _, _ := actionLab(t)
	q := l.queue
	r := Request{ID: uuid.NewString(), Operation: FollowAddress, Domain: "one.test", ExpectedRevision: 3, Upstream: "93.184.216.35:443"}
	for _, change := range []func(*Request){
		func(r *Request) { r.Upstream = "example.com:443" },
		func(r *Request) { r.Upstream = "" },
		func(r *Request) { r.ExpectedRevision = 0 },
		func(r *Request) { r.Operation = "backup" },
		func(r *Request) { r.Baseline = uuid.NewString() },
	} {
		wrong := r
		change(&wrong)
		if _, err := q.SubmitFollow(wrong); err == nil {
			t.Errorf("accepted %+v", wrong)
		}
	}
	must(t, q.pause(true))
	if _, err := q.SubmitFollow(r); q.Accepts() || !errors.Is(err, Refusal("dispatch_paused")) {
		t.Fatal(err)
	}
	must(t, q.pause(false))
	if !q.Accepts() {
		t.Fatal("still paused")
	}
	j, err := q.SubmitFollow(r)
	must(t, err)
	if j.State != "queued" || j.Actor != localActor {
		t.Fatal(j)
	}
	view := historyRow{operation: j.Operation, actor: j.Actor, state: j.State}.summary(true, nil)
	if view.Operation != FollowAddress || view.Source != "keelstead" {
		t.Fatal(view)
	}
	// It does not wait behind another change of the site.
	r.ID = uuid.NewString()
	if _, err = q.SubmitFollow(r); !errors.Is(err, Refusal("change_pending")) {
		t.Fatal(err)
	}
}
