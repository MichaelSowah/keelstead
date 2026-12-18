// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

func handoffFixture(t *testing.T, n int) (SiteManager, *replicaDocker, PromotionRequest) {
	t.Helper()
	m, d, o := groupPromotionFixture(t)
	for _, g := range []string{"imports", "mail"} {
		p := groupRequest(g, n)
		p.GraceSeconds = 60
		must(t, m.SetProcess(t.Context(), stageSource, p))
	}
	must(t, m.SetProcess(t.Context(), stageSource, schedulerProcess()))
	return m, d, o
}

type timedDocker struct {
	*replicaDocker
	slow     bool
	arrivals chan struct{}
	gate     chan struct{}
}

func (d *timedDocker) DrainProcess(ctx context.Context, s site.Site, p site.Process) error {
	if p.Role == "worker" {
		end, ok := ctx.Deadline()
		if !ok || time.Until(end) < 59*time.Second {
			return errors.New("worker lost its grace period")
		}
		d.arrivals <- struct{}{}
		select {
		case <-d.gate:
		case <-time.After(3 * time.Second):
			return errors.New("serial drains")
		}
		if d.slow && replicaKey(p) == "mail/4" {
			// Return in the last 10 ms of the full grace window.
			time.Sleep(time.Until(end.Add(-10 * time.Millisecond)))
			if err := ctx.Err(); err != nil {
				return err
			}
		}
	}
	return d.replicaDocker.DrainProcess(ctx, s, p)
}
func (d *timedDocker) StartWorker(ctx context.Context, s site.Site, p site.Process, env site.Environment, b *engine.WorkerStarts) error {
	if err := d.StartProcess(ctx, s, p, env); err != nil {
		return err
	}
	b.Record(s.MemoryLimit())
	return nil
}
func (d *timedDocker) StartProcess(ctx context.Context, s site.Site, p site.Process, env site.Environment) error {
	if d.slow && p.Role == "scheduler" {
		time.Sleep(time.Second)
	}
	return d.replicaDocker.StartProcess(ctx, s, p, env)
}
func (d *timedDocker) Remove(ctx context.Context, s site.Site) error {
	if d.slow {
		time.Sleep(time.Second)
	}
	return d.replicaDocker.Remove(ctx, s)
}

func TestHandoffTiming(t *testing.T) {
	m, r, o := handoffFixture(t, 4)
	d := &timedDocker{replicaDocker: r, slow: os.Getenv("KEELSTEAD_TEST_HANDOFF_TIMING") == "1"}
	m.connect = func() (candidateEngine, error) { return d, nil }
	approved := previewPromotion(t, m, o)
	for i, action := range []string{"promotion", "rollback"} {
		d.arrivals = make(chan struct{}, 8)
		d.gate = make(chan struct{})
		before := d.removes
		start := time.Now()
		result := make(chan error, 1)
		go func() {
			if i == 0 {
				_, err := m.Promote(t.Context(), approved, io.Discard)
				result <- err
			} else {
				result <- m.Rollback(t.Context(), stageSource, 2)
			}
		}()
		timeout := time.After(5 * time.Second)
		for range 8 {
			select {
			case <-d.arrivals:
			case err := <-result:
				t.Fatalf("early return: %v", err)
			case <-timeout:
				t.Fatal("drains never overlapped")
			}
		}
		if len(d.live) != 8 || d.live["/0"] != "" {
			t.Fatal("scheduler still active")
		}
		for _, p := range replicas(t, m) {
			if p.Role == "worker" && !p.Draining {
				t.Fatal("intent missing", p)
			}
		}
		close(d.gate)
		must(t, <-result)
		elapsed := time.Since(start)
		t.Logf("%s including startup and web removal: %s", action, elapsed)
		minWait := time.Second
		if d.slow {
			minWait = 62990 * time.Millisecond
		}
		if elapsed < minWait || elapsed > minWait+7*time.Second || len(d.live) != 9 || d.removes != before+1 || d.starts[len(d.starts)-1] != "/0" {
			t.Fatal("handoff budget, cleanup or order", elapsed, d.live, d.removes, d.starts)
		}
	}
}

type tightDocker struct {
	*replicaDocker
	previous string
	removed  bool
	always   bool
	tries    map[string]int
}

func (d *tightDocker) Remove(ctx context.Context, s site.Site) error {
	if s.Candidate.ID != d.previous || d.removed {
		return fmt.Errorf("unexpected removal %s", s.Candidate.ID)
	}
	d.removed = true
	return d.replicaDocker.Remove(ctx, s)
}
func (d *tightDocker) StartProcess(ctx context.Context, s site.Site, p site.Process, env site.Environment) error {
	d.tries[replicaKey(p)]++
	if !d.removed || d.always {
		return fmt.Errorf("tight host: %w", engine.ErrInsufficientMemory)
	}
	return d.replicaDocker.StartProcess(ctx, s, p, env)
}
func TestHandoffMemoryRetry(t *testing.T) {
	for _, always := range []bool{false, true} {
		m, r, o := handoffFixture(t, 2)
		old, err := m.recorded(stageSource)
		must(t, err)
		d := &tightDocker{replicaDocker: r, previous: old.Active.ID, always: always, tries: map[string]int{}}
		m.connect = func() (candidateEngine, error) { return d, nil }
		_, err = m.Promote(t.Context(), previewPromotion(t, m, o), io.Discard)
		if !d.removed || d.tries["imports/1"] != 2 {
			t.Fatal(d.removed, d.tries, err)
		}
		if always {
			if !errors.Is(err, engine.ErrInsufficientMemory) || !strings.Contains(err.Error(), "revision 2") || len(d.live) != 0 {
				t.Fatal(err, d.live)
			}
		} else {
			must(t, err)
			if len(d.live) != 5 || d.tries["/0"] != 1 {
				t.Fatal(d.live, d.tries)
			}
		}
	}
}

type abortDocker struct {
	*replicaDocker
	bounded bool
}

// Keep the aborted candidate distinct from the live web container.
func (d *abortDocker) Create(context.Context, site.Site, site.Environment) (string, error) {
	return "interrupted", nil
}

func (d *abortDocker) StartProcess(ctx context.Context, s site.Site, p site.Process, env site.Environment) error {
	end, ok := ctx.Deadline()
	if !ok || time.Until(end) > 2*time.Minute {
		return errors.New("unbounded resume")
	}
	d.bounded = true
	return d.replicaDocker.StartProcess(ctx, s, p, env)
}

func TestHandoffAbort(t *testing.T) {
	for _, action := range []string{"promotion", "stop", "retire", "resume-error"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			m, r, o := handoffFixture(t, 2)
			if action == "retire" {
				stage, err := m.recorded(stageTarget)
				must(t, err)
				must(t, m.Delete(ctx, stageTarget, Confirmation(stage)))
			}
			d := &abortDocker{replicaDocker: r}
			m.connect = func() (candidateEngine, error) { return d, nil }
			old, err := m.recorded(stageSource)
			must(t, err)
			d.stuck["imports/1"] = true
			stuck := d.live["imports/1"]
			switch action {
			case "stop":
				err = m.Lifecycle(ctx, stageSource, "stop", 1)
			case "retire":
				err = m.Delete(ctx, stageSource, Confirmation(old))
			default:
				if action == "resume-error" {
					d.fail = "mail/1"
				}
				_, err = m.Promote(ctx, previewPromotion(t, m, o), io.Discard)
			}
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "imports slot 1") || !d.bounded {
				t.Fatal(err)
			}
			if action == "resume-error" && !strings.Contains(err.Error(), "start refused") {
				t.Fatal(err)
			}
			if d.live["imports/1"] != stuck || d.live["/0"] != "" || len(d.drains) != 5 || d.drains[0] != "/0" {
				t.Fatal("wrong abort", d.live, d.drains)
			}
			current, err := m.recorded(stageSource)
			must(t, err)
			if current.Active.ID != old.Active.ID || current.Stopped || current.Revision != 1 {
				t.Fatal("changed production")
			}
			for _, p := range replicas(t, m) {
				k := replicaKey(p)
				if p.Draining != (k == "imports/1") {
					t.Fatal("bad intent", k)
				}
				if p.Role == "worker" && k != d.fail && (d.live[k] == "" || d.identities[k].DeploymentID != old.Active.ID || p.ContainerID != d.live[k]) {
					t.Fatal("lost worker", k, d.live)
				}
			}
			d.fail = ""
			delete(d.stuck, "imports/1")
			must(t, m.Reconcile(ctx))
			assertOwner(t, m, old.Active.ID)
		})
	}
}

func TestHandoffSchedulerFailure(t *testing.T) {
	m, d, o := handoffFixture(t, 2)
	before := replicas(t, m)
	d.stuck["/0"] = true
	_, err := m.Promote(t.Context(), previewPromotion(t, m, o), io.Discard)
	if !errors.Is(err, context.DeadlineExceeded) || len(d.drains) != 1 || len(d.starts) != 5 {
		t.Fatal(err, d.drains, d.starts)
	}
	for i, p := range replicas(t, m) {
		if p.Draining != (p.Role == "scheduler") || p.ContainerID != before[i].ContainerID {
			t.Fatal("lost an unsignalled binding", p)
		}
	}
}

func TestHandoffPreservesRunningScheduler(t *testing.T) {
	check := func(t *testing.T, m SiteManager, d *replicaDocker, id string, err error, worker string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), worker) || strings.Contains(err.Error(), "scheduler") {
			t.Errorf("expected a worker failure, got %v", err)
		}
		status, e := m.ProcessStatus(t.Context(), stageSource, "scheduler")
		must(t, e)
		if id == "" || d.live["/0"] != id || len(d.drains) != 0 || status.State != "running" || status.Draining || status.BlockedBy != "" || status.Deployment != d.identities["/0"].DeploymentID || status.Owner != status.Deployment {
			t.Fatalf("scheduler changed from %q to %q, drains %v, status %+v", id, d.live["/0"], d.drains, status)
		}
		if e = m.processHealth().Err; !errors.Is(e, ErrProcessWarning) || !strings.Contains(e.Error(), worker) || strings.Contains(e.Error(), "scheduler waiting") {
			t.Fatal(e)
		}
	}
	t.Run("scale-up memory refusal", func(t *testing.T) {
		m, r, _ := handoffFixture(t, 2)
		id := r.live["/0"]
		d := &tightDocker{replicaDocker: r, tries: map[string]int{}}
		m.connect = func() (candidateEngine, error) { return d, nil }
		err := m.ScaleWorkers(t.Context(), stageSource, "mail", 3)
		if !errors.Is(err, engine.ErrInsufficientMemory) || d.tries["mail/3"] != 1 {
			t.Fatal(err, d.tries)
		}
		check(t, m, r, id, err, "worker mail slot 3")
	})
	t.Run("crash loop in another group", func(t *testing.T) {
		m, d, _ := handoffFixture(t, 2)
		id := d.live["/0"]
		d.restarting = "imports/1"
		check(t, m, d, id, m.Reconcile(t.Context()), "worker imports slot 1")
	})
	t.Run("schema 21 missing worker", func(t *testing.T) {
		m, base, _ := processFixture(t)
		d := &replicaDocker{processDocker: base, live: map[string]string{}, identities: map[string]site.Process{}}
		m.connect = func() (candidateEngine, error) { return d, nil }
		must(t, m.SetProcess(t.Context(), stageSource, worker()))
		must(t, m.SetProcess(t.Context(), stageSource, schedulerProcess()))
		must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			v, e := db.BackupSchema()
			if e == nil && v != 21 {
				t.Fatalf("expected schema 21, got %d", v)
			}
			return e
		}))
		id := d.live["/0"]
		delete(d.live, "default/1")
		d.fail = "default/1"
		check(t, m, d, id, m.Reconcile(t.Context()), "worker")
	})
}

func TestHandoffMissingSchedulerStartRefused(t *testing.T) {
	m, d, _ := handoffFixture(t, 2)
	delete(d.live, "/0")
	d.fail = "/0"
	for range 2 {
		err := m.Reconcile(t.Context())
		if err == nil || !strings.Contains(err.Error(), "scheduled tasks are off") || !strings.Contains(err.Error(), "start refused") {
			t.Fatal(err)
		}
	}
	d.fail = ""
	must(t, m.Reconcile(t.Context()))
	if d.live["/0"] == "" {
		t.Fatal("scheduler still absent after repair")
	}
}

func TestHandoffExitedSchedulerWaitsForWorkers(t *testing.T) {
	m, d, _ := handoffFixture(t, 2)
	d.exited = map[string]bool{"/0": true}
	d.restarting = "mail/1"
	count := len(d.starts)
	if err := m.Reconcile(t.Context()); err == nil || !strings.Contains(err.Error(), "scheduled tasks are off") || len(d.starts) != count {
		t.Fatal(err, d.starts)
	}
	status, err := m.ProcessStatus(t.Context(), stageSource, "scheduler")
	must(t, err)
	if !strings.Contains(status.BlockedBy, "worker mail slot 1") || status.Deployment != "" {
		t.Fatal(status)
	}
}

func TestHandoffFailedGroup(t *testing.T) {
	m, d, o := handoffFixture(t, 2)
	d.fail = "imports/1"
	req := queuedPromotion(previewPromotion(t, m, o))
	a, stop := labAgent(t, m)
	a.call("submit", "", &req)
	result := a.wait(req.ID, "switched")
	stop()
	const slot = "worker imports slot 1"
	if !strings.Contains(result.Result, "revision 2") || !strings.Contains(result.Result, slot) || strings.Contains(result.Result, "start refused") {
		t.Fatal(result)
	}
	if len(d.live) != 3 || d.live["/0"] != "" || d.live["imports/2"] == "" || d.live["mail/2"] == "" {
		t.Fatal(d.live)
	}
	status, err := m.ProcessStatus(t.Context(), stageSource, "scheduler")
	must(t, err)
	if !strings.Contains(status.BlockedBy, slot) || status.Deployment != "" {
		t.Fatal(status)
	}
	if err = m.processHealth().Err; !errors.Is(err, ErrProcessWarning) || !strings.Contains(err.Error(), "scheduler waiting for "+slot) {
		t.Fatal(err)
	}
	delete(d.live, "mail/1")
	if err := m.Reconcile(t.Context()); err == nil || !strings.Contains(err.Error(), "scheduled tasks are off") || d.live["mail/1"] == "" || d.live["/0"] != "" {
		t.Fatal("expected a repaired sibling and a scheduler warning", err, d.live)
	}
	d.fail = ""
	must(t, m.Reconcile(t.Context()))
	must(t, m.processHealth().Err)
	live, err := m.recorded(stageSource)
	must(t, err)
	assertOwner(t, m, live.Active.ID)
}

func TestHandoffSurplusDoesNotBlockRepair(t *testing.T) {
	m, d, _ := handoffFixture(t, 2)
	d.stuck["mail/2"] = true
	for _, repair := range []func() error{
		func() error { return m.ScaleWorkers(t.Context(), stageSource, "mail", 1) },
		func() error { return m.Reconcile(t.Context()) },
	} {
		delete(d.live, "mail/1")
		if err := repair(); !errors.Is(err, context.DeadlineExceeded) || d.live["mail/1"] == "" || d.live["/0"] == "" {
			t.Fatal(err, d.live)
		}
	}
}

func TestHandoffStalePlan(t *testing.T) {
	m, d, o := handoffFixture(t, 2)
	ctx := t.Context()
	for _, change := range []func(){
		func() { must(t, m.ScaleWorkers(ctx, stageSource, "mail", 3)) },
		func() {
			must(t, m.SetProcess(ctx, stageSource, site.Process{Role: "worker", Group: "imports"}))
			p := groupRequest("imports", 2)
			p.Args = []string{"new-command"}
			must(t, m.SetProcess(ctx, stageSource, p))
		},
		func() { must(t, m.SetProcess(ctx, stageSource, site.Process{Role: "scheduler"})) },
	} {
		old := previewPromotion(t, m, o)
		change()
		n := len(d.drains)
		if _, err := m.Promote(ctx, old, io.Discard); err == nil || !strings.Contains(err.Error(), "plan changed") || len(d.drains) != n {
			t.Fatal("superseded promotion", err)
		}
		if _, err := os.Stat(m.host.backups()); !os.IsNotExist(err) {
			t.Fatal("started safety backup")
		}
	}
}

type orphanDocker struct{ *replicaDocker }

func (d orphanDocker) CheckNoWorker(context.Context, site.Site) error {
	return errors.New("conflicting worker container \"orphan-123\"")
}

func TestHandoffDoctorContainerID(t *testing.T) {
	m, r := replicaFixture(t)
	m.connect = func() (candidateEngine, error) { return orphanDocker{r}, nil }
	if err := m.processHealth().Err; !errors.Is(err, ErrProcessWarning) || !strings.Contains(err.Error(), "orphan-123") {
		t.Fatal(err)
	}
	m.connect = func() (candidateEngine, error) { return r, nil }
	must(t, m.SetProcess(t.Context(), stageSource, groupRequest("mail", 2)))
	r.live["unknown/1"] = "foreign-123"
	r.identities["unknown/1"] = site.Process{Role: "worker", GroupID: "other", Slot: 1}
	if err := m.processHealth().Err; !errors.Is(err, ErrProcessWarning) || !strings.Contains(err.Error(), "foreign-123") || !strings.Contains(err.Error(), "worker mail slot") {
		t.Fatal(err)
	}
}

func TestHandoffCleanupFailure(t *testing.T) {
	m, r, o := handoffFixture(t, 2)
	old, err := m.recorded(stageSource)
	must(t, err)
	d := &tightDocker{replicaDocker: r, previous: old.Active.ID, always: true, tries: map[string]int{}}
	d.removeErr = errors.New("old web still running")
	m.connect = func() (candidateEngine, error) { return d, nil }
	_, err = m.Promote(t.Context(), previewPromotion(t, m, o), io.Discard)
	if !errors.Is(err, d.removeErr) || !errors.Is(err, engine.ErrInsufficientMemory) || len(d.tries) != 4 {
		t.Fatal(err, d.tries)
	}
	for _, n := range d.tries {
		if n != 1 {
			t.Fatal("retried without freeing memory")
		}
	}
	d.removeErr = nil
	m.connect = func() (candidateEngine, error) { return r, nil }
	must(t, m.Reconcile(t.Context()))
	live, err := m.recorded(stageSource)
	must(t, err)
	if live.Revision != 2 || len(r.live) != 5 {
		t.Fatal(live.Revision, r.live)
	}
	assertOwner(t, m, live.Active.ID)
}

type shortLivedWorker struct{ *replicaDocker }

func (d shortLivedWorker) StartWorker(ctx context.Context, s site.Site, p site.Process, env site.Environment, b *engine.WorkerStarts) error {
	if err := d.StartProcess(ctx, s, p, env); err != nil {
		return err
	}
	b.Record(s.MemoryLimit())
	if replicaKey(p) == "mail/2" {
		delete(d.live, "imports/1")
	}
	return nil
}

func TestHandoffRechecksBeforeScheduler(t *testing.T) {
	m, r, o := handoffFixture(t, 2)
	m.connect = func() (candidateEngine, error) { return shortLivedWorker{r}, nil }
	_, err := m.Promote(t.Context(), previewPromotion(t, m, o), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "imports slot 1 missing") || !strings.Contains(err.Error(), "scheduler was not started") || r.live["/0"] != "" || len(r.live) != 3 {
		t.Fatal(err, r.live)
	}
}
