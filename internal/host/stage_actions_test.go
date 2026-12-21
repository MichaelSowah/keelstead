// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func dashboardStage(t *testing.T) (SiteManager, site.Site, site.Site) {
	t.Helper()
	m, _ := deploymentLab(t)
	ctx := t.Context()
	prod, e := m.Create(site.Spec{Domain: "live.test", Type: "static", Health: "/"})
	must(t, e)
	dir, e := filepath.EvalSymlinks(t.TempDir())
	must(t, e)
	must(t, os.WriteFile(dir+"/index.html", []byte("first"), 0600))
	c, e := m.Prepare(ctx, prod.Domain, "static", dir, 0, false)
	must(t, e)
	must(t, m.Activate(ctx, prod.Domain, c.ID, "local", 0))
	prod, e = m.recorded(prod.Domain)
	must(t, e)
	in := management.Selection{StageDomain: "preview.test"}
	j, r := reviewDeployment(t, m, prod, "stage-prepare", in)
	if j.Pair != nil {
		t.Fatal("reserved early")
	}
	prod = applyDeployment(t, m, prod, "stage-prepare", in)
	if got := m.Execute(ctx, j, r, func() bool { return true }); got.State != agent.Success {
		t.Fatal(got)
	}
	facts, e := m.ManagementStaging(ctx, prod.ID)
	must(t, e)
	if facts.StageDomain != in.StageDomain || facts.BaselineID == "" || facts.Copy != nil {
		t.Fatal(facts)
	}
	in.Baseline = facts.BaselineID
	j, r = reviewDeployment(t, m, prod, "stage-create", in)
	prod = applyDeployment(t, m, prod, "stage-create", in)
	if got := m.Execute(ctx, j, r, func() bool { t.Fatal("duplicate allocation"); return true }); got.State != agent.Failed {
		t.Fatal(got)
	}
	st, e := m.recorded(in.StageDomain)
	must(t, e)
	if st.ID != inventory.StageIdentity(in.Baseline) || st.ID != j.Pair.Stage || !st.Isolated() || st.Revision != 0 || !st.Candidate.Open() || st.Candidate.Digest != prod.Active.Digest || prod.Revision != 1 {
		t.Fatal(st)
	}
	return m, prod, st
}
func TestDashboardClone(t *testing.T) { dashboardStage(t) }

func TestDashboardStageDeploy(t *testing.T) {
	for kind, runtime := range map[string]string{"php": "FrankenPHP v1.0.0 PHP 8.4.1 extensions Core,json,pdo_pgsql", "go": "go1.26.0", "docker": "", "node": node26} {
		t.Run(kind, func(t *testing.T) {
			m, d := deploymentLab(t)
			wrapper := &processDocker{stageDocker: &stageDocker{testDocker: d, runtime: runtime}}
			m.connect = func() (candidateEngine, error) { return wrapper, nil }
			ctx := t.Context()
			prod, e := m.Create(site.Spec{Domain: stageSource, Type: kind, Port: 8080, Health: "/"})
			must(t, e)
			must(t, m.Authorize(prod.Domain, stageRepo))
			c, e := m.Launch(ctx, prod.Domain, sourceImage, 0)
			must(t, e)
			must(t, m.Activate(ctx, prod.Domain, c.ID, "local", 0))
			b, e := m.CloneBaseline(prod.Domain, stageTarget, 1, "")
			must(t, e)
			st, e := m.AllocateStaging(ctx, prod.Domain, stageTarget, b.ID)
			must(t, e)
			refused := func(op string, in management.Selection) {
				t.Helper()
				if _, _, e := m.ManagementDeployment(ctx, st.ID, op, in); e == nil {
					t.Fatal("allowed", op)
				}
			}
			refused("approve-repository", management.Selection{Repository: stageRepo})
			refused("stage-approve-repository", management.Selection{Repository: stageRepo + "-other"})
			st = applyDeployment(t, m, st, "stage-approve-repository", management.Selection{Repository: stageRepo})
			st = applyDeployment(t, m, st, "stage-memory", management.Selection{Memory: 320})
			next := management.Selection{Digest: strings.TrimPrefix(nextNodeImage, stageRepo+"@")}
			refused("stage-launch", next)
			st = applyDeployment(t, m, st, "stage-launch", management.Selection{Digest: strings.TrimPrefix(sourceImage, stageRepo+"@")})
			refused("stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "public"})
			st = applyDeployment(t, m, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
			if st.Active.Runtime != runtime || st.MemoryLimit() != 320 {
				t.Fatal(st)
			}
			st = applyDeployment(t, m, st, "stage-launch", next)
			st = applyDeployment(t, m, st, "stage-discard", management.Selection{Candidate: st.Candidate.ID})
			st = applyDeployment(t, m, st, "stage-launch", next)
			j, r := reviewDeployment(t, m, st, "stage-activate", management.Selection{Visibility: "local", Candidate: st.Candidate.ID})
			_, e = m.ChangeSettings(prod.Domain, map[string]site.Setting{"NEW": {Value: "pending"}})
			must(t, e)
			if out := m.Execute(ctx, j, r, func() bool { t.Fatal("stale writer"); return true }); out.State != agent.Failed {
				t.Fatal(out)
			}
		})
	}
}

func stagedStatic(t *testing.T) (SiteManager, site.Site, site.Site) {
	t.Helper()
	m, prod, st := dashboardStage(t)
	ctx := t.Context()
	activate := func() site.Site {
		return applyDeployment(t, m, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	}
	st = activate()
	if _, _, e := m.ManagementDeployment(ctx, prod.ID, "stage-promote", management.Selection{}); e != agent.Refusal("same_release") {
		t.Fatal("identical release", e)
	}
	dir, e := filepath.EvalSymlinks(t.TempDir())
	must(t, e)
	must(t, os.WriteFile(dir+"/index.html", []byte("new"), 0600))
	st.Candidate, e = m.Prepare(ctx, st.Domain, "static", dir, 1, false)
	must(t, e)
	st = activate()
	return m, prod, st
}
func TestDashboardChecks(t *testing.T) {
	m, prod, st := stagedStatic(t)
	p, b, e := m.ManagementDeployment(t.Context(), prod.ID, "stage-promote", management.Selection{})
	must(t, e)
	if p.StageRevision != 2 || b.Pair.Stage != st.ID || !p.Protected || p.Release != st.Active.Digest || p.CheckedAt == "" {
		t.Fatal(p, b)
	}
}

func TestDashboardPromotion(t *testing.T) {
	m, prod, st := stagedStatic(t)
	j, r := reviewDeployment(t, m, prod, "stage-promote", management.Selection{})
	out := m.Execute(t.Context(), j, r, func() bool { return true })
	if out.State != agent.Success || m.Recover(j) != out {
		t.Fatal(out)
	}
	receipt, e := m.ManagementSafety(t.Context(), r.ID)
	must(t, e)
	if receipt == "" {
		t.Fatal("missing safety receipt")
	}
	after, e := m.recorded(prod.Domain)
	must(t, e)
	if after.Revision != 2 || after.Active.Digest != st.Active.Digest {
		t.Fatal(after)
	}
	if again := m.Execute(t.Context(), j, r, func() bool { t.Fatal("replayed"); return true }); again.State != agent.Failed {
		t.Fatal(again)
	}
}

func TestDashboardStageProxy(t *testing.T) {
	m, d := deploymentLab(t)
	ctx := t.Context()
	l := &portLab{testDocker: d, ports: "32768 60999"}
	m.connect = func() (candidateEngine, error) { return l, nil }
	origin := func() management.Selection {
		return management.Selection{Origin: localUpstream(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))}
	}
	first, test, next := origin(), origin(), origin()
	s, e := m.Create(site.Spec{Domain: "live.example.org", Type: "proxy", Health: "/"})
	must(t, e)
	s = applyDeployment(t, m, s, "approve-origin", first)
	s = applyDeployment(t, m, s, "launch", first)
	s = applyDeployment(t, m, s, "activate", management.Selection{Visibility: "public", Candidate: s.Candidate.ID})
	b, e := m.CloneBaseline(s.Domain, stageTarget, 1, "")
	must(t, e)
	st, e := m.AllocateStaging(ctx, s.Domain, stageTarget, b.ID)
	must(t, e)
	if _, _, e = m.ManagementDeployment(ctx, st.ID, "stage-approve-origin", first); e == nil {
		t.Fatal("shared upstream")
	}
	st = applyDeployment(t, m, st, "stage-approve-origin", test)
	st = applyDeployment(t, m, st, "stage-launch", test)
	st = applyDeployment(t, m, st, "stage-activate", management.Selection{Visibility: "local", Candidate: st.Candidate.ID})
	s = applyDeployment(t, m, s, "approve-origin", next)
	j, r := reviewDeployment(t, m, s, "stage-promote", next)
	if !r.Publish {
		t.Fatal("missing publication guard")
	}
	l.conflictAt = l.calls + 2
	if out := m.Execute(ctx, j, r, func() bool { t.Fatal("conflicting port"); return true }); out.Info != "port_reserved" {
		t.Fatal(out)
	}
	l.conflictAt = 0
	s = applyDeployment(t, m, s, "stage-promote", next)
	if s.Mode != "public" || s.Active.Origin.URL != next.Origin || s.Revision != 2 {
		t.Fatal(s)
	}
}

func TestDashboardRetire(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	must(t, e)
	oldDir := scheduleDir
	t.Cleanup(func() { scheduleDir = oldDir })
	scheduleDir = filepath.Join(dir, "systemd/system")
	must(t, os.MkdirAll(scheduleDir, 0755))
	old := retirementUnit
	t.Cleanup(func() { retirementUnit = old })
	ctx := t.Context()
	m, prod, st := stagedStatic(t)
	retirementUnit = func(context.Context, string, bool) error { return os.ErrPermission }
	if _, _, e := m.ManagementDeployment(ctx, st.ID, "stage-retire", management.Selection{}); e != agent.Refusal("schedule_active") {
		t.Fatal(e)
	}
	retirementUnit = func(context.Context, string, bool) error { return nil }
	if _, _, e := m.ManagementDeployment(ctx, prod.ID, "retire", management.Selection{}); e != agent.Refusal("stage_attached") {
		t.Fatal(e)
	}
	s := management.Selection{}
	j, r := reviewDeployment(t, m, st, "stage-retire", s)
	routes := m.router.(*testRoutes)
	saved := routes.file
	routes.file.File = []byte("unexpected")
	if out := m.Execute(ctx, j, r, func() bool { return true }); out.Info != "retirement_pending" || m.Recover(j) != out {
		t.Fatal(out)
	}
	routes.file = saved
	p, _, e := m.ManagementDeployment(ctx, st.ID, "stage-retire", s)
	must(t, e)
	if !p.Continuing || p.Plan == r.PlanDigest {
		t.Fatal(p)
	}
	if res := m.Execute(ctx, j, r, func() bool { t.Fatal("resumed without confirmation"); return true }); res.State != agent.Failed {
		t.Fatal(res)
	}
	finish := func(v site.Site, op string) {
		j, r := reviewDeployment(t, m, v, op, s)
		out := m.Execute(ctx, j, r, func() bool { return true })
		if out.State != agent.Success || m.Recover(j) != out {
			t.Fatal(out)
		}
	}
	finish(st, "stage-retire")
	next, e := m.Create(site.Spec{Domain: st.Domain, Type: "static", Health: "/"})
	must(t, e)
	if res := m.Execute(ctx, j, r, func() bool { t.Fatal("retired successor"); return true }); res.State != agent.Failed {
		t.Fatal(res)
	}
	if got, e := m.recorded(st.Domain); e != nil || got.ID != next.ID {
		t.Fatal(got, e)
	}
	finish(prod, "retire")
}

func TestDashboardStagingBlockers(t *testing.T) {
	for _, code := range []agent.Refusal{"stage_candidate_pending", "production_candidate_pending", "production_changed"} {
		t.Run(string(code), func(t *testing.T) {
			m, prod, stage := stagedStatic(t)
			target := prod
			if code == "stage_candidate_pending" {
				target = stage
			}
			ctx := t.Context()
			dir, e := filepath.EvalSymlinks(t.TempDir())
			must(t, e)
			must(t, os.WriteFile(dir+"/index.html", []byte("newer"), 0600))
			c, e := m.Prepare(ctx, target.Domain, "static", dir, target.Revision, false)
			must(t, e)
			if code == "production_changed" {
				must(t, m.Activate(ctx, prod.Domain, c.ID, "local", prod.Revision))
			}
			if _, _, e = m.ManagementDeployment(ctx, prod.ID, "stage-promote", management.Selection{}); e != code {
				t.Fatalf("got %v, want %v", e, code)
			}
			if code == "production_candidate_pending" {
				if _, _, e = m.ManagementDeployment(ctx, prod.ID, "stage-prepare", management.Selection{StageDomain: "other.test"}); e != code {
					t.Fatalf("clone: %v", e)
				}
			}
		})
	}
	m, d := deploymentLab(t)
	ctx := t.Context()
	m.connect = func() (candidateEngine, error) { return &processDocker{stageDocker: &stageDocker{testDocker: d}}, nil }
	prod, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Port: 8080, Health: "/"})
	must(t, e)
	check := func(code agent.Refusal) {
		t.Helper()
		if _, _, e := m.ManagementDeployment(ctx, prod.ID, "stage-prepare", management.Selection{StageDomain: stageTarget}); e != code {
			t.Fatalf("clone: got %v, want %v", e, code)
		}
	}
	check("deployment_required")
	must(t, m.Authorize(prod.Domain, stageRepo))
	c, e := m.Launch(ctx, prod.Domain, sourceImage, 0)
	must(t, e)
	must(t, m.Activate(ctx, prod.Domain, c.ID, "local", 0))
	must(t, m.Lifecycle(ctx, prod.Domain, "stop", 1))
	check("site_stopped")
	must(t, m.Lifecycle(ctx, prod.Domain, "start", 1))
	_, e = m.ChangeSettings(prod.Domain, map[string]site.Setting{"NEW": {Value: "pending"}})
	must(t, e)
	check("settings_pending")
}
