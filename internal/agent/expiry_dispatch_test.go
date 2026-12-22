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

func TestExpiryRetirementIntent(t *testing.T) {
	for _, scenario := range []string{"complete", "cancel", "revoke", "off", "late", "clock", "unrelated", "newer", "queued-too-long", "clock-back", "after-intent"} {
		t.Run(scenario, func(t *testing.T) {
			l := newScopes(t)
			ctx := t.Context()
			q := l.queue
			f := l.facts()
			a := l.policy(f, "stage-expire-7", Success)
			p := management.DeploymentPlan{Action: timedRetire, Domain: a.Domain, Revision: 2, Plan: testDigest}
			b := Binding{Environment: f.stage, Server: f.server, Inventory: f.inventory, Pair: &Pair{Version: 1, Production: f.parent, Stage: f.stage, Baseline: f.baseline, ProductionRevision: 4, StageRevision: p.Revision}}
			at := a.Accepted + 7*86400
			before, e := q.deadlines(ctx, at-1)
			must(t, e)
			due, e := q.deadlines(ctx, at)
			must(t, e)
			if len(before) != 0 || len(due) != 1 || due[0].policy != a.Job {
				t.Fatal(before, due)
			}
			if scenario == "clock" || scenario == "late" {
				offset := int64(0)
				if scenario == "late" {
					offset = 301
				}
				for range 2 {
					q.checkDeadline(ctx, nil, due[0], time.Unix(at+offset, 0), scenario == "late")
				}
				if q.claimExpiry(ctx, a.Job, p, b, at) == nil {
					t.Fatal("blocked policy claimed")
				}
				var n int
				must(t, l.s.db.QueryRow("SELECT count(*) FROM audit WHERE event='stage-expiry.blocked'").Scan(&n))
				if n != 1 {
					t.Fatal(n)
				}
				return
			}
			if scenario == "unrelated" {
				b.Pair.Production = uuid.NewString()
				if q.claimExpiry(ctx, a.Job, p, b, at) == nil {
					t.Fatal("foreign parent")
				}
				return
			}
			must(t, q.claimExpiry(ctx, a.Job, p, b, at))
			must(t, q.claimExpiry(ctx, a.Job, p, b, at+1))
			var id string
			must(t, l.s.db.QueryRow("SELECT job FROM audit WHERE event='stage-expiry.claimed' AND request=? AND actor=?", a.Job, a.Actor).Scan(&id))
			j, e := l.s.lookup(id)
			must(t, e)
			r, e := l.s.load(&j)
			must(t, e)
			if j.ExpectedRevision != 2 || j.Pair.ProductionRevision != 4 || r.Selection.Policy != a.Job {
				t.Fatal(j)
			}
			fence := func() (string, error) {
				tx, e := l.s.db.Begin()
				must(t, e)
				defer tx.Rollback()
				id, e := q.fenceClaim(ctx, tx, a)
				if e == nil {
					e = tx.Commit()
				}
				return id, e
			}
			if scenario == "cancel" {
				withdrawn, e := fence()
				must(t, e)
				if id != withdrawn {
					t.Fatal("not withdrawn")
				}
				state(t, q, id, Cancelled)
				return
			}
			_, e = l.s.db.Exec("UPDATE requests SET state='waiting' WHERE id=?", id)
			must(t, e)
			j.Started = now()
			ok, e := l.s.startJob(j)
			must(t, e)
			if !ok {
				t.Fatal("start")
			}
			q.active = &j
			switch scenario {
			case "queued-too-long":
				at += expiryWindowSeconds + 1
			case "clock-back":
				at--
			case "revoke":
				_, e = l.s.db.Exec("UPDATE operator SET generation=generation+1")
				must(t, e)
			case "off":
				_, e = fence()
				must(t, e)
				binding := l.stage
				binding.Source = nil
				l.fixture(expiryOff, binding, &f) // queued off fences the running claim before intent
			case "newer":
				binding := l.stage
				binding.Source = nil
				change := l.fixture("stage-expire-30", binding, &f)
				must(t, l.s.finish(change.Job, Result{Failed, "refused before changes"}))
			}
			ran := false
			e = q.expiryIntent(j, r, at, func() error { ran = true; return nil })
			if ran != (scenario == "complete" || scenario == "after-intent") || ran != (e == nil) {
				t.Fatal(ran, e)
			}
			if scenario == "after-intent" {
				if _, e = fence(); e == nil {
					t.Fatal("cancelled intent")
				}
			}
		})
	}
}

type expiryFixture struct {
	*actionFixture
	facts expiryFacts
}

func (f *expiryFixture) ManagementDeployment(ctx context.Context, id, op string, in management.Selection) (management.DeploymentPlan, Binding, error) {
	p, b, e := f.actionFixture.ManagementDeployment(ctx, id, op, in)
	f.facts = expiryFacts{b.Server, b.Inventory, f.facts.parent, id, f.facts.baseline, p.Revision}
	p.Plan = policyDigest(f.facts, actionRow{Server: b.Server, Inventory: b.Inventory, Revision: p.Revision, Operation: op})
	return p, b, e
}
func TestExpiryEnrollment(t *testing.T) {
	l, h, r := actionLab(t)
	f := &expiryFixture{h, expiryFacts{parent: uuid.NewString(), baseline: uuid.NewString()}}
	l.queue.host = f
	h.execute = func(ctx context.Context, j Job, r Request, start func() bool) Result {
		if !start() {
			t.Fatal("not admitted")
		}
		return Result{Success, policyRecorded}
	}
	for _, op := range []string{"stage-expire-7", expiryOff} {
		preview := r
		preview.Action = op + "_preview"
		preview.Body = []byte("{}")
		preview.Key = ""
		shown := l.check(preview, "deployment_preview").Deployment
		if (shown.IfAcceptedNow > 0) != (op != expiryOff) {
			t.Fatal("incorrect retirement preview", shown.IfAcceptedNow)
		}
		plan := shown.Plan
		r.Action = op
		r.Key = uuid.NewString()
		r.Body = []byte(fmt.Sprintf(`{"typedDomain":"one.test","expectedRevision":3,"planDigest":"%s"}`, plan))
		if op != expiryOff {
			l.check(r, "reauth_required")
			v := r
			v.Action = "reauth"
			v.Target = ""
			v.Body = nil
			v.Password = []byte(testPassword)
			v.Verification = &management.Verification{Environment: r.Target, Operation: op, Plan: plan}
			l.check(v, "verified")
		}
		id := l.check(r, "accepted").Submission.JobID
		did, e := l.queue.runOne()
		must(t, e)
		if !did {
			t.Fatal("dispatch")
		}
		state(t, l.queue, id, Success)
		got, deadline, e := readExpiry(t, l.s, f.facts)
		must(t, e)
		if op == expiryOff && got != "manual" || op != expiryOff && (got != id || deadline != l.at.Unix()+7*86400) {
			t.Fatal(got, deadline)
		}
		if l.check(r, "replayed").Submission.JobID != id {
			t.Fatal("replay")
		}
		l.at = l.at.Add(time.Second)
	}
}
