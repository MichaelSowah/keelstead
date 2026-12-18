// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

type processDocker struct {
	*stageDocker
	owners               map[string]string
	events               []string
	failStart, failDrain bool
}

func (d *processDocker) CheckCapacity(context.Context, string, map[string]int64, int64) error {
	return nil
}

func (d *processDocker) CheckNoWorker(_ context.Context, _ site.Site) error {
	if d.owners["worker"] != "" {
		return errors.New("unrecorded worker")
	}
	return nil
}

func (d *processDocker) RunningWorker(_ context.Context, _ site.Site, p site.Process) (string, error) {
	return "container-" + p.Generation, nil
}

func (d *processDocker) InspectProcess(_ context.Context, s site.Site, p site.Process) (string, error) {
	owner := d.owners[p.Role]
	if owner == "" {
		return "missing", nil
	}
	if owner != s.Active.ID {
		return "", errors.New("unexpected owner")
	}
	return "running", nil
}

func (d *processDocker) DrainProcess(ctx context.Context, s site.Site, p site.Process) error {
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("unbounded drain")
	}
	if d.failDrain {
		return context.DeadlineExceeded
	}
	if d.owners[p.Role] != "" {
		d.events = append(d.events, "drain "+p.Role+" "+s.Active.ID)
		delete(d.owners, p.Role)
	}
	return nil
}

func (d *processDocker) StartProcess(_ context.Context, s site.Site, p site.Process, env site.Environment) error {
	if d.failStart {
		return errors.New("interrupted start")
	}
	if d.owners[p.Role] != "" || s.Stopped || s.Domain != stageSource || s.Candidate.ID != s.Active.ID || !slices.Contains(env.Values, "LIVE_ONLY=production-test") || slices.Contains(env.Values, "STAGE_ONLY=isolated") {
		return errors.New("unsafe process start")
	}
	d.owners[p.Role] = s.Active.ID
	d.events = append(d.events, "start "+p.Role+" "+s.Active.ID)
	return nil
}

func processFixture(t *testing.T) (SiteManager, *processDocker, PromotionRequest) {
	t.Helper()
	m, sd, o := promotionFixture(t, "go", "go1.26.0")
	d := &processDocker{stageDocker: sd, owners: map[string]string{}}
	m.connect = func() (candidateEngine, error) { return d, nil }
	return m, d, o
}

func worker() site.Process {
	return site.Process{Role: "worker", Args: []string{"/probe", "worker"}, Enabled: true, GraceSeconds: 30}
}

type restartingWorker struct{ *processDocker }

func (d *processDocker) InspectProcessHealth(ctx context.Context, s site.Site, p site.Process) (string, error) {
	return d.InspectProcess(ctx, s, p)
}

func (d restartingWorker) InspectProcessHealth(ctx context.Context, s site.Site, p site.Process) (string, error) {
	if p.Role == "worker" {
		return "restarting", nil
	}
	return d.processDocker.InspectProcess(ctx, s, p)
}

func TestDoctorProcessHealth(t *testing.T) {
	m, d, _ := processFixture(t)
	must(t, m.SetProcess(t.Context(), stageSource, worker()))
	must(t, m.SetProcess(t.Context(), stageSource, schedulerProcess()))
	must(t, m.processHealth().Err)
	original := m.connect
	m.connect = func() (candidateEngine, error) { return restartingWorker{d}, nil }
	check := m.processHealth()
	if !errors.Is(check.Err, ErrProcessWarning) || !strings.Contains(check.Err.Error(), stageSource+" worker restarting") || strings.Contains(check.Err.Error(), "scheduler") {
		t.Fatal(check)
	}
	m.connect = original
	must(t, m.processHealth().Err)
	delete(d.owners, "worker")
	if err := m.processHealth().Err; !errors.Is(err, ErrProcessWarning) || !strings.Contains(err.Error(), stageSource+" worker missing") {
		t.Fatal(err)
	}
}

func TestWorkerHandoff(t *testing.T) {
	m, d, o := processFixture(t)
	ctx := t.Context()
	old := previewPromotion(t, m, o)
	if m.SetProcess(ctx, stageTarget, worker()) == nil {
		t.Fatal("enabled staging jobs")
	}
	must(t, m.SetProcess(ctx, stageSource, worker()))
	must(t, m.SetProcess(ctx, stageSource, worker()))
	if _, err := m.Promote(ctx, old, io.Discard); err == nil {
		t.Fatal("accepted superseded review")
	}
	first := d.owners["worker"]
	must(t, m.Reconcile(ctx))
	if len(d.events) != 1 || first == "" {
		t.Fatal("duplicate or missing worker")
	}
	must(t, m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		for _, domain := range []string{stageSource, stageTarget} {
			s, err := db.Site(domain)
			if err != nil {
				return err
			}
			rows, err := db.BackupRecords(ctx, s)
			if err != nil {
				return err
			}
			if (len(rows["processes"]) == 1) != (domain == stageSource) {
				t.Fatal("process backup scope")
			}
		}
		return nil
	}))
	_, err := m.Promote(ctx, previewPromotion(t, m, o), io.Discard)
	must(t, err)
	second := d.owners["worker"]
	must(t, m.Rollback(ctx, stageSource, 2))
	third := d.owners["worker"]
	live, err := m.recorded(stageSource)
	must(t, err)
	if first == second || third == first || third != live.Active.ID || !slices.Equal(d.events, []string{"start worker " + first, "drain worker " + first, "start worker " + second, "drain worker " + second, "start worker " + third}) {
		t.Fatal(d.events)
	}
	must(t, m.Lifecycle(ctx, stageSource, "stop", 3))
	must(t, m.Reconcile(ctx))
	if len(d.owners) != 0 {
		t.Fatal("revived stopped worker")
	}
	must(t, m.Lifecycle(ctx, stageSource, "start", 3))
	if d.owners["worker"] != third {
		t.Fatal("missing worker after start")
	}
	if m.Delete(ctx, stageSource, Confirmation(live)) == nil || d.owners["worker"] != third {
		t.Fatal("drained before checking for staging")
	}
	for _, domain := range []string{stageTarget, stageSource} {
		s, e := m.recorded(domain)
		must(t, e)
		if domain == stageSource {
			d.failDrain = true
			if m.Delete(ctx, domain, Confirmation(s)) == nil {
				t.Fatal("deleted while draining")
			}
			d.failDrain = false
			must(t, m.Reconcile(ctx))
		}
		must(t, m.Delete(ctx, domain, Confirmation(s)))
	}
	must(t, m.Reconcile(ctx))
	if len(d.owners) != 0 {
		t.Fatal("retired worker still running")
	}
}

func TestWorkerRetry(t *testing.T) {
	for _, failure := range []string{"timeout", "restore", "start", "disable"} {
		t.Run(failure, func(t *testing.T) {
			m, d, _ := processFixture(t)
			ctx := t.Context()
			must(t, m.SetProcess(ctx, stageSource, worker()))
			old := d.owners["worker"]
			if failure == "disable" {
				d.failDrain = true
				if m.SetProcess(ctx, stageSource, site.Process{Role: "worker"}) == nil {
					t.Fatal("lost failed drain")
				}
				d.failDrain = false
				must(t, m.Reconcile(ctx))
				if len(d.owners) != 0 || len(d.events) != 2 {
					t.Fatal("resurrected disabled worker")
				}
				return
			}
			c, err := m.Launch(ctx, stageSource, sourceImage, 1)
			must(t, err)
			run, cancel := context.WithCancel(ctx)
			defer cancel()
			switch failure {
			case "timeout":
				d.failDrain = true
			case "restore":
				r := m.router.(*testRoutes)
				r.reject = cancel
				r.failRestore = true
			case "start":
				d.failStart = true
			}
			err = m.Activate(run, stageSource, c.ID, "local", 1)
			if err == nil {
				t.Fatal("hidden handoff error")
			}
			s, e := m.recorded(stageSource)
			must(t, e)
			if failure == "start" {
				if s.Revision != 2 || !strings.Contains(err.Error(), "route committed") {
					t.Fatal(err)
				}
			} else if s.Active.ID != old {
				t.Fatal("switched despite failure")
			}
			if failure == "timeout" {
				status, e := m.ProcessStatus(ctx, stageSource, "worker")
				must(t, e)
				if !status.Draining || status.Deployment != old || len(d.events) != 1 {
					t.Fatal(status)
				}
			}
			d.failDrain, d.failStart = false, false
			m.router.(*testRoutes).failRestore = false
			must(t, m.Reconcile(ctx))
			must(t, m.Reconcile(ctx))
			if d.owners["worker"] != s.Active.ID || len(d.events) != 3 {
				t.Fatal(d.events)
			}
		})
	}
}

func (d *processDocker) RemoveExitedWorker(ctx context.Context, s site.Site, p site.Process) error {
	if d.owners[p.Role] != "" {
		return errors.New("worker still running")
	}
	return nil
}

func (d *processDocker) WorkerID(ctx context.Context, s site.Site, p site.Process) (string, error) {
	st, e := d.InspectProcess(ctx, s, p)
	if e != nil || st != "running" || p.Role != "worker" || !p.Draining {
		return "", errors.New("wrong worker")
	}
	return "worker-" + p.Generation, nil
}
func (d *processDocker) ForceWorker(ctx context.Context, s site.Site, p site.Process, expected string) error {
	if id, e := d.WorkerID(ctx, s, p); e != nil || id != expected {
		return errors.New("wrong target")
	}
	delete(d.owners, p.Role)
	return nil
}
func TestEmergencyWorkerRemoval(t *testing.T) {
	m, d, _ := processFixture(t)
	ctx := t.Context()
	must(t, m.SetProcess(ctx, stageSource, worker()))
	if _, e := m.ForceWorker(ctx, stageSource, ""); e == nil {
		t.Fatal("skipped graceful drain")
	}
	d.failDrain = true
	if e := m.SetProcess(ctx, stageSource, site.Process{Role: "worker"}); e == nil {
		t.Fatal("expected timeout")
	}
	token, e := m.ForceWorker(ctx, stageSource, "")
	must(t, e)
	if _, e = m.ForceWorker(ctx, stageSource, "stale"); e == nil || d.owners["worker"] == "" {
		t.Fatal("unconfirmed removal")
	}
	_, e = m.ForceWorker(ctx, stageSource, token)
	must(t, e)
	if _, e = m.ForceWorker(ctx, stageSource, token); e == nil {
		t.Fatal("replayed token")
	}
	if d.owners["worker"] != "" {
		t.Fatal("worker remained")
	}
}

func TestWorkerUpgradeRetainsLiveProcesses(t *testing.T) {
	m, d, o := processFixture(t)
	ctx := t.Context()
	must(t, m.SetProcess(ctx, stageSource, worker()))
	must(t, m.SetProcess(ctx, stageSource, schedulerProcess()))
	readProcesses := func(want int) []site.Process {
		t.Helper()
		var ps []site.Process
		must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			v, e := db.BackupSchema()
			if e != nil || v != want {
				t.Fatalf("version %d want %d: %v", v, want, e)
			}
			s, e := db.Site(stageSource)
			if e != nil {
				return e
			}
			ps, e = db.Processes(s)
			return e
		}))
		return ps
	}
	_, err := m.ProcessStatus(ctx, stageSource, "worker")
	must(t, err)
	must(t, m.processHealth().Err)
	_, err = m.Backup(ctx, "", "test")
	must(t, err)
	before := readProcesses(21)
	original := d.owners["worker"]
	conn := m.connect
	m.connect = func() (candidateEngine, error) { t.Fatal("upgrade contacted Docker"); return nil, nil }
	must(t, m.UpgradeWorkers(ctx))
	must(t, m.UpgradeWorkers(ctx))
	m.connect = conn
	for range 2 {
		must(t, m.Reconcile(ctx))
	}
	got := readProcesses(25)
	if len(got) != 2 || len(d.events) != 2 || got[0].Generation != before[0].Generation || got[1].Generation != before[1].Generation || !got[1].Legacy || got[1].Group != "default" || got[1].Slot != 1 || got[1].ContainerID == "" || got[1].DeploymentID != original {
		t.Fatal(got, d.events)
	}
	status, err := m.ProcessStatus(ctx, stageSource, "scheduler")
	must(t, err)
	if status.Owner != original || d.owners["scheduler"] != original {
		t.Fatal(status, d.owners)
	}
	_, err = m.Promote(ctx, previewPromotion(t, m, o), io.Discard)
	must(t, err)
	next := readProcesses(25)
	if next[1].Legacy || next[1].DeploymentID == original || next[1].GroupID != got[1].GroupID {
		t.Fatal(next)
	}
	must(t, m.Rollback(ctx, stageSource, 2))
	for _, p := range []site.Process{schedulerProcess(), worker()} {
		must(t, m.SetProcess(ctx, stageSource, site.Process{Role: p.Role}))
	}
	if ps := readProcesses(25); len(ps) != 0 {
		t.Fatal(ps)
	}
	for _, p := range []site.Process{worker(), schedulerProcess()} {
		must(t, m.SetProcess(ctx, stageSource, p))
	}
	if ps := readProcesses(25); len(ps) != 2 || ps[1].Legacy || ps[1].GroupID == got[1].GroupID {
		t.Fatal(ps)
	}
}

type createdWorker struct {
	*processDocker
	created bool
}

func (d *createdWorker) InspectProcess(ctx context.Context, s site.Site, p site.Process) (string, error) {
	if d.created {
		return "stopped", nil
	}
	return d.processDocker.InspectProcess(ctx, s, p)
}

func (d *createdWorker) DrainProcess(ctx context.Context, s site.Site, p site.Process) error {
	d.created = false
	return d.processDocker.DrainProcess(ctx, s, p)
}

func TestWorkerReconcileCreatedAndOrphaned(t *testing.T) {
	m, d, _ := processFixture(t)
	ctx := t.Context()
	must(t, m.UpgradeWorkers(ctx))
	d.owners["worker"] = "orphan"
	if err := m.Reconcile(ctx); err == nil || !strings.Contains(err.Error(), "unrecorded worker") || len(d.events) != 0 {
		t.Fatal(err, d.events)
	}
	delete(d.owners, "worker")
	d.failStart = true
	if err := m.SetProcess(ctx, stageSource, worker()); err == nil {
		t.Fatal("expected interrupted enable")
	}
	d.failStart = false
	// Docker created a container but the agent never started or bound it.
	d.owners["worker"] = "created"
	interrupted := &createdWorker{d, true}
	m.connect = func() (candidateEngine, error) { return interrupted, nil }
	must(t, m.Reconcile(ctx))
	must(t, m.Reconcile(ctx))
	active, err := m.recorded(stageSource)
	must(t, err)
	if interrupted.created || !slices.Equal(d.events, []string{"drain worker " + active.Active.ID, "start worker " + active.Active.ID}) {
		t.Fatal(d.events)
	}
}
