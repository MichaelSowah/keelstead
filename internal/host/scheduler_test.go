// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

func schedulerProcess() site.Process {
	return site.Process{Role: "scheduler", Args: []string{"/probe", "scheduler"}, GraceSeconds: 30, Enabled: true}
}

func assertOwner(t *testing.T, m SiteManager, want string) {
	t.Helper()
	status, err := m.ProcessStatus(t.Context(), stageSource, "scheduler")
	must(t, err)
	if status.Owner != want || status.Deployment != want {
		t.Fatalf("scheduler status %+v, expected %q", status, want)
	}
}

func TestSingleScheduler(t *testing.T) {
	ctx := t.Context()
	m, d, o := processFixture(t)
	if m.SetProcess(ctx, stageTarget, schedulerProcess()) == nil {
		t.Fatal("staging claimed scheduler")
	}
	must(t, m.SetProcess(ctx, stageSource, worker()))
	stale := previewPromotion(t, m, o)
	done := make(chan error, 4)
	for range 4 {
		go func() { done <- m.SetProcess(ctx, stageSource, schedulerProcess()) }()
	}
	for range 4 {
		must(t, <-done)
	}
	if len(d.events) != 2 {
		t.Fatal("duplicate startup", d.events)
	}
	if _, err := m.Promote(ctx, stale, io.Discard); err == nil {
		t.Fatal("missing scheduler in review")
	}
	old := d.owners["worker"]
	assertOwner(t, m, old)
	_, err := m.Promote(ctx, previewPromotion(t, m, o), io.Discard)
	must(t, err)
	next := d.owners["worker"]
	assertOwner(t, m, next)
	if old == next || !slices.Equal(d.events[2:], []string{"drain scheduler " + old, "drain worker " + old, "start worker " + next, "start scheduler " + next}) {
		t.Fatal(d.events)
	}
	must(t, m.Rollback(ctx, stageSource, 2))
	restore := d.owners["worker"]
	assertOwner(t, m, restore)
	if restore == old || restore == next || len(d.events) != 10 {
		t.Fatal(d.events)
	}
	must(t, m.Lifecycle(ctx, stageSource, "stop", 3))
	assertOwner(t, m, "")
	must(t, m.Reconcile(ctx))
	assertOwner(t, m, "")
	must(t, m.Lifecycle(ctx, stageSource, "start", 3))
	assertOwner(t, m, restore)
	must(t, m.SetProcess(ctx, stageSource, site.Process{Role: "scheduler"}))
	must(t, m.Reconcile(ctx))
	assertOwner(t, m, "")
	if d.owners["worker"] != restore {
		t.Fatal("disabling scheduler disturbed worker")
	}
}

func TestInterruptedSchedulerTransfer(t *testing.T) {
	for _, commit := range []bool{false, true} {
		m, d, _ := processFixture(t)
		ctx := t.Context()
		must(t, m.SetProcess(ctx, stageSource, schedulerProcess()))
		old := d.owners["scheduler"]
		c, err := m.Launch(ctx, stageSource, sourceImage, 1)
		must(t, err)
		// Inject a crash after routing but on either side of the SQLite commit.
		must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
			s, e := db.Site(stageSource)
			if e != nil {
				return e
			}
			before, after, _, e := configs(db, s, "local")
			if e != nil {
				return e
			}
			p, e := db.BeginRoute(s, "local", "site.activate")
			if e != nil {
				return e
			}
			if e = m.syncProcesses(ctx, db, s, true, ""); e != nil {
				return e
			}
			if e = m.router.Install(ctx, before, after, false); e != nil {
				return e
			}
			if commit {
				return db.CommitRoute(p)
			}
			return nil
		}))
		if len(d.owners) != 0 {
			t.Fatal("scheduler crossed switch")
		}
		must(t, m.Reconcile(ctx))
		must(t, m.Reconcile(ctx))
		want := old
		if commit {
			want = c.ID
		}
		assertOwner(t, m, want)
		if len(d.events) != 3 {
			t.Fatal(d.events)
		}
	}
}

func TestCIProcessRetry(t *testing.T) {
	ctx := t.Context()
	m, d, _ := processFixture(t)
	grant, err := m.BindCI(stageSource, "local", "integration")
	must(t, err)
	must(t, m.SetProcess(ctx, stageSource, worker()))
	must(t, m.SetProcess(ctx, stageSource, schedulerProcess()))
	d.failStart = true
	if _, err = m.DeployCI(ctx, grant, sourceImage, 1); err == nil {
		t.Fatal("masked failed worker start")
	}
	status, err := m.CIStatus(grant)
	must(t, err)
	if status.Revision != 2 || len(d.owners) != 0 {
		t.Fatal("failed startup changed route or scheduled jobs")
	}
	d.failStart = false
	must(t, m.Reconcile(ctx))
	assertOwner(t, m, status.Job)
	if d.owners["worker"] != status.Job {
		t.Fatal("worker missed committed CI deployment")
	}
}

func TestSchedulerDisableSurvivesWorkerFailure(t *testing.T) {
	ctx := t.Context()
	m, d, _ := processFixture(t)
	must(t, m.SetProcess(ctx, stageSource, worker()))
	must(t, m.SetProcess(ctx, stageSource, schedulerProcess()))
	d.failDrain = true
	if err := m.SetProcess(ctx, stageSource, site.Process{Role: "scheduler"}); err == nil {
		t.Fatal("unconfirmed scheduler stop")
	}
	d.failDrain = false
	delete(d.owners, "worker")
	d.failStart = true
	if err := m.Reconcile(ctx); err == nil {
		t.Fatal("missing worker failure")
	}
	assertOwner(t, m, "")
	if len(d.owners) != 0 {
		t.Fatal("worker failure blocked scheduler disable")
	}
}

func TestSchedulerRefusesUncertainOwnership(t *testing.T) {
	ctx := t.Context()
	m, d, _ := processFixture(t)
	must(t, m.SetProcess(ctx, stageSource, schedulerProcess()))
	old := d.owners["scheduler"]
	must(t, m.SetProcess(ctx, stageSource, worker()))
	d.owners["scheduler"] = "foreign"
	if m.Reconcile(ctx) == nil || d.owners["scheduler"] != "foreign" {
		t.Fatal("adopted conflicting scheduler")
	}
	d.owners["scheduler"] = old
	d.failDrain = true
	err := m.Lifecycle(ctx, stageSource, "restart", 1)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	status, err := m.ProcessStatus(ctx, stageSource, "scheduler")
	must(t, err)
	if status.Owner != "" || !status.Draining || status.Deployment != old || d.owners["worker"] != old || len(d.events) != 2 {
		t.Fatal(status, d.events)
	}
	d.failDrain = false
	must(t, m.Reconcile(ctx))
	assertOwner(t, m, old)
}

func TestSchedulerRetryWaitsForEnabledWorker(t *testing.T) {
	m, d, req := processFixture(t)
	ctx := t.Context()
	must(t, m.SetProcess(ctx, stageSource, worker()))
	must(t, m.SetProcess(ctx, stageSource, schedulerProcess()))
	approved := previewPromotion(t, m, req)
	d.failStart = true
	if _, err := m.Promote(ctx, approved, io.Discard); err == nil {
		t.Fatal("expected worker startup failure")
	} else {
		t.Log(err)
	}
	live, err := m.recorded(stageSource)
	must(t, err)
	if live.Revision != 2 || len(d.owners) != 0 {
		t.Fatal("expected inactive processes on new release")
	}
	if err = m.SetProcess(ctx, stageSource, schedulerProcess()); err == nil || len(d.owners) != 0 {
		t.Fatal("scheduler started during failed worker retry")
	}
	d.failStart = false
	prior := len(d.events)
	// An identical scheduler enable is a documented retry.
	err = m.SetProcess(ctx, stageSource, schedulerProcess())
	must(t, err)
	if !slices.Equal(d.events[prior:], []string{"start worker " + live.Active.ID, "start scheduler " + live.Active.ID}) {
		t.Fatal(d.events)
	}
	must(t, m.Reconcile(ctx))
	if d.owners["worker"] != live.Active.ID || d.owners["scheduler"] != live.Active.ID {
		t.Fatal("incomplete handoff")
	}
}
