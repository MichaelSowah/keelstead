// SPDX-License-Identifier: AGPL-3.0-only
package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func (l *scopeLab) facts() expiryFacts {
	return expiryFacts{l.server.Server, l.server.Inventory, l.first.Environment, l.stage.Environment, l.stage.Source.Baseline, 0}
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

func readExpiry(t *testing.T, s *store, f expiryFacts) (string, int64, error) {
	t.Helper()
	ctx := t.Context()
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return "", 0, e
	}
	defer tx.Rollback()
	return s.expiry(ctx, tx, f)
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
	expect(first.Job, first.Accepted+7*86400)
	l.policy(f, "stage-expire-30", Failed)
	expect("renew", 0)
	l.policy(f, "stage-expire-off", Cancelled)
	expect("renew", 0)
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
			case "operator.revoke":
				must(t, l.admin.Revoke(ctx, ""))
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
			must(t, l.s.db.QueryRow("SELECT generation FROM accounts").Scan(&l.generation))
			a := l.policy(f, "stage-expire-7", Success)
			got, d, e = readExpiry(t, l.s, f)
			must(t, e)
			if got != a.Job || d != a.Accepted+7*86400 {
				t.Fatal("renewal", got, d)
			}
		})
	}
}

func TestExpiryProofIsolation(t *testing.T) {
	l := newScopes(t)
	f := l.facts()
	first := l.policy(f, "stage-expire-7", Success)
	second := l.policy(f, "stage-expire-7", Success)
	l.stage.Environment = uuid.NewString()
	other := l.policy(l.facts(), "stage-expire-7", Success)
	get := func(a actionRow) string { j, e := l.s.lookup(a.Job); must(t, e); return j.Result }
	good := get(second)
	if !strings.Contains(good, proofSeparator) {
		t.Fatal("missing proof")
	}
	job, e := l.queue.managementJob(t.Context(), &readHost{fake: &fake{}, wrong: true}, everything, second.Job)
	must(t, e)
	encoded, e := json.Marshal(job)
	must(t, e)
	if bytes.Contains(encoded, []byte("expiry-v1")) || bytes.Contains(encoded, []byte(policyRecorded)) {
		t.Fatal("dashboard disclosed proof")
	}
	for _, bad := range []string{get(first), get(other), policyRecorded, good + "x", "changed" + good, strings.Replace(good, "v1:", "v2:", 1)} {
		_, e := l.s.db.Exec("UPDATE requests SET result=? WHERE id=?; ", bad, second.Job)
		must(t, e)
		_, e = l.s.db.Exec("UPDATE api_actions SET outcome=? WHERE job=?", bad, second.Job)
		must(t, e)
		got, d, e := readExpiry(t, l.s, f)
		must(t, e)
		if got != "renew" || d != 0 {
			t.Fatal("unproven timer", got, d)
		}
	}
}

func TestExpiryFinishCrash(t *testing.T) {
	if path := os.Getenv("KS_EXPIRY_GUEST"); path != "" {
		key, e := os.ReadFile(path + ".key")
		must(t, e)
		s, e := open(path, key)
		must(t, e)
		if os.Getenv("KS_AFTER") == "true" {
			must(t, s.finish(os.Getenv("KS_JOB"), Result{Success, policyRecorded}))
		}
		os.Exit(78)
	}
	for _, after := range []bool{false, true} {
		l := newScopes(t)
		f := l.facts()
		l.policy(f, "stage-expire-7", Success)
		b := l.stage
		b.Source = nil
		a := l.fixture("stage-expire-14", b, &f)
		_, e := l.s.db.Exec("UPDATE requests SET state='waiting' WHERE id=?", a.Job)
		must(t, e)
		ok, e := l.s.startJob(Job{ID: a.Job, Operation: a.Operation, Started: now()})
		must(t, e)
		if !ok {
			t.Fatal("fixture did not start")
		}
		var path string
		var n int
		var name string
		must(t, l.s.db.QueryRow("PRAGMA database_list").Scan(&n, &name, &path))
		must(t, os.WriteFile(path+".key", l.s.key, 0600))
		cmd := exec.Command(os.Args[0], "-test.run=^TestExpiryFinishCrash$")
		cmd.Env = append(os.Environ(), "KS_EXPIRY_GUEST="+path, "KS_JOB="+a.Job, "KS_AFTER="+strconv.FormatBool(after))
		out, e := cmd.CombinedOutput()
		if e == nil || cmd.ProcessState.ExitCode() != 78 {
			t.Fatalf("%v %s", e, out)
		}
		restored, e := open(path, l.s.key)
		must(t, e)
		got, d, e := readExpiry(t, restored, f)
		must(t, e)
		if after {
			if got != a.Job || d != a.Accepted+14*86400 {
				t.Fatal("lost commit", got, d)
			}
		} else {
			if got != "pending" || d != 0 {
				t.Fatal("premature grant")
			}
			must(t, restored.finish(a.Job, Result{Review, "interrupted"}))
			got, d, e = readExpiry(t, restored, f)
			must(t, e)
			if got != "renew" || d != 0 {
				t.Fatal("reverted to earlier grant")
			}
		}
		assertCount(t, restored.db, 1, "audit WHERE job='"+a.Job+"' AND outcome IN ('review','succeeded')")
		must(t, restored.db.Close())
	}
}

// Exercise the real queue tables in a rolled-back transaction. No site
// operation is admitted or run by this test.
func TestExpiryAdmissionAndClaim(t *testing.T) {
	l := newScopes(t)
	f := l.facts()
	a := l.policy(f, "stage-expire-7", Success)
	ctx := t.Context()
	f.revision = 2
	p := Pair{Version: 1, Production: f.parent, Stage: f.stage, Baseline: f.baseline, ProductionRevision: 3, StageRevision: 2}
	tx, e := l.s.db.Begin()
	must(t, e)
	defer tx.Rollback()
	for _, offset := range []int64{-1, 0, 1} {
		if (expiryAdmission(ctx, tx, f.stage, a.Accepted+offset) == nil) != (offset > 0) {
			t.Fatal("admission clock", offset)
		}
	}
	deadline := a.Accepted + 7*86400
	if _, _, e = l.s.duePolicy(ctx, tx, f, p, deadline-1); e == nil {
		t.Fatal("early retirement")
	}
	stale := p
	stale.StageRevision = 0
	if _, _, e = l.s.duePolicy(ctx, tx, f, stale, deadline); e == nil {
		t.Fatal("enrollment revision used")
	}
	policy, key, e := l.s.duePolicy(ctx, tx, f, p, deadline)
	must(t, e)
	if policy != a.Job {
		t.Fatal("wrong policy")
	}
	r := request("stage-retire")
	r.ExpectedRevision = f.revision
	r.Domain = a.Domain
	data, _ := json.Marshal(r)
	inputs, _ := json.Marshal([]any{policy, p, r})
	v := actionRow{Actor: a.Actor, KeyHash: key, Job: r.ID, Operation: r.Operation, Generation: a.Generation, Server: f.server, Inventory: f.inventory, Environment: &f.stage, Domain: r.Domain, Revision: r.ExpectedRevision, Accepted: deadline, Inputs: l.s.mac("expiry/retire/v1", inputs), Fingerprint: l.s.fingerprint(a.Actor, f.stage, data), State: "queued"}
	p.Signature = p.seal(l.s, v)
	b := Binding{Server: f.server, Inventory: f.inventory, Environment: f.stage, Pair: &p, Action: v.stamp(l.s)}
	must(t, v.insert(ctx, tx))
	must(t, l.s.insert(ctx, tx, v.Actor, r, b, data))
	_, e = tx.Exec("INSERT INTO audit(actor,event,target,revision,request,job,outcome) VALUES(?,'stage-expiry.claimed',?,?,?,?,'queued')", v.Actor, f.stage, f.revision, a.Job, v.Job)
	must(t, e)
	rows, e := tx.Query(actionJobs+" AND id=?", v.Job)
	must(t, e)
	if !rows.Next() {
		t.Fatal("claim missing")
	}
	got, e := verifiedRow(rows, l.s)
	must(t, e)
	must(t, rows.Close())
	if got.Revision != 2 || got.Actor != a.Actor {
		t.Fatal(got.Job)
	}
	_, again, e := l.s.duePolicy(ctx, tx, f, p, deadline+1)
	must(t, e)
	if !bytes.Equal(key, again) {
		t.Fatal("claim key changed")
	}
	v.Job = uuid.NewString()
	if e = v.insert(ctx, tx); e == nil {
		t.Fatal("duplicate claim")
	}
	var count int
	must(t, tx.QueryRow("SELECT count(*) FROM audit WHERE event IN ('stage-expiry.claimed','stage-retire.accepted') AND actor=?", a.Actor).Scan(&count))
	if count != 2 {
		t.Fatal(count)
	}
	_, e = tx.Exec("UPDATE accounts SET generation=generation+1")
	must(t, e)
	if _, _, e = l.s.duePolicy(ctx, tx, f, p, deadline); e == nil {
		t.Fatal("revoked intent")
	}
}

func TestExpiryPendingOff(t *testing.T) {
	l := newScopes(t)
	f := l.facts()
	a := l.policy(f, "stage-expire-14", Success)
	b := l.stage
	b.Source = nil
	change := l.fixture("stage-expire-off", b, &f)
	got, d, e := readExpiry(t, l.s, f)
	must(t, e)
	if got != "pending" || d != 0 {
		t.Fatal("pending cancellation did not fence retirement")
	}
	must(t, l.s.finish(change.Job, Result{Cancelled, "no change"}))
	got, d, e = readExpiry(t, l.s, f)
	must(t, e)
	if got != "renew" || d != 0 {
		t.Fatal("fell back to", a.Job)
	}
}
