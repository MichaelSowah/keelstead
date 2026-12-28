// SPDX-License-Identifier: AGPL-3.0-only
package host

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func TestDashboardSchedulerDrain(t *testing.T) {
	for _, op := range []string{"activate", "restart", "stop", "scheduler-disable"} {
		t.Run(op, func(t *testing.T) {
			m, s, d := runtimeFixture(t)
			s = applyDeployment(t, m, s, "scheduler-enable", management.Selection{Definition: "laravel-scheduler-v1", Drain: 1})
			in := management.Selection{}
			if op == "activate" {
				s = applyDeployment(t, m, s, "launch", management.Selection{Digest: "sha256:" + strings.Repeat("b", 64)})
				in = management.Selection{Candidate: s.Candidate.ID, Visibility: "local"}
			}
			d.stuck["/0"] = true
			id := d.live["/0"]
			j, r := reviewDeployment(t, m, s, op, in)
			got := m.Execute(t.Context(), j, r, func() bool { return true })
			want := agent.Result{State: agent.Failed, Info: "scheduler_drain_pending"}
			if op == "stop" {
				want.State = agent.Review
			}
			if op == "scheduler-disable" {
				want.Info = "drain_pending"
			}
			if got != want || m.Recover(j) != want {
				t.Fatalf("%s: %+v recovered %+v", op, got, m.Recover(j))
			}
			after, e := m.recorded(s.Domain)
			must(t, e)
			if after.Active.ID != s.Active.ID || after.Stopped || id == "" || d.live["/0"] != id {
				t.Fatal("changed while draining")
			}
			delete(d.stuck, "/0")
			must(t, m.removeLeft(t.Context()))
			must(t, m.Reconcile(t.Context()))
			if now, e := m.recorded(s.Domain); e != nil || now.Candidate.ID != after.Candidate.ID || now.Candidate.Step != after.Candidate.Step {
				t.Fatal("the page says that this copy waits", now.Candidate, e)
			}
		})
	}
}

// The old copy stays online and the job names the reason.
func TestDashboardWorkerDrain(t *testing.T) {
	for _, op := range []string{"activate", "restart"} {
		t.Run(op, func(t *testing.T) {
			m, s, d := runtimeFixture(t)
			s = applyDeployment(t, m, s, "worker-enable", management.Selection{Group: "default", Definition: "laravel-queue-v1", Queues: "default", Replicas: 1, Drain: 1})
			in := management.Selection{}
			if op == "activate" {
				s = applyDeployment(t, m, s, "launch", management.Selection{Digest: "sha256:" + strings.Repeat("b", 64)})
				in = management.Selection{Candidate: s.Candidate.ID, Visibility: "local"}
			}
			for key := range d.live {
				d.stuck[key] = true
			}
			j, r := reviewDeployment(t, m, s, op, in)
			want := agent.Result{State: agent.Failed, Info: "worker_drain_pending"}
			if got := m.Execute(t.Context(), j, r, func() bool { return true }); got != want || m.Recover(j) != want {
				t.Fatalf("%+v recovered %+v", got, m.Recover(j))
			}
			after, e := m.recorded(s.Domain)
			must(t, e)
			if after.Active.ID != s.Active.ID || after.Revision != s.Revision {
				t.Fatal("changed while draining")
			}
		})
	}
}

type legacySchedulerDocker struct{ *catalogueDocker }

func (d *legacySchedulerDocker) ReviewScheduler(_ context.Context, _ site.Site, p site.Process) (SchedulerReview, error) {
	if !p.LaravelScheduler() {
		return SchedulerReview{}, errors.New("wrong role")
	}
	return SchedulerReview{ID: d.live["/0"], Legacy: true, Draining: p.Draining}, nil
}
func (d *legacySchedulerDocker) ForceScheduler(_ context.Context, _ site.Site, p site.Process, id string) error {
	if id == "" || id != d.live["/0"] {
		return errors.New("changed")
	}
	delete(d.live, "/0")
	return nil
}

func TestSchedulerRecovery(t *testing.T) {
	for _, disable := range []bool{true, false} {
		ctx := t.Context()
		m, s, d := runtimeFixture(t)
		m.connect = func() (candidateEngine, error) { return &legacySchedulerDocker{d}, nil }
		p := site.Process{Role: "scheduler", Enabled: true, Args: []string{"php", "artisan", "schedule:work"}, GraceSeconds: 1}
		must(t, m.SetProcess(ctx, s.Domain, p))
		if disable {
			d.stuck["/0"] = true
			if e := m.SetProcess(ctx, s.Domain, site.Process{Role: "scheduler"}); e == nil {
				t.Fatal("no pending drain")
			}
		}
		target, token, e := m.ForceScheduler(ctx, s.Domain, "")
		must(t, e)
		if !target.Legacy || target.Draining != disable || target.ID == "" || token == "" || d.live["/0"] != target.ID {
			t.Fatal("changed during review")
		}
		d.live["/0"] = "replacement"
		if _, _, e = m.ForceScheduler(ctx, s.Domain, token); e == nil || d.live["/0"] != "replacement" {
			t.Fatal("stale token")
		}
		_, fresh, e := m.ForceScheduler(ctx, s.Domain, "")
		must(t, e)
		_, _, e = m.ForceScheduler(ctx, s.Domain, fresh)
		must(t, e)
		if d.live["/0"] != "" {
			t.Fatal("forced operation started a container")
		}
		must(t, m.Reconcile(ctx))
		if (d.live["/0"] == "") != disable {
			t.Fatal("lost desired state")
		}
	}
}
