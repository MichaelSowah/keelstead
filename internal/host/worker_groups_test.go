// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

type replicaDocker struct {
	*processDocker
	mu             sync.Mutex
	live           map[string]string
	stuck          map[string]bool
	starts, forced []string
	fail           string
	over           bool
	desired        map[string]int64
	extra          int64
	arrived        chan string
	release        chan struct{}
}

func replicaFixture(t *testing.T) (SiteManager, *replicaDocker) {
	t.Helper()
	m, d, _ := processFixture(t)
	r := &replicaDocker{processDocker: d, live: map[string]string{}, stuck: map[string]bool{}}
	m.connect = func() (candidateEngine, error) { return r, nil }
	must(t, m.UpgradeWorkers(t.Context()))
	return m, r
}
func replicaKey(p site.Process) string { return fmt.Sprintf("%s/%d", p.Group, p.Slot) }
func (r *replicaDocker) CheckCapacity(_ context.Context, _ string, w map[string]int64, n int64) error {
	r.desired, r.extra = w, n
	if r.over {
		return engine.ErrOvercommit
	}
	return nil
}
func (r *replicaDocker) InspectProcess(_ context.Context, _ site.Site, p site.Process) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.live[replicaKey(p)] == "" {
		return "missing", nil
	}
	return "running", nil
}
func (r *replicaDocker) InspectProcessHealth(ctx context.Context, s site.Site, p site.Process) (string, error) {
	return r.InspectProcess(ctx, s, p)
}

func (r *replicaDocker) StartProcess(_ context.Context, _ site.Site, p site.Process, _ site.Environment) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := replicaKey(p)
	if r.fail == k || r.live[k] != "" {
		return errors.New("start refused")
	}
	r.starts = append(r.starts, k)
	r.live[k] = fmt.Sprintf("id-%d", len(r.starts))
	return nil
}
func (r *replicaDocker) RunningWorker(_ context.Context, _ site.Site, p site.Process) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.live[replicaKey(p)], nil
}
func (r *replicaDocker) DrainProcess(ctx context.Context, _ site.Site, p site.Process) error {
	k := replicaKey(p)
	if r.arrived != nil {
		r.arrived <- k
		select {
		case <-r.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stuck[k] {
		return context.DeadlineExceeded
	}
	delete(r.live, k)
	return nil
}
func (r *replicaDocker) WorkerID(ctx context.Context, s site.Site, p site.Process) (string, error) {
	return r.RunningWorker(ctx, s, p)
}
func (r *replicaDocker) ForceWorker(_ context.Context, _ site.Site, p site.Process, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := replicaKey(p)
	if id == "" || id != r.live[k] {
		return errors.New("changed container")
	}
	r.forced = append(r.forced, k)
	delete(r.live, k)
	return nil
}
func replicas(t *testing.T, m SiteManager) (ps []site.Process) {
	t.Helper()
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		s, err := db.Site(stageSource)
		if err != nil {
			return err
		}
		ps, err = db.Processes(s)
		return err
	}))
	return ps
}
func groupRequest(name string, n int) site.Process {
	p := worker()
	p.Group, p.Replicas = name, n
	return p
}

func TestGroupDisablePreservesStuckSlot(t *testing.T) {
	ctx := t.Context()
	m, d := replicaFixture(t)
	must(t, m.SetProcess(ctx, stageSource, groupRequest("mail", 4)))
	d.stuck["mail/2"] = true
	d.arrived = make(chan string, 4)
	d.release = make(chan struct{})
	result := make(chan error, 1)
	go func() { result <- m.SetProcess(ctx, stageSource, site.Process{Role: "worker", Group: "mail"}) }()
	wait := time.After(3 * time.Second)
	for range 4 {
		select {
		case <-d.arrived:
		case <-wait:
			close(d.release)
			t.Fatal("serial drain")
		}
	}
	ps := replicas(t, m)
	if len(ps) != 4 {
		t.Fatal(len(ps))
	}
	for _, p := range ps {
		if !p.Draining || p.Enabled || p.ContainerID == "" {
			t.Fatal(p)
		}
	}
	close(d.release)
	if err := <-result; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	left := replicas(t, m)
	if len(left) != 1 || left[0].Slot != 2 || !left[0].Draining || left[0].ContainerID != ps[1].ContainerID || left[0].ContainerID != d.live["mail/2"] || len(d.live) != 1 {
		t.Fatal(left, d.live)
	}
	groups, err := m.WorkerGroups(ctx, stageSource)
	must(t, err)
	if len(groups) != 1 || groups[0].Desired != 0 || groups[0].Running != 1 || groups[0].Draining != 1 || groups[0].Slots[0].Number != 2 || groups[0].Slots[0].Container != left[0].ContainerID {
		t.Fatal(groups)
	}

	token, err := m.ForceWorkerGroup(ctx, stageSource, "mail", "")
	must(t, err)
	_, err = m.ForceWorkerGroup(ctx, stageSource, "mail", token)
	must(t, err)
	if len(replicas(t, m)) != 0 || len(d.live) != 0 || !slices.Equal(d.forced, []string{"mail/2"}) {
		t.Fatal(d.live, d.forced)
	}
}

func TestGroupScaleAndForceSet(t *testing.T) {
	ctx := t.Context()
	m, d := replicaFixture(t)
	must(t, m.SetProcess(ctx, stageSource, groupRequest("imports", 1)))
	must(t, m.SetProcess(ctx, stageSource, groupRequest("mail", 2)))
	if err := m.SetProcess(ctx, stageSource, groupRequest("mail", 4)); err == nil || !strings.Contains(err.Error(), "--scale") {
		t.Fatal(err)
	}
	must(t, m.SetProcess(ctx, stageSource, groupRequest("mail", 0)))
	must(t, m.ScaleWorkers(ctx, stageSource, "mail", 5))
	must(t, m.ScaleWorkers(ctx, stageSource, "mail", 5))
	if !slices.Equal(d.starts, []string{"imports/1", "mail/1", "mail/2", "mail/3", "mail/4", "mail/5"}) {
		t.Fatal(d.starts)
	}
	if d.extra != 768 || len(d.desired) != 5 {
		t.Fatal(d.extra, d.desired)
	}
	d.stuck = map[string]bool{"mail/3": true, "mail/4": true, "mail/5": true}
	if err := m.ScaleWorkers(ctx, stageSource, "mail", 2); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	old, e := m.ForceWorkerGroup(ctx, stageSource, "mail", "")
	must(t, e)
	delete(d.stuck, "mail/3")
	if err := m.ScaleWorkers(ctx, stageSource, "mail", 2); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if _, e = m.ForceWorkerGroup(ctx, stageSource, "mail", old); e == nil || len(d.forced) > 0 {
		t.Fatal("stale set accepted")
	}
	token, e := m.ForceWorkerGroup(ctx, stageSource, "mail", "")
	must(t, e)
	last := d.live["mail/5"]
	d.live["mail/5"] = "changed"
	if _, e = m.ForceWorkerGroup(ctx, stageSource, "mail", token); e == nil || len(d.forced) > 0 {
		t.Fatal("partially forced changed set")
	}
	d.live["mail/5"] = last
	_, e = m.ForceWorkerGroup(ctx, stageSource, "mail", token)
	must(t, e)
	if !slices.Equal(d.forced, []string{"mail/4", "mail/5"}) || len(replicas(t, m)) != 3 || d.live["imports/1"] != "id-1" || d.live["mail/2"] != "id-3" {
		t.Fatal(d.forced, d.live)
	}
}

func TestGroupStartRecoveryAndReservations(t *testing.T) {
	m, d := replicaFixture(t)
	ctx := t.Context()
	d.fail = "mail/2"
	if err := m.SetProcess(ctx, stageSource, groupRequest("mail", 3)); err == nil || len(d.live) != 2 || len(replicas(t, m)) != 3 {
		t.Fatal(err, d.live)
	}
	d.fail = ""
	must(t, m.Reconcile(ctx))
	if !slices.Equal(d.starts, []string{"mail/1", "mail/3", "mail/2"}) {
		t.Fatal(d.starts)
	}
	must(t, m.ScaleWorkers(ctx, stageSource, "mail", 1))
	finish := slowCapture(t, m, stageSource, stageSource)
	if err := m.ScaleWorkers(scaledWait(ctx), stageSource, "mail", 2); !errors.Is(err, ErrAdmissionTimeout) {
		t.Fatal(err)
	}
	_, err := finish()
	must(t, err)
	done := make(chan error, 4)
	for range 4 {
		go func() { done <- m.ScaleWorkers(ctx, stageSource, "mail", 3) }()
	}
	for range 4 {
		must(t, <-done)
	}
	if len(d.starts) != 5 || len(d.live) != 3 {
		t.Fatal(d.starts)
	}
}

func TestGroupOvercommit(t *testing.T) {
	m, d := replicaFixture(t)
	ctx := t.Context()
	must(t, m.SetProcess(ctx, stageSource, groupRequest("mail", 2)))
	d.over = true
	for _, err := range []error{m.ScaleWorkers(ctx, stageSource, "mail", 3), m.SetProcess(ctx, stageSource, groupRequest("imports", 2)), m.SetProcess(ctx, stageSource, schedulerProcess())} {
		if !errors.Is(err, engine.ErrOvercommit) {
			t.Fatal(err)
		}
	}
	if ps := replicas(t, m); len(ps) != 2 || ps[0].Replicas != 2 || len(d.starts) != 2 {
		t.Fatal(ps, d.starts)
	}
	must(t, m.ScaleWorkers(ctx, stageSource, "mail", 1))
	must(t, m.Reconcile(ctx))
	c, err := m.Launch(ctx, stageSource, stageRepo+"@sha256:"+strings.Repeat("c", 64), 1)
	must(t, err)
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 1))
	var warning string
	must(t, m.Rollback(WithCapacityWarning(ctx, func(w string) { warning = w }), stageSource, 2))
	if !strings.Contains(warning, engine.ErrOvercommit.Error()) || len(d.live) != 1 {
		t.Fatal(warning, d.live)
	}
}

func TestWorkerGroupBounds(t *testing.T) {
	m, d := replicaFixture(t)
	for _, g := range []string{"Upper", "-name", "name-", "a_b", "a/b", strings.Repeat("x", 33)} {
		if m.SetProcess(t.Context(), stageSource, groupRequest(g, 1)) == nil {
			t.Fatal(g)
		}
	}
	for _, n := range []int{-1, 0, 33} {
		if m.ScaleWorkers(t.Context(), stageSource, "mail", n) == nil {
			t.Fatal(n)
		}
	}
	bad := schedulerProcess()
	bad.Group = "mail"
	if m.SetProcess(t.Context(), stageSource, bad) == nil {
		t.Fatal("grouped scheduler")
	}
	if len(replicas(t, m)) != 0 || len(d.starts) != 0 {
		t.Fatal("invalid request persisted")
	}
	g := strings.Repeat("x", 30) + "-1"
	must(t, m.SetProcess(t.Context(), stageSource, groupRequest(g, 32)))
	if len(replicas(t, m)) != 32 {
		t.Fatal("missing slots")
	}
}

func TestWorkerGroupIntentRecovery(t *testing.T) {
	m, d := replicaFixture(t)
	ctx := t.Context()
	must(t, m.SetProcess(ctx, stageSource, groupRequest("mail", 4)))
	ps := replicas(t, m)
	// Simulate process exit after persisting the target but before signalling.
	must(t, m.updateSite(ctx, stageSource, false, func(db *inventory.Store, s site.Site) error {
		return db.ResizeWorker(s, ps[0], 2)
	}))
	must(t, m.Reconcile(ctx))
	got := replicas(t, m)
	if len(got) != 2 || got[0].ContainerID != ps[0].ContainerID || got[1].ContainerID != ps[1].ContainerID || len(d.live) != 2 || len(d.starts) != 4 {
		t.Fatal(got, d.starts)
	}
}
