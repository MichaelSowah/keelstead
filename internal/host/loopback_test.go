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
		if got.State == agent.Success {
			t.Fatal("late conflict ignored")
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
	if got := m.Execute(ctx, j, r, func() bool { return true }); got.State != agent.Success {
		t.Fatal(got)
	}
}
