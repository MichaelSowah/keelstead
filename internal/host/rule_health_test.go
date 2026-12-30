// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const ruleHealth = agent.Refusal("rule_health")

// ruleLab has a site that answers on / with the first image, and on /up on
// another port with the second one.
type ruleLab struct {
	SiteManager
	*portDocker
	routes *routeLab
}

func newRuleLab(t *testing.T) (*ruleLab, site.Site) {
	t.Helper()
	m, d := runtimeLab(t, 32)
	x := &ruleLab{m, d, &routeLab{testRoutes: m.router.(*testRoutes)}}
	x.router = x.routes
	return x, onlineSite(t, x.SiteManager, stageSource)
}

// redirects gives a site one rule in use, or none.
func (x *ruleLab) redirects(t *testing.T, domain, path string) {
	t.Helper()
	rules := site.NewRouting(false)
	if path != "" {
		rules.Redirects = []site.Redirect{{From: path, To: "/other", Code: 302}}
	}
	_, err := x.routes.apply(t, x.SiteManager, domain, routeEdit{operation: "site.routing", route: &site.Route{Rules: rules}})
	must(t, err)
}

// refused checks the review, and a request that was reviewed before the rule
// came. Nothing changes. Without the rule the same request works.
func (x *ruleLab) refused(t *testing.T, s site.Site, op string, in management.Selection, path string) {
	t.Helper()
	j, r := reviewDeployment(t, x.SiteManager, s, op, in)
	x.redirects(t, s.Domain, path)
	(folderReviews{t, x.SiteManager}).refused(s, op, in, ruleHealth)
	made := len(x.created)
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if out != (agent.Result{State: agent.Failed, Info: "rule_health"}) || x.Recover(j).State == agent.Success || len(x.created) != made {
		t.Fatal(op, out, x.Recover(j), len(x.created)-made)
	}
	now := recordedSite(t, x.SiteManager, s.Domain)
	if now.Active.ID != s.Active.ID || now.Health != s.Health || now.Candidate.ID != s.Candidate.ID || now.Candidate.Step != s.Candidate.Step {
		t.Fatalf("%s changed the site: %+v", op, now)
	}
}

func TestRuntimeAsksRules(t *testing.T) {
	x, s := newRuleLab(t)
	x.also = site.Serving{Port: 3000, Health: "/up"}
	in := management.Selection{Port: 3000, Health: "/up", Restart: true}
	x.refused(t, s, "runtime", in, "/UP")
	if err := x.ChangeRuntime(t.Context(), s.Domain, in.Serving(), true, s.Revision); !errors.Is(err, ruleHealth) || err.Error() == string(ruleHealth) {
		t.Fatal(err)
	}
	// Memory alone has nothing to do with it.
	s = applyDeployment(t, x.SiteManager, s, "runtime", management.Selection{Memory: 512})
	x.redirects(t, s.Domain, "/up/*")
	if s = applyDeployment(t, x.SiteManager, s, "runtime", in); s.Health != "/up" {
		t.Fatal(s)
	}
}

func TestUpdateAsksRules(t *testing.T) {
	x, s := newRuleLab(t)
	in := management.Selection{Digest: updateDigest, Port: 3000, Health: "/up"}
	for _, op := range []string{"update", "launch"} {
		x.redirects(t, s.Domain, "")
		x.refused(t, s, op, in, "/up")
	}
	if _, err := x.LaunchServing(t.Context(), s.Domain, otherImage, nil, in.Answers(), s.Revision); !errors.Is(err, ruleHealth) {
		t.Fatal(err)
	}
	x.redirects(t, s.Domain, "/old")
	if s = applyDeployment(t, x.SiteManager, s, "update", in); s.Health != "/up" {
		t.Fatal(s)
	}
}

// A rule can come while a private release waits.
func TestActivationAsksRules(t *testing.T) {
	x, s := newRuleLab(t)
	s = applyDeployment(t, x.SiteManager, s, "launch", management.Selection{Digest: updateDigest, Port: 3000, Health: "/up"})
	in := management.Selection{Candidate: s.Candidate.ID, Visibility: s.Mode}
	x.refused(t, s, "activate", in, "/up")
	if err := x.Activate(t.Context(), s.Domain, s.Candidate.ID, s.Mode, s.Revision); !errors.Is(err, ruleHealth) {
		t.Fatal(err)
	}
	x.redirects(t, s.Domain, "")
	if s = applyDeployment(t, x.SiteManager, s, "activate", in); s.Health != "/up" {
		t.Fatal(s)
	}
}

// The path that a rollback brings back may have a rule since then.
func TestRollbackAsksRules(t *testing.T) {
	x, s := newRuleLab(t)
	s = applyDeployment(t, x.SiteManager, s, "update", management.Selection{Digest: updateDigest, Port: 3000, Health: "/up"})
	s = applyDeployment(t, x.SiteManager, s, "update", management.Selection{Digest: releaseDigest(site.Candidate{Image: sourceImage}), Port: 8080, Health: "/"})
	p, b, err := x.ManagementRollback(t.Context(), s.ID)
	must(t, err)
	if !p.Eligible || p.Refusal != "" {
		t.Fatalf("%+v", p)
	}
	x.redirects(t, s.Domain, "/up")
	refused, _, err := x.ManagementRollback(t.Context(), s.ID)
	must(t, err)
	if refused.Eligible || refused.Refusal != "rule_health" || refused.Digest != "" || refused.TargetRevision != 2 {
		t.Fatalf("%+v", refused)
	}
	if err = x.Rollback(t.Context(), s.Domain, s.Revision); !errors.Is(err, ruleHealth) {
		t.Fatal(err)
	}
	r := agent.Request{ID: "22222222-2222-4222-8222-222222222222", Operation: "rollback", Domain: s.Domain, ExpectedRevision: s.Revision, PlanDigest: p.Digest}
	j := agent.Job{ID: r.ID, Domain: s.Domain, Binding: b, Operation: r.Operation, ExpectedRevision: s.Revision}
	j.Action = "signed"
	// An old review of a rollback is over, and the next one gives the reason.
	made := len(x.created)
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "stale_plan"}) || len(x.created) != made {
		t.Fatal(out)
	}
	if now := recordedSite(t, x.SiteManager, s.Domain); now.Active.ID != s.Active.ID || now.Candidate.Open() {
		t.Fatalf("%+v", now)
	}
	x.redirects(t, s.Domain, "/elsewhere")
	must(t, x.Rollback(t.Context(), s.Domain, s.Revision))
	if s = recordedSite(t, x.SiteManager, s.Domain); s.Health != "/up" {
		t.Fatal(s)
	}
}

// The rules of production decide, not those of staging.
func TestPromotionAsksRules(t *testing.T) {
	x := &ruleLab{}
	var prod, st site.Site
	x.SiteManager, x.portDocker, prod, st = servingStageAt(t, 32)
	x.routes = &routeLab{testRoutes: x.router.(*testRoutes)}
	x.router = x.routes
	st = applyDeployment(t, x.SiteManager, st, "stage-launch", management.Selection{Digest: updateDigest, Port: 3000, Health: "/up"})
	st = applyDeployment(t, x.SiteManager, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	x.refused(t, prod, "stage-promote", management.Selection{}, "/up")
	x.redirects(t, prod.Domain, "")
	if prod = applyDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{}); prod.Health != "/up" {
		t.Fatal(prod)
	}
}
