// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func deploymentLab(t *testing.T) (SiteManager, *testDocker) {
	return deploymentLabAt(t, 27)
}
func deploymentLabAt(t *testing.T, schema int) (SiteManager, *testDocker) {
	m, d, _ := deploymentLabKey(t, schema)
	return m, d
}
func deploymentLabKey(t *testing.T, schema int) (SiteManager, *testDocker, age.Identity) {
	x, key := purgeLabAt(t, schema)
	m := x.manager
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	t.Cleanup(srv.Close)
	d := &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}
	m.connect = func() (candidateEngine, error) { return d, nil }
	m.services = func() []Check { return nil }
	return m, d, key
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

type unreachableRegistry struct{ *testDocker }

func (d *unreachableRegistry) Pull(context.Context, string) (string, error) {
	return "", engine.ErrImagePull
}
func TestDashboardPower(t *testing.T) {
	m, d := deploymentLab(t)
	s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	must(t, m.Authorize(s.Domain, stageRepo))
	c, e := m.Launch(t.Context(), s.Domain, sourceImage, 0)
	must(t, e)
	must(t, m.Activate(t.Context(), s.Domain, c.ID, "local", 0))
	s = applyDeployment(t, m, s, "stop", management.Selection{})
	if !s.Stopped || s.Active.ID != c.ID || s.Revision != 1 {
		t.Fatal(s)
	}
	s = applyDeployment(t, m, s, "start", management.Selection{})
	if s.Stopped || s.Active.ID != c.ID || s.Revision != 1 {
		t.Fatal(s)
	}
	s = applyDeployment(t, m, s, "memory", management.Selection{Memory: 512})
	if s.MemoryLimit() != 512 || s.Active.ID != c.ID || s.Revision != 1 {
		t.Fatal(s)
	}
	j, r := reviewDeployment(t, m, s, "restart", management.Selection{})
	if d.pulls != 1 {
		t.Fatal("preview pulled image")
	}
	bad := m
	bad.connect = func() (candidateEngine, error) { return &unreachableRegistry{d}, nil }
	out := bad.Execute(t.Context(), j, r, func() bool { return true })
	if out.State != agent.Failed || out.Info != "image_pull_failed" {
		t.Fatal(out)
	}
	s, e = m.recorded(s.Domain)
	must(t, e)
	if s.Active.ID != c.ID || s.Revision != 1 || s.Stopped || s.Candidate.Open() {
		t.Fatal(s)
	}
	s = applyDeployment(t, m, s, "restart", management.Selection{})
	if s.Revision != 2 || d.pulls != 2 || s.Active.ID == c.ID || s.Active.Image != sourceImage {
		t.Fatal(s, d.pulls)
	}
}

func TestDashboardStopDrainTimeout(t *testing.T) {
	m, web := deploymentLab(t)
	s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Port: 8080, Health: "/"})
	must(t, e)
	must(t, m.Authorize(s.Domain, stageRepo))
	c, e := m.Launch(t.Context(), s.Domain, sourceImage, 0)
	must(t, e)
	must(t, m.Activate(t.Context(), s.Domain, c.ID, "local", 0))
	d := &replicaDocker{processDocker: &processDocker{stageDocker: &stageDocker{testDocker: web}}, live: map[string]string{}, identities: map[string]site.Process{}, stuck: map[string]bool{}}
	m.connect = func() (candidateEngine, error) { return d, nil }
	must(t, m.SetProcess(t.Context(), stageSource, schedulerProcess()))
	d.stuck["/0"] = true
	j, r := reviewDeployment(t, m, s, "stop", management.Selection{})
	got := m.Execute(t.Context(), j, r, func() bool { return true })
	if got.State != agent.Review || m.Recover(j) != got {
		t.Fatal(got)
	}
	for _, p := range replicas(t, m) {
		if p.Role == "scheduler" && p.Draining {
			return
		}
	}
	t.Fatal("expected unsettled scheduler")
}

func TestDashboardPHPMemory(t *testing.T) {
	m, _ := deploymentLab(t)
	s, e := m.Create(site.Spec{Domain: stageSource, Type: "php", Port: 8080, Health: "/"})
	must(t, e)
	if _, _, e = m.ManagementDeployment(t.Context(), s.ID, "memory", management.Selection{Memory: 255}); e != agent.Refusal("invalid") {
		t.Fatal(e)
	}
	for _, mb := range []int64{512, 256} {
		s = applyDeployment(t, m, s, "memory", management.Selection{Memory: mb})
		if s.MemoryLimit() != mb {
			t.Fatal(s)
		}
	}
}

// Reproduce a late mismatch after a sibling's image ID has already been
// saved, as in rc.2. Only the new candidate may be removed.
type siblingDocker struct{ *testDocker }

func (d *siblingDocker) Binding(ctx context.Context, s site.Site) (uint16, error) {
	if s.Candidate.ImageID == s.Active.ImageID {
		return 0, engine.ErrImagePull
	}
	return d.testDocker.Binding(ctx, s)
}

func TestDashboardLaunchImageIdentity(t *testing.T) {
	m, d := deploymentLab(t)
	s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	must(t, m.Authorize(s.Domain, stageRepo))
	first := management.Selection{Digest: "sha256:" + strings.Repeat("a", 64)}
	second := management.Selection{Digest: "sha256:" + strings.Repeat("b", 64)}
	d.imageID = first.Digest
	s = applyDeployment(t, m, s, "launch", first)
	s = applyDeployment(t, m, s, "activate", management.Selection{Candidate: s.Candidate.ID, Visibility: "local"})
	old := s.Active.ID
	for _, backend := range []candidateEngine{&unreachableRegistry{d}, &siblingDocker{d}} {
		m.connect = func() (candidateEngine, error) { return backend, nil }
		j, r := reviewDeployment(t, m, s, "launch", second)
		got := m.Execute(t.Context(), j, r, func() bool { return true })
		if got.State != agent.Failed || got.Info != "image_pull_failed" || m.Recover(j) != got {
			t.Fatalf("%T: %+v, recovered %+v", backend, got, m.Recover(j))
		}
		s, e = m.recorded(s.Domain)
		must(t, e)
		if s.Candidate.Open() || s.Active.ID != old || s.Active.ImageID != first.Digest {
			t.Fatal(s)
		}
	}
	d.imageID = second.Digest
	s = applyDeployment(t, m, s, "launch", second)
	if s.Active.ID != old || s.Active.ImageID != first.Digest || s.Candidate.ImageID != second.Digest || s.Candidate.Image != stageRepo+"@"+second.Digest {
		t.Fatal(s)
	}
	s = applyDeployment(t, m, s, "activate", management.Selection{Candidate: s.Candidate.ID, Visibility: "local"})
	if s.Revision != 2 || s.Active.ImageID != second.Digest {
		t.Fatal(s)
	}
	// The failed launch already inserted a releases row with the sibling
	// ID. Neither restart nor rollback may use that for the binding.
	m.connect = func() (candidateEngine, error) { return d, nil }
	s = applyDeployment(t, m, s, "restart", management.Selection{})
	if s.Active.ImageID != second.Digest {
		t.Fatal(s)
	}
	d.imageID = first.Digest
	s = applyDeployment(t, m, s, "launch", first)
	s = applyDeployment(t, m, s, "activate", management.Selection{Candidate: s.Candidate.ID, Visibility: "local"})
	d.imageID = second.Digest
	must(t, m.Rollback(t.Context(), s.Domain, s.Revision))
	s, e = m.recorded(s.Domain)
	must(t, e)
	if s.Active.ImageID != second.Digest || s.Active.Image != stageRepo+"@"+second.Digest {
		t.Fatal(s)
	}
}
