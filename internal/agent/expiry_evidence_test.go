// SPDX-License-Identifier: AGPL-3.0-only
package agent

import (
	"crypto/hmac"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
)

// Feasibility proof only. Never admit a real retirement.
type expiryFacts struct {
	server, inventory, parent, stage, baseline string
	revision                                   int64
}

func (l *scopeLab) facts() expiryFacts {
	return expiryFacts{l.server.Server, l.server.Inventory, l.first.Environment, l.stage.Environment, l.stage.Source.Baseline, 0}
}
func (f expiryFacts) inputs(s *store, a actionRow) []byte {
	// Rebuild the enrollment using its original revision. Never use the
	// stage's current revision to move the deadline.
	data, _ := json.Marshal([]any{a.Operation, a.Server, a.Inventory, f.parent, f.stage, f.baseline, a.Revision})
	return s.mac("expiry/inputs/v1", data)
}
func (l *scopeLab) policy(f expiryFacts, op, state string) actionRow {
	b := l.stage
	b.Source = nil
	a := l.fixture(op, b, &f)
	_, err := l.s.db.Exec("UPDATE requests SET state='waiting' WHERE id=?", a.Job)
	must(l.t, err)
	if state != Cancelled {
		started, e := l.s.startJob(Job{ID: a.Job, Operation: op, Started: now()})
		must(l.t, e)
		if !started {
			l.t.Fatal("failed to start policy fixture")
		}
	}
	result := "policy recorded"
	if state != Success {
		result = "no change"
	}
	must(l.t, l.s.finish(a.Job, Result{state, result}))
	l.at = l.at.Add(time.Second)
	return a
}

var expiryDays = map[string]int64{"stage-expire-7": 7, "stage-expire-14": 14, "stage-expire-30": 30, "stage-expire-off": 0}

func readExpiry(t *testing.T, s *store, f expiryFacts) (string, int64, error) {
	t.Helper()
	ctx := t.Context()
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return "", 0, e
	}
	defer tx.Rollback()
	if e = actionPairs(ctx, inspect.Queries(tx)); e != nil {
		return "", 0, e
	}
	var actor string
	var enabled bool
	var generation int64
	if e = tx.QueryRow("SELECT id,enabled,generation FROM operator").Scan(&actor, &enabled, &generation); e != nil {
		return "", 0, e
	}
	rows, e := tx.Query(actionJobs+` AND operation LIKE 'stage-expire-%' AND json_extract(binding,'$.Environment')=? ORDER BY rowid`, f.stage)
	if e != nil {
		return "", 0, e
	}
	defer rows.Close()
	var last int64
	var winner actionRow
	for rows.Next() {
		a, e := verifiedRow(rows, s)
		if e != nil {
			return "", 0, e
		}
		_, known := expiryDays[a.Operation]
		if !known || a.Accepted <= last || a.Server != f.server || a.Inventory != f.inventory || a.Actor != actor || a.Generation > generation ||
			!hmac.Equal(a.Inputs, f.inputs(s, a)) {
			return "", 0, errAction
		}
		last = a.Accepted
		switch a.State {
		case Success:
			if a.Outcome != "policy recorded" {
				return "", 0, errAction
			}
			winner = a
		case Cancelled, Failed:
		default:
			return "", 0, errAction
		}
	}
	if e = rows.Err(); e != nil {
		return "", 0, e
	}
	if expiryDays[winner.Operation] == 0 {
		return "manual", 0, nil
	}
	if !enabled || winner.Generation != generation {
		return "renew", 0, nil
	}
	return winner.Job, winner.Accepted + 86400*expiryDays[winner.Operation], nil
}

func TestExpiryEvidence(t *testing.T) {
	l := newScopes(t)
	f := l.facts()
	expect := func(id string, d int64) {
		t.Helper()
		got, deadline, e := readExpiry(t, l.s, f)
		must(t, e)
		if got != id || deadline != d {
			t.Fatal(got, deadline)
		}
	}
	expect("manual", 0)
	first := l.policy(f, "stage-expire-7", Success)
	f.revision = 2
	l.policy(f, "stage-expire-30", Failed)
	l.policy(f, "stage-expire-off", Cancelled)
	expect(first.Job, first.Accepted+7*86400)
	second := l.policy(f, "stage-expire-14", Success)
	f.revision++
	// Force the existing time-based audit retention trigger.
	_, e := l.s.db.Exec("UPDATE audit SET at=1")
	must(t, e)
	must(t, record(t.Context(), l.s.db, localActor, "test", ""))
	assertCount(t, l.s.db, 0, "audit WHERE at=1")
	assertCount(t, l.s.db, 4, "api_actions")
	assertCount(t, l.s.db, 4, "requests WHERE payload IS NULL")
	expect(second.Job, second.Accepted+14*86400)
	for _, target := range []*string{&f.parent, &f.baseline, &f.server, &f.inventory} {
		old := *target
		*target = uuid.NewString()
		if _, _, e = readExpiry(t, l.s, f); e == nil {
			t.Fatal("foreign policy")
		}
		*target = old
	}
	l.policy(f, "stage-expire-off", Success)
	expect("manual", 0)
	last := l.policy(f, "stage-expire-30", Success)
	expect(last.Job, last.Accepted+30*86400)
	_, e = l.s.db.Exec("DELETE FROM api_actions WHERE job=?", last.Job)
	must(t, e)
	if _, _, e = readExpiry(t, l.s, f); e == nil {
		t.Fatal("missing action")
	}
}
func TestExpiryClockOrder(t *testing.T) {
	for _, step := range []time.Duration{-time.Second, -time.Minute} {
		l := newScopes(t)
		f := l.facts()
		l.policy(f, "stage-expire-14", Success)
		l.at = l.at.Add(step)
		l.policy(f, "stage-expire-off", Success)
		if _, _, e := readExpiry(t, l.s, f); e == nil {
			t.Fatal("clock order accepted", step)
		}
	}
}
func TestExpiryGeneration(t *testing.T) {
	for _, op := range []string{"api.disable", "api.enable", "operator.revoke", "operator.reset", "off-on", "off-across"} {
		t.Run(op, func(t *testing.T) {
			l := newScopes(t)
			f := l.facts()
			l.policy(f, "stage-expire-14", Success)
			ctx := t.Context()
			switch op {
			case "operator.reset":
				must(t, l.admin.password(ctx, true, []byte(testPassword), testHash))
			case "off-on", "off-across":
				must(t, l.admin.Control(ctx, "api.disable"))
				if op == "off-across" {
					l.at = l.at.Add(15 * 24 * time.Hour)
				}
				must(t, l.admin.Control(ctx, "api.enable"))
			default:
				must(t, l.admin.Control(ctx, op))
			}
			got, d, e := readExpiry(t, l.s, f)
			must(t, e)
			if got != "renew" || d != 0 {
				t.Fatal("stale generation", got, d)
			}
			if op == "api.disable" {
				must(t, l.admin.Control(ctx, "api.enable"))
			}
			must(t, l.s.db.QueryRow("SELECT generation FROM operator").Scan(&l.generation))
			a := l.policy(f, "stage-expire-7", Success)
			got, d, e = readExpiry(t, l.s, f)
			must(t, e)
			if got != a.Job || d != a.Accepted+7*86400 {
				t.Fatal("renewal", got, d)
			}
		})
	}
}
