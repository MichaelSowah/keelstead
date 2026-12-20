// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type portLab struct {
	*testDocker
	ports      string
	conflictAt int
	calls      int
}

func (l *portLab) EphemeralRange() (string, error) { return l.ports, nil }
func (l *portLab) ManagedPort(context.Context, uint16) (bool, error) {
	l.calls++
	return l.conflictAt > 0 && l.calls >= l.conflictAt, nil
}

func TestDashboardLoopback(t *testing.T) {
	const good = "32768 60999"
	for _, bad := range []string{"1000 10000", "19999 40000", "20000 5", "65536 70000", "", "10000 19999", "hello"} {
		if checkPortRange(bad, 15000) == nil {
			t.Fatal(bad)
		}
	}
	for _, port := range []uint16{9999, 20000, 2019, 5432, 8080, 8443, 9443} {
		if checkPortRange(good, port) == nil {
			t.Fatal(port)
		}
	}
	for _, port := range []uint16{10000, 19999} {
		must(t, checkPortRange(good, port))
	}
	m, d := deploymentLab(t)
	l := &portLab{testDocker: d, ports: good}
	s, e := m.Create(site.Spec{Domain: "proxy.example.org", Type: "proxy", Health: "/"})
	must(t, e)
	makeOrigin := func() management.Selection {
		return management.Selection{Origin: localUpstream(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))}
	}
	first := makeOrigin()
	ctx := t.Context()
	if _, _, e = m.ManagementDeployment(ctx, s.ID, "approve-origin", first); e != agent.Refusal("unavailable") {
		t.Fatal(e)
	}
	m.connect = func() (candidateEngine, error) { return l, nil }
	l.conflictAt = 1
	if _, _, e = m.ManagementDeployment(ctx, s.ID, "approve-origin", first); e != agent.Refusal("port_reserved") {
		t.Fatal(e)
	}
	l.conflictAt = 0
	for _, in := range []management.Selection{first, makeOrigin()} {
		s = applyDeployment(t, m, s, "approve-origin", in)
		s = applyDeployment(t, m, s, "launch", in)
		pick := management.Selection{Candidate: s.Candidate.ID, Visibility: "public"}
		j, r := reviewDeployment(t, m, s, "activate", pick)
		if !r.Publish {
			t.Fatal("public loopback not protected")
		}
		l.conflictAt = l.calls + 2
		got := m.Execute(ctx, j, r, func() bool { return true })
		if got.State != agent.Failed || got.Info != "port_reserved" {
			t.Fatal(got)
		}
		after, e := m.recorded(s.Domain)
		must(t, e)
		if after.Revision != s.Revision || after.Candidate.ID != s.Candidate.ID {
			t.Fatal(after)
		}
		l.conflictAt = 0
		s = applyDeployment(t, m, s, "activate", pick)
	}
	p, b, e := m.ManagementRollback(ctx, s.ID)
	must(t, e)
	if !p.Eligible || !p.Publish || p.Origin != first.Origin {
		t.Fatal(p)
	}
	r := agent.Request{ID: uuid.NewString(), Operation: "rollback", Domain: s.Domain, ExpectedRevision: 2, Publish: true, PlanDigest: p.Digest}
	j := agent.Job{ID: r.ID, Operation: r.Operation, Domain: r.Domain, Binding: b}
	for _, tc := range []struct {
		ports, code string
		after       int
	}{{"10000 21000", "port_range_overlap", 0}, {"", "unavailable", 0}, {good, "port_reserved", 3}} {
		l.ports = tc.ports
		if tc.after > 0 {
			l.conflictAt = l.calls + tc.after
		}
		got := m.Execute(ctx, j, r, func() bool { return true })
		if tc.after > 0 && l.calls != l.conflictAt {
			t.Fatal("did not reach final gate")
		}
		if got.State != agent.Failed || got.Info != tc.code {
			t.Fatalf("expected %s, got %+v", tc.code, got)
		}
		after, err := m.recorded(s.Domain)
		must(t, err)
		if after.Revision != 2 || after.Candidate.Open() {
			t.Fatal(after)
		}
		l.conflictAt = 0
		r.ID = uuid.NewString()
		j.ID = r.ID
	}
	if got := m.Execute(ctx, j, r, func() bool { return true }); got.State != agent.Success {
		t.Fatal(got)
	}
}

func TestDashboardProxyReadiness(t *testing.T) {
	m, d := deploymentLab(t)
	l := &portLab{testDocker: d, ports: "32768 60999"}
	m.connect = func() (candidateEngine, error) { return l, nil }
	s, e := m.Create(site.Spec{Domain: stageSource, Type: "proxy", Health: "/"})
	must(t, e)
	in := management.Selection{Origin: localUpstream(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))}
	s = applyDeployment(t, m, s, "approve-origin", in)
	j, r := reviewDeployment(t, m, s, "launch", in)
	if got := m.Execute(t.Context(), j, r, func() bool { return true }); got.State != agent.Failed || got.Info != "readiness_failed" {
		t.Fatal(got)
	}
}

func TestDashboardRotatingDNS(t *testing.T) {
	a := site.Origin{URL: "https://origin.test", Address: "8.8.8.8:443"}
	b := site.Origin{URL: a.URL, Address: "1.1.1.1:443"}
	p := management.DeploymentPlan{Action: "approve-origin", Domain: "proxy.test"}
	digest := func(v management.DeploymentPlan) string { return planHash(v) }
	preview, e := reviewedOriginPlan(p, []site.Origin{a, b}, "", digest)
	must(t, e)
	got, e := reviewedOriginPlan(p, []site.Origin{b, a}, preview.Plan, digest)
	must(t, e)
	if got.Address != a.Address || got.Plan != preview.Plan {
		t.Fatal(got)
	}
	if _, e = reviewedOriginPlan(p, []site.Origin{b}, preview.Plan, digest); e != agent.Refusal("stale_plan") {
		t.Fatal(e)
	}
	p.Revision++
	if _, e = reviewedOriginPlan(p, []site.Origin{a, b}, preview.Plan, digest); e != agent.Refusal("stale_plan") {
		t.Fatal(e)
	}
}
