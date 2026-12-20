// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"io"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
)

func TestDashboardRegistration(t *testing.T) {
	x, _ := purgeLab(t)
	m := x.manager
	ctx := t.Context()
	for _, typ := range []string{"node", "docker", "go", "php", "static", "proxy"} {
		t.Run(typ, func(t *testing.T) {
			port := 3000
			spa := true
			a := management.Application{Domain: typ + ".test", Type: typ, Health: "/", Port: &port}
			if typ == "proxy" || typ == "static" {
				a.Port = nil
			}
			if typ == "static" {
				a.Health = ""
				a.SPA = &spa
			}
			p, b, e := m.ManagementRegistration(ctx, a)
			must(t, e)
			spec := a.Spec()
			r := agent.Request{ID: uuid.NewString(), Operation: "register", Domain: a.Domain, PlanDigest: p.Digest, Application: &spec}
			j := agent.Job{ID: r.ID, Operation: r.Operation, Domain: a.Domain, Binding: b}
			if r.Validate() == nil {
				t.Fatal("local submission enabled")
			}
			if !p.Available || p.Bridge != spec.Container() {
				t.Fatal(p)
			}
			out := m.Execute(ctx, j, r, func() bool { return true })
			if out.State != agent.Success {
				t.Fatal(out)
			}
			s, e := m.recorded(a.Domain)
			must(t, e)
			if s.ID != out.Info || s.Revision != 0 || s.Active.ID != "" || s.Spec != spec || s.EnvironmentName != "production" {
				t.Fatal(s)
			}
			if got := m.Recover(j); got != out {
				t.Fatal(got)
			}
			r.ID = uuid.NewString()
			if got := m.Execute(ctx, j, r, func() bool { t.Fatal("started twice"); return false }); got.Info != "domain_taken" {
				t.Fatal(got)
			}
		})
	}
}
func TestDashboardRegistrationGap(t *testing.T) {
	x, _ := purgeLab(t)
	m := x.manager
	ctx := t.Context()
	a := management.Application{Domain: "gap.test", Type: "proxy", Health: "/"}
	_, b, e := m.ManagementRegistration(ctx, a)
	must(t, e)
	j := agent.Job{ID: uuid.NewString(), Operation: "register", Domain: a.Domain, Binding: b}
	var env string
	must(t, m.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
		if e := db.BeginRequest(j.ID, j.Operation, h.ID, j.Fingerprint); e != nil {
			return e
		}
		env, e = db.RegisterRequest(h.ID, a.Spec())
		return e
	}))
	got := m.Recover(j)
	if got.State != agent.Success || got.Info != env {
		t.Fatal(got)
	}
	record, e := m.JobJournal(j.ID)
	must(t, e)
	if record.State != agent.Success || len(record.Jobs) != 1 {
		t.Fatal(record)
	}
}
func TestDashboardRollback(t *testing.T) {
	m, d, o := processFixture(t)
	ctx := t.Context()
	must(t, m.SetProcess(ctx, stageSource, worker()))
	_, e := m.Promote(ctx, previewPromotion(t, m, o), io.Discard)
	must(t, e)
	s, e := m.recorded(stageSource)
	must(t, e)
	p, b, e := m.ManagementRollback(ctx, s.ID)
	must(t, e)
	if !p.Eligible || p.TargetRevision != 1 || p.CurrentRevision != 2 || len(p.Workers) != 1 || p.CurrentRelease == p.TargetRelease {
		t.Fatalf("%+v", p)
	}
	r := agent.Request{ID: uuid.NewString(), Operation: "rollback", Domain: s.Domain, ExpectedRevision: 2, PlanDigest: p.Digest}
	j := agent.Job{ID: r.ID, Domain: s.Domain, Binding: b, Operation: "rollback", ExpectedRevision: 2}
	j.Action = "stamp"
	invalid := r
	invalid.PlanDigest = "changed"
	if got := m.Execute(ctx, j, invalid, func() bool { t.Fatal("started stale plan"); return false }); got.Info != "stale_plan" {
		t.Fatal(got)
	}
	d.failStart = true
	out := m.Execute(ctx, j, r, func() bool { return true })
	if out.State != agent.Switched {
		t.Fatal(out)
	}
	final, e := m.recorded(stageSource)
	must(t, e)
	if final.Revision != 3 || final.Active.ReleaseID != p.TargetRelease {
		t.Fatal(final)
	}
}
func TestDashboardRegistrationRequires27(t *testing.T) {
	m, _ := backupFixture(t)
	_, _, e := m.ManagementRegistration(t.Context(), management.Application{Domain: "no.test", Type: "proxy", Health: "/"})
	if !errors.Is(e, agent.ErrActionSchema) {
		t.Fatal(e)
	}
}
