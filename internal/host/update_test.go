// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

const updateDigest = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"

// pullHook runs once, while the update holds the host and prepares its
// private release.
type pullHook struct {
	*testDocker
	pull  func() error
	start func()
}

func (d *pullHook) Start(ctx context.Context, s site.Site) error {
	if d.start != nil {
		d.start()
	}
	return d.testDocker.Start(ctx, s)
}

func (d *pullHook) Pull(ctx context.Context, image string) (string, error) {
	if f := d.pull; f != nil {
		d.pull = nil
		if err := f(); err != nil {
			return "", err
		}
	}
	return d.testDocker.Pull(ctx, image)
}

type brokenRoutes struct {
	*testRoutes
	broken   bool
	switched []string
}

func (r *brokenRoutes) Verify(ctx context.Context, s site.Site) error {
	r.switched = append(r.switched, s.Domain)
	return r.testRoutes.Verify(ctx, s)
}

func (r *brokenRoutes) Install(ctx context.Context, from, to routing.Config, recovering bool) error {
	if r.broken && !recovering {
		return errors.Join(routing.ErrUntouched, errors.New("reload refused"))
	}
	return r.testRoutes.Install(ctx, from, to, recovering)
}

func updateLab(t *testing.T) (SiteManager, *pullHook, *brokenRoutes, site.Site) {
	t.Helper()
	m, base := deploymentLab(t)
	d := &pullHook{testDocker: base}
	m.connect = func() (candidateEngine, error) { return d, nil }
	routes := &brokenRoutes{testRoutes: m.router.(*testRoutes)}
	m.router = routes
	return m, d, routes, onlineSite(t, m, stageSource)
}

func onlineSite(t *testing.T, m SiteManager, domain string) site.Site {
	t.Helper()
	_, e := m.Create(site.Spec{Domain: domain, Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	must(t, m.Authorize(domain, stageRepo))
	c, e := m.Launch(t.Context(), domain, sourceImage, 0)
	must(t, e)
	must(t, m.Activate(t.Context(), domain, c.ID, "local", 0))
	s, e := m.recorded(domain)
	must(t, e)
	return s
}

func attemptsOf(t *testing.T, m SiteManager, id string) (list []Attempt) {
	t.Helper()
	all, e := m.BackupHistory()
	must(t, e)
	for _, a := range all {
		if a.RequestID == id {
			list = append(list, a)
		}
	}
	return
}

func TestDashboardUpdate(t *testing.T) {
	for _, backup := range []bool{false, true} {
		m, _, _, s := updateLab(t)
		in := management.Selection{Digest: updateDigest, Backup: backup}
		j, r := reviewDeployment(t, m, s, "update", in)
		out := m.Execute(t.Context(), j, r, func() bool { return true })
		if out.State != agent.Success || m.Recover(j) != out {
			t.Fatal(out, m.Recover(j))
		}
		after, e := m.recorded(s.Domain)
		must(t, e)
		if after.Revision != 2 || after.Active.Image != stageRepo+"@"+updateDigest || after.Candidate.Open() || after.Mode != "local" {
			t.Fatal(after)
		}
		journal, e := m.JobJournal(j.ID)
		must(t, e)
		if len(journal.Jobs) != 2 || journal.Jobs[0].Operation != "site.private" || journal.Jobs[1].Operation != "site.activate" {
			t.Fatal(journal.Jobs)
		}
		saved := attemptsOf(t, m, j.ID)
		if backup != (len(saved) == 1) || backup && (saved[0].State != "complete" || !strings.Contains(saved[0].Scope, s.Domain)) {
			t.Fatal(saved)
		}
		ticketsAt(t, m.host.data, 0)
	}
}

func TestUpdateRefusals(t *testing.T) {
	m, _ := deploymentLab(t)
	s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	must(t, m.Authorize(s.Domain, stageRepo))
	in := management.Selection{Digest: updateDigest}
	refuse := func(code string) {
		t.Helper()
		if _, _, e := m.ManagementDeployment(t.Context(), s.ID, "update", in); e != agent.Refusal(code) {
			t.Fatal(e)
		}
	}
	refuse("deployment_required")
	c, e := m.Launch(t.Context(), s.Domain, sourceImage, 0)
	must(t, e)
	must(t, m.Activate(t.Context(), s.Domain, c.ID, "local", 0))
	c, e = m.Launch(t.Context(), s.Domain, stageRepo+"@"+updateDigest, 1)
	must(t, e)
	refuse("candidate_pending")
	must(t, m.Discard(s.Domain, c.ID))
	must(t, m.Lifecycle(t.Context(), s.Domain, "stop", 1))
	refuse("site_stopped")
}

// Every failure leaves the current version online. Only a release that
// passed its check stays, for Continue or Keep current version.
func TestUpdateStopsAtFirstFailure(t *testing.T) {
	in := management.Selection{Digest: updateDigest, Backup: true}
	run := func(t *testing.T, m SiteManager, s site.Site) (agent.Job, agent.Result, site.Site) {
		t.Helper()
		j, r := reviewDeployment(t, m, s, "update", in)
		out := m.Execute(t.Context(), j, r, func() bool { return true })
		if m.Recover(j) != out {
			t.Fatal(out, m.Recover(j))
		}
		after, e := m.recorded(s.Domain)
		must(t, e)
		if after.Revision != 1 || after.Active.ID != s.Active.ID {
			t.Fatal(after)
		}
		ticketsAt(t, m.host.data, 0)
		return j, out, after
	}
	t.Run("image", func(t *testing.T) {
		m, d, _, s := updateLab(t)
		d.pull = func() error { return engine.ErrImagePull }
		j, out, after := run(t, m, s)
		if out != (agent.Result{State: agent.Failed, Info: "image_pull_failed"}) || after.Candidate.Open() {
			t.Fatal(out, after.Candidate)
		}
		if got := attemptsOf(t, m, j.ID); len(got) != 1 || got[0].State != "complete" {
			t.Fatal(got)
		}
	})
	t.Run("start", func(t *testing.T) {
		m, d, _, s := updateLab(t)
		d.startErr = errors.New("exec format error")
		if _, out, after := run(t, m, s); out.State != agent.Failed || out.Info == "ready_to_continue" || after.Candidate.Open() {
			t.Fatal(out, after.Candidate)
		}
	})
	t.Run("switch", func(t *testing.T) {
		m, _, routes, s := updateLab(t)
		routes.broken = true
		_, out, after := run(t, m, s)
		if out != (agent.Result{State: agent.Failed, Info: "ready_to_continue"}) || after.Candidate.Step != "ready" {
			t.Fatal(out, after.Candidate)
		}
		routes.broken = false
		after = applyDeployment(t, m, after, "activate", management.Selection{Candidate: after.Candidate.ID, Visibility: "local"})
		if after.Revision != 2 || after.Active.Image != stageRepo+"@"+updateDigest {
			t.Fatal(after)
		}
	})
	t.Run("keep", func(t *testing.T) {
		m, _, routes, s := updateLab(t)
		routes.broken = true
		_, _, after := run(t, m, s)
		after = applyDeployment(t, m, after, "discard", management.Selection{Candidate: after.Candidate.ID})
		if after.Revision != 1 || after.Active.ID != s.Active.ID || after.Candidate.Open() {
			t.Fatal(after)
		}
	})
}

// A rollback of another site that arrives while the new version is being
// prepared runs before the switch, not after it.
func TestRollbackBetweenStages(t *testing.T) {
	m, d, routes, s := updateLab(t)
	other := onlineSite(t, m, "other.test")
	other = applyDeployment(t, m, other, "update", management.Selection{Digest: updateDigest})
	ctx := scaledWait(t.Context())
	routes.switched = nil
	rolled := make(chan error, 1)
	d.pull = func() error {
		go func() { rolled <- m.Rollback(ctx, other.Domain, other.Revision) }()
		ticketsAt(t, m.host.data, 2)
		return nil
	}
	j, r := reviewDeployment(t, m, s, "update", management.Selection{Digest: updateDigest})
	if out := m.Execute(ctx, j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	must(t, <-rolled)
	now, e := m.recorded(other.Domain)
	must(t, e)
	if now.Revision != 3 || now.Active.Image != sourceImage {
		t.Fatal(now)
	}
	if got := strings.Join(routes.switched, " "); got != other.Domain+" "+s.Domain {
		t.Fatal("switched in the wrong order:", got)
	}
	ticketsAt(t, m.host.data, 0)
}

// While the update waits its turn nothing else may take the host. Only the
// rollback it stepped aside for.
func TestTurnBlocksOthers(t *testing.T) {
	m, _, _, _ := updateLab(t)
	ctx := targets(asCaller(scaledWait(t.Context()), agentWriter), stageSource)
	g, e := waitLock(ctx, m.host.data)
	must(t, e)
	defer g.Close()
	urgent, e := m.ReserveRollback()
	must(t, e)
	done := make(chan error, 1)
	go func() { done <- g.takeTurn(ctx, m.host.data) }()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.HasSuffix(liveName(t, m, "agent"), ".turn") {
		if time.Now().After(deadline) {
			t.Fatal("no turn")
		}
		time.Sleep(time.Millisecond)
	}
	for _, c := range []caller{interactive, exclusive, manualCopy, nightlyCopy} {
		short, cancel := context.WithTimeout(targets(asCaller(ctx, c), "unrelated.test"), 60*time.Millisecond)
		if x, e := waitLock(short, m.host.data); e == nil {
			x.Close()
			t.Fatal(c, "took the turn")
		}
		cancel()
	}
	x, e := waitLock(targets(asCaller(urgent.Attach(ctx), emergency), "other.test"), m.host.data)
	must(t, e)
	select {
	case <-done:
		t.Fatal("resumed during the rollback")
	case <-time.After(50 * time.Millisecond):
	}
	must(t, x.Close())
	must(t, <-done)
	if g.writer == nil || !strings.HasSuffix(liveName(t, m, "agent"), ".active") {
		t.Fatal("writer not returned")
	}
}

func liveName(t *testing.T, m SiteManager, kind caller) string {
	t.Helper()
	gate, e := gateLock(t.Context(), m.host.data+"/.admission")
	must(t, e)
	defer gate.Close()
	list, e := liveTickets(m.host.data + "/.admission")
	must(t, e)
	for _, x := range list {
		if x.kind == kind {
			return x.name
		}
	}
	return ""
}

func stageLine(stages []management.Stage) string {
	var out []string
	for _, s := range stages {
		v := s.ID + " " + s.State
		if s.Code != "" {
			v += " " + s.Code
		}
		out = append(out, v)
	}
	return strings.Join(out, ", ")
}

func TestUpdateStageRead(t *testing.T) {
	ready := ""
	check := func(m SiteManager, id string, backup bool, state, code, want, next string) {
		t.Helper()
		stages, step, candidate, e := m.ManagementUpdate(t.Context(), id, management.Selection{Backup: backup}, state, code)
		must(t, e)
		// Continue and Keep current version name the update's own release.
		if (step == "continue") != (candidate != "") || candidate != "" && candidate != ready {
			t.Fatal(step, candidate, ready)
		}
		if got := stageLine(stages); got != want || step != next {
			t.Fatalf("got %q %q\nwant %q %q", got, step, want, next)
		}
	}
	in := management.Selection{Digest: updateDigest, Backup: true}
	m, d, routes, s := updateLab(t)
	j, r := reviewDeployment(t, m, s, "update", in)
	check(m, j.ID, true, "queued", "", "backup pending, download pending, test pending, switch pending", "")
	check(m, j.ID, false, "queued", "", "backup skipped, download pending, test pending, switch pending", "")
	check(m, j.ID, true, agent.Failed, "", "backup failed, download skipped, test skipped, switch skipped", "deploy")
	// Nothing began, so no stage failed. The result says what did.
	for _, code := range []string{"stale_plan", "prepared_changed", "candidate_pending", "removal_pending", "site_stopped"} {
		check(m, j.ID, true, agent.Failed, code, "backup skipped, download skipped, test skipped, switch skipped", "deploy")
		check(m, j.ID, false, agent.Failed, code, "backup skipped, download skipped, test skipped, switch skipped", "deploy")
	}
	check(m, j.ID, true, agent.Failed, "backup_failed", "backup failed backup_failed, download skipped, test skipped, switch skipped", "deploy")
	d.pull = func() error {
		check(m, j.ID, true, "background", "", "backup done, download running, test pending, switch pending", "")
		return nil
	}
	d.start = func() {
		check(m, j.ID, true, "background", "", "backup done, download done, test running, switch pending", "")
	}
	routes.broken = true
	if out := m.Execute(t.Context(), j, r, func() bool { return true }); out.Info != "ready_to_continue" {
		t.Fatal(out)
	}
	d.start = nil
	s, e := m.recorded(s.Domain)
	must(t, e)
	ready = s.Candidate.ID
	check(m, j.ID, false, agent.Failed, "ready_to_continue", "backup done, download done, test done, switch failed ready_to_continue", "continue")
	routes.broken = false
	s = applyDeployment(t, m, s, "discard", management.Selection{Candidate: s.Candidate.ID})
	check(m, j.ID, false, agent.Failed, "ready_to_continue", "backup done, download done, test done, switch failed ready_to_continue", "")
	// Another release that waits now does not belong to this update, and the
	// old one can no longer be named.
	s, e = m.recorded(s.Domain)
	must(t, e)
	old := j.ID
	s = applyDeployment(t, m, s, "launch", management.Selection{Digest: updateDigest})
	s, e = m.recorded(s.Domain)
	must(t, e)
	if s.Candidate.Step != "ready" || s.Candidate.ID == ready {
		t.Fatal(s.Candidate)
	}
	check(m, old, false, agent.Failed, "ready_to_continue", "backup done, download done, test done, switch failed ready_to_continue", "")
	for _, action := range []string{"activate", "discard"} {
		in := management.Selection{Candidate: ready}
		if action == "activate" {
			in.Visibility = s.Mode
		}
		if _, _, e = m.ManagementDeployment(t.Context(), s.ID, action, in); !errors.Is(e, agent.Refusal("stale_plan")) {
			t.Fatal(action, e)
		}
	}
	s = applyDeployment(t, m, s, "discard", management.Selection{Candidate: s.Candidate.ID})

	in.Backup = false
	d.pull = func() error { return engine.ErrImagePull }
	j, r = reviewDeployment(t, m, s, "update", in)
	m.Execute(t.Context(), j, r, func() bool { return true })
	check(m, j.ID, false, agent.Failed, "image_pull_failed", "backup skipped, download failed image_pull_failed, test skipped, switch skipped", "deploy")
	check(m, j.ID, false, agent.Review, "", "backup skipped, download unknown, test skipped, switch skipped", "")

	d.startErr = errors.New("exec format error")
	j, r = reviewDeployment(t, m, s, "update", in)
	m.Execute(t.Context(), j, r, func() bool { return true })
	check(m, j.ID, false, agent.Failed, "readiness_failed", "backup skipped, download done, test failed readiness_failed, switch skipped", "deploy")

	d.startErr = nil
	j, r = reviewDeployment(t, m, s, "update", in)
	m.Execute(t.Context(), j, r, func() bool { return true })
	check(m, j.ID, false, agent.Success, "", "backup skipped, download done, test done, switch done", "")
}

// The way back to v0.3.14 pauses dispatch. The dashboard refuses actions
// then, but the terminal commands still settle a private release.
func TestSettleReleaseWhilePaused(t *testing.T) {
	m, _, _, s := updateLab(t)
	a, stop := labAgent(t, m)
	defer stop()
	a.call("pause", "", nil)
	image := s.Repository + "@" + updateDigest
	c, err := m.Launch(t.Context(), s.Domain, image, s.Revision)
	must(t, err)
	must(t, m.Discard(s.Domain, c.ID))
	c, err = m.Launch(t.Context(), s.Domain, image, s.Revision)
	must(t, err)
	must(t, m.Activate(t.Context(), s.Domain, c.ID, s.Mode, s.Revision))
	after, err := m.recorded(s.Domain)
	must(t, err)
	if after.Revision != s.Revision+1 || after.Candidate.Open() {
		t.Fatal(after.Revision, after.Candidate)
	}
}
