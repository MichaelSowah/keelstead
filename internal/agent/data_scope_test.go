// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

type scopeLab struct {
	*authLab
	actor                        string
	generation                   int64
	server, first, second, stage Binding
}

func newScopes(t *testing.T) *scopeLab {
	h := serverBinding(uuid.NewString(), uuid.NewString())
	l := &scopeLab{authLab: newAuth(t), server: h, first: h, second: h, stage: h}
	l.first.Environment = uuid.NewString()
	l.second.Environment = uuid.NewString()
	l.stage.Environment = uuid.NewString()
	l.stage.Source = &UploadSource{Version: 1, Production: l.first.Environment, ProductionRevision: 2, Baseline: uuid.NewString()}
	must(t, l.s.db.QueryRow("SELECT id,generation FROM accounts").Scan(&l.actor, &l.generation))
	return l
}

// Only the test writer can insert future operations. No handler or
// dispatcher accepts them until the return proof is complete.
func (l *scopeLab) add(op string, b Binding) actionRow {
	return l.fixture(op, b, nil)
}
func (l *scopeLab) fixture(op string, b Binding, policy *expiryFacts) actionRow {
	t := l.t
	t.Helper()
	r := request(op)
	switch {
	case serverAction(op):
		r.Domain = serverLabel(b.Server)
		r.ExpectedRevision = 0
	case op == "register":
		b.Environment = ""
		r.Domain = "new.test"
		r.ExpectedRevision = 0
	case op == copyUploads:
		r.Domain = "stage.test"
		r.ExpectedRevision = 0
	case b.Environment == l.second.Environment:
		r.Domain = "second.test"
	}
	if policy != nil {
		r.Domain = "stage.test"
		r.ExpectedRevision = policy.revision
	}
	data, e := json.Marshal(r)
	must(t, e)
	a := actionRow{Actor: l.actor, Job: r.ID, Generation: l.generation, KeyHash: vault.Generate(), Inputs: l.s.mac("input", data), Operation: op, Server: b.Server, Inventory: b.Inventory, Domain: r.Domain, Revision: r.ExpectedRevision, Accepted: l.at.Unix(), State: "queued", Fingerprint: l.s.fingerprint(l.actor, b.Environment, data)}
	if op != "register" {
		a.Environment = &b.Environment
	}
	if policy != nil {
		a.Inputs = policy.inputs(l.s, a)
	}
	b.Action = a.stamp(l.s)
	if b.Pair != nil {
		v := *b.Pair
		v.Signature = v.seal(l.s, a)
		b.Pair = &v
	}
	if b.Source != nil {
		v := *b.Source
		v.Signature = v.seal(l.s, a)
		b.Source = &v
	}
	tx, e := l.s.db.Begin()
	must(t, e)
	defer tx.Rollback()
	must(t, a.insert(t.Context(), tx))
	must(t, l.s.insert(t.Context(), tx, l.actor, r, b, data))
	must(t, tx.Commit())
	return a
}

func (l *scopeLab) delay(op string, b Binding) bool {
	tx, e := l.s.db.Begin()
	must(l.t, e)
	defer tx.Rollback()
	n, e := actionDelay(l.t.Context(), tx, actionRow{Operation: op, Environment: &b.Environment}, b, nil)
	must(l.t, e)
	return n != 0
}

func (l *scopeLab) wait(a actionRow, busy map[string]string, want string) {
	l.t.Helper()
	w, e := l.queue.waits(blockers{Reserved: busy}, a.Job)
	must(l.t, e)
	if len(w) != 1 || !strings.Contains(w[0].WaitReason, want) {
		l.t.Fatalf("%s want %s, got %+v", a.Operation, want, w)
	}
}

func TestServerScopeOrdering(t *testing.T) {
	for _, op := range []string{"host-backup", "host-verify", "host-push", "host-schedule", "host-unschedule"} {
		t.Run(op, func(t *testing.T) {
			l := newScopes(t)
			a := l.add(op, l.server)
			l.wait(a, nil, "ready")
			wait := "ready"
			if op == "host-backup" {
				wait = "reserved"
			}
			l.wait(a, map[string]string{l.second.Environment: "second.test"}, wait)
			if l.delay("activate", l.first) || l.delay("site-verify", l.second) {
				t.Fatal("one server action consumed both slots")
			}
			r := l.add("register", l.first)
			c := l.add(copyUploads, l.stage)
			u := l.add("activate", l.second)
			for _, later := range []actionRow{r, c, u} {
				want := "ready"
				if op == "host-backup" {
					want = a.Job
				}
				l.wait(later, nil, want)
			}
			must(t, l.s.finish(a.Job, Result{Review, "held"}))
			for _, later := range []actionRow{r, c, u} {
				l.wait(later, nil, "review hold "+a.Job)
			}
			l.wait(l.add("rollback", l.first), nil, "ready")
			must(t, checkActionsAfterSettlement(t, l, r, c, u))
		})
	}
	for _, op := range []string{"activate", "register", copyUploads} {
		t.Run("before-"+op, func(t *testing.T) {
			l := newScopes(t)
			b := l.first
			if op == copyUploads {
				b = l.stage
			}
			a := l.add(op, b)
			if l.delay("host-verify", l.server) {
				t.Fatal("server archive inherited site quota")
			}
			h := l.add("host-verify", l.server)
			l.wait(h, nil, "ready")
			must(t, l.s.finish(a.Job, Result{Review, "held"}))
			l.wait(h, nil, "review hold "+a.Job)
		})
	}
}
func checkActionsAfterSettlement(t *testing.T, l *scopeLab, rows ...actionRow) error {
	t.Helper()
	for _, r := range rows {
		must(t, l.s.finish(r.Job, Result{Cancelled, "cancelled"}))
	}
	return checkActions(l.s)
}

func TestServerScopeIdentity(t *testing.T) {
	l := newScopes(t)
	h := l.server
	name := serverLabel(h.Server)
	if site.CheckCustomerDomain(name) == nil || !h.validScope("host-verify", name, 0) || h.validScope("activate", name, 0) || l.first.validScope("host-verify", name, 0) || h.validScope("host-push", "site.test", 0) || h.validScope("host-push", name, 1) {
		t.Fatal("mixed scope")
	}
	for _, v := range []string{"host-verify-extra", "other", "host", "backup", "host-"} {
		if serverAction(v) {
			t.Fatal(v)
		}
	}
	row := historyRow{operation: "host-verify", server: h.Server, inventory: h.Inventory, environment: h.Server, domain: name}
	if _, ok := row.target(); ok || row.summary(false, nil).Scope != "server" {
		t.Fatal("customer lookup for server label")
	}
	a := l.add("host-verify", h)
	must(t, l.s.finish(a.Job, Result{Success, "done"}))
	must(t, checkActions(l.s))
}

func TestUploadSourceScope(t *testing.T) {
	l := newScopes(t)
	copy := l.add(copyUploads, l.stage)
	for _, id := range []string{l.first.Environment, l.stage.Environment} {
		l.wait(copy, map[string]string{id: "reserved.test"}, "reserved")
		b := l.first
		b.Environment = id
		if !l.delay("activate", b) {
			t.Fatal("copy missed quota", id)
		}
	}
	if l.delay("activate", l.second) {
		t.Fatal("unrelated site quota")
	}
	other := l.add("activate", l.second)
	l.wait(other, nil, "ready")
	owner := l.add("activate", l.first)
	l.wait(owner, nil, copy.Job)
	must(t, l.s.finish(copy.Job, Result{Review, "review"}))
	l.wait(owner, nil, "review hold "+copy.Job)
	l.wait(other, nil, "ready")
	must(t, checkActionsAfterSettlement(t, l, other, owner))
}
func TestUploadSourceEvidence(t *testing.T) {
	l := newScopes(t)
	first := l.add(copyUploads, l.stage)
	second := l.add(copyUploads, l.stage)
	unrelated := l.add("host-verify", l.server)
	for _, a := range []actionRow{first, second, unrelated} {
		must(t, l.s.finish(a.Job, Result{Success, "done"}))
	}
	must(t, checkActions(l.s))
	one, e := l.s.lookup(first.Job)
	must(t, e)
	write := func(a actionRow, b Binding) {
		raw, e := json.Marshal(b)
		must(t, e)
		_, e = l.s.db.Exec("UPDATE requests SET binding=? WHERE id=?", string(raw), a.Job)
		must(t, e)
	}
	for _, a := range []actionRow{first, second, unrelated} {
		original, e := l.s.lookup(a.Job)
		must(t, e)
		for _, v := range []*UploadSource{nil, one.Source} {
			b := original.Binding
			b.Source = v
			if b.Source == original.Source {
				continue
			}
			if a.Job == first.Job && v != nil {
				continue
			}
			write(a, b)
			if checkActions(l.s) == nil {
				t.Fatal("missing or foreign source accepted", a.Job)
			}
			write(a, original.Binding)
		}
	}
	for _, f := range []func(*UploadSource){
		func(v *UploadSource) { v.Production = uuid.NewString() }, func(v *UploadSource) { v.Baseline = uuid.NewString() },
		func(v *UploadSource) { v.ProductionRevision++ }, func(v *UploadSource) { v.Version++ }, func(v *UploadSource) { v.Signature = nil },
	} {
		v := *one.Source
		f(&v)
		b := one.Binding
		b.Source = &v
		write(first, b)
		if checkActions(l.s) == nil {
			t.Fatal("altered source")
		}
	}
	write(first, one.Binding)
	must(t, checkActions(l.s))
}
