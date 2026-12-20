// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func deploymentLab(t *testing.T) (SiteManager, *testDocker) {
	x, _ := purgeLab(t)
	m := x.manager
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	t.Cleanup(srv.Close)
	d := &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}
	m.connect = func() (candidateEngine, error) { return d, nil }
	m.services = func() []Check { return nil }
	return m, d
}
func reviewDeployment(t *testing.T, m SiteManager, s site.Site, op string, in management.Selection) (agent.Job, agent.Request) {
	t.Helper()
	p, b, e := m.ManagementDeployment(t.Context(), s.ID, op, in)
	must(t, e)
	r := agent.Request{ID: uuid.NewString(), Operation: op, Domain: p.Domain, ExpectedRevision: p.Revision, PlanDigest: p.Plan, Publish: p.Publish, Selection: &in}
	j := agent.Job{ID: r.ID, Domain: p.Domain, Binding: b, Operation: op, ExpectedRevision: p.Revision}
	j.Action = "signed"
	if r.Validate() == nil {
		t.Fatal("direct submission")
	}
	return j, r
}
func applyDeployment(t *testing.T, m SiteManager, s site.Site, op string, in management.Selection) site.Site {
	t.Helper()
	j, r := reviewDeployment(t, m, s, op, in)
	out := m.Execute(t.Context(), j, r, func() bool { return true })
	if out.State != agent.Success || m.Recover(j) != out {
		t.Fatalf("%s: %+v", op, out)
	}
	rec, err := m.JobJournal(j.ID)
	must(t, err)
	if len(rec.Jobs) == 0 {
		t.Fatal(op, "no linked journal")
	}
	after, e := m.recorded(s.Domain)
	must(t, e)
	return after
}
func TestDashboardDeploy(t *testing.T) {
	m, _ := deploymentLab(t)
	s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	in := management.Selection{Digest: strings.TrimPrefix(sourceImage, stageRepo+"@")}
	if _, _, e = m.ManagementDeployment(t.Context(), s.ID, "launch", in); e == nil {
		t.Fatal("no approval")
	}
	must(t, m.Authorize(s.Domain, stageRepo))
	j, r := reviewDeployment(t, m, s, "launch", in)
	must(t, m.SetMemory(s.Domain, 512))
	if got := m.Execute(t.Context(), j, r, func() bool { t.Fatal("stale"); return true }); got.Info != "stale_plan" {
		t.Fatal(got)
	}
	s = applyDeployment(t, m, s, "launch", in)
	if s.Revision != 0 || s.Candidate.Step != "ready" {
		t.Fatal(s)
	}
	s = applyDeployment(t, m, s, "discard", management.Selection{Candidate: s.Candidate.ID})
	if s.Candidate.Open() || s.Revision != 0 {
		t.Fatal(s)
	}
	s = applyDeployment(t, m, s, "launch", in)
	s = applyDeployment(t, m, s, "activate", management.Selection{Candidate: s.Candidate.ID, Visibility: "local"})
	if s.Revision != 1 || s.Active.Image != sourceImage {
		t.Fatal(s)
	}
}
func TestDashboardRepository(t *testing.T) {
	m, _ := deploymentLab(t)
	s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	alt := management.Selection{Repository: "ghcr.io/team/other"}
	j, r := reviewDeployment(t, m, s, "approve-repository", alt)
	s = applyDeployment(t, m, s, "approve-repository", management.Selection{Repository: stageRepo})
	if s.Repository != stageRepo || s.Revision != 0 || s.Candidate.Open() {
		t.Fatal(s)
	}
	if _, _, e = m.ManagementDeployment(t.Context(), s.ID, "approve-repository", alt); e != agent.Refusal("repository_locked") {
		t.Fatal(e)
	}
	if got := m.Execute(t.Context(), j, r, func() bool { t.Fatal("competing approval"); return true }); got.Info != "stale_plan" {
		t.Fatal(got)
	}
}
