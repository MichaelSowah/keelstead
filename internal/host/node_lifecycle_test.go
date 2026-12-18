// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

const node24 = "Node.js v24.24.0"
const node26 = "Node.js v26.15.1"

var nextNodeImage = stageRepo + "@sha256:" + strings.Repeat("b", 64)

type nodeDocker struct {
	*replicaDocker
	changed   string
	stoppedID string
}

// The stopped recovery container and its fresh cutover candidate coexist.
func (d *nodeDocker) Stop(ctx context.Context, s site.Site) error {
	d.stoppedID = s.Candidate.ID
	return d.testDocker.Stop(ctx, s)
}
func (d *nodeDocker) Inspect(ctx context.Context, s site.Site) (site.Runtime, error) {
	if s.Candidate.ID != "" && s.Candidate.ID == d.stoppedID {
		return site.Runtime{State: "stopped"}, nil
	}
	return d.testDocker.Inspect(ctx, s)
}
func (d *nodeDocker) Start(ctx context.Context, s site.Site) error {
	if d.stoppedID == s.Candidate.ID {
		d.stoppedID = ""
	}
	return d.testDocker.Start(ctx, s)
}

func (d *nodeDocker) Runtime(_ context.Context, s site.Site) (string, error) {
	if d.changed == s.Candidate.Image {
		return "Node.js v26.0.0", nil
	}
	switch s.Candidate.Image {
	case sourceImage:
		return node24, nil
	case nextNodeImage:
		return node26, nil
	}
	return "", errors.New("unexpected Node.js digest")
}

func nodeHost(t *testing.T) (SiteManager, *nodeDocker, age.Identity) {
	t.Helper()
	m, engine, key := workerHost(t)
	d := &nodeDocker{replicaDocker: engine}
	m.connect = func() (candidateEngine, error) { return d, nil }
	return m, d, key
}

func upgradeForNode(t *testing.T, m SiteManager, key age.Identity) {
	t.Helper()
	must(t, m.UpgradeWorkers(t.Context()))
	r, _, _ := openBackup(t, m, key, "")
	_, err := m.UpgradeInventory(t.Context(), r.ID, nil, acceptUpgrade)
	must(t, err)
}

// Exercise the storage layer directly until Step D opens site create.
func registerNode(t *testing.T, m SiteManager, domain string) {
	t.Helper()
	must(t, m.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
		_, err := db.Register(h.ID, site.Spec{Domain: domain, Type: "node", Health: "/", Port: 8080})
		return err
	}))
	must(t, m.Authorize(domain, stageRepo))
	_, err := m.ChangeSettings(domain, map[string]site.Setting{"LIVE_ONLY": {Secret: true, Value: "private-value"}})
	must(t, err)
}

func startNode(t *testing.T, m SiteManager, domain, mode string) site.Site {
	t.Helper()
	ctx := t.Context()
	c, err := m.Launch(ctx, domain, sourceImage, 0)
	must(t, err)
	must(t, m.Activate(ctx, domain, c.ID, mode, 0))
	must(t, m.SetProcess(ctx, domain, groupRequest("tasks", 2)))
	must(t, m.SetProcess(ctx, domain, schedulerProcess()))
	s, err := m.recorded(domain)
	must(t, err)
	return s
}

func nodeStage(t *testing.T, m SiteManager, d *nodeDocker) PromotionRequest {
	t.Helper()
	ctx := t.Context()
	b, err := m.CloneBaseline(stageSource, stageTarget, 1, "")
	must(t, err)
	_, err = m.AllocateStaging(ctx, stageSource, stageTarget, b.ID)
	must(t, err)
	must(t, m.Authorize(stageTarget, stageRepo))
	_, err = m.ChangeSettings(stageTarget, map[string]site.Setting{"STAGE_ONLY": {Value: "isolated"}})
	must(t, err)
	d.changed = sourceImage
	if _, err = m.LaunchStaging(ctx, stageSource, stageTarget, b.ID); err == nil || !strings.Contains(err.Error(), "runtime") {
		t.Fatal("different clone runtime", err)
	}
	d.changed = ""
	first, err := m.LaunchStaging(ctx, stageSource, stageTarget, b.ID)
	must(t, err)
	if first.ReleaseID != b.ReleaseID || first.Runtime != node24 || d.last.EnvironmentName != "staging" || d.last.VerifyIntegrations(d.env.Values) != nil || slices.Contains(d.env.Values, "LIVE_ONLY=private-value") {
		t.Fatal("wrong staging runtime or isolation")
	}
	must(t, m.Activate(ctx, stageTarget, first.ID, "local", 0))
	if len(workerRecords(t, m, stageTarget)) != 0 || m.SetProcess(ctx, stageTarget, schedulerProcess()) == nil {
		t.Fatal("staging acquired production processes")
	}
	grant, err := m.BindCI(stageTarget, "local", "node-ci")
	must(t, err)
	_, err = m.DeployCI(ctx, grant, nextNodeImage, 1)
	must(t, err)
	st, err := m.recorded(stageTarget)
	must(t, err)
	if st.Active.Runtime != node26 || st.Active.Image != nextNodeImage || st.Mode != "local" {
		t.Fatal(st)
	}
	return PromotionRequest{Production: stageSource, Stage: stageTarget, Baseline: b.ID, StageRevision: 2, Version: "test"}
}

func checkNodeWorkers(t *testing.T, m SiteManager, d *nodeDocker, revision int64, runtime string) {
	t.Helper()
	s, err := m.recorded(stageSource)
	must(t, err)
	if s.Revision != revision || s.Active.Runtime != runtime || len(d.live) != 3 || d.live["/0"] == "" {
		t.Fatal(s, d.live)
	}
	for k := range d.live {
		if d.identities[k].DeploymentID != s.Active.ID {
			t.Fatal("stale process", k)
		}
	}
}

func TestNodeLifecycle(t *testing.T) {
	ctx := t.Context()
	m, d, key := nodeHost(t)
	upgradeForNode(t, m, key)
	registerNode(t, m, stageSource)
	old := startNode(t, m, stageSource, "local")
	req := nodeStage(t, m, d)
	d.changed = nextNodeImage
	if _, err := m.Promote(ctx, req, io.Discard); err == nil || !strings.Contains(err.Error(), "runtime") {
		t.Fatal(err)
	}
	d.changed = ""
	o := previewPromotion(t, m, req)
	a, stop := labAgent(t, m)
	a.success(queuedPromotion(o))
	stop()
	checkNodeWorkers(t, m, d, 2, node26)
	live, err := m.recorded(stageSource)
	must(t, err)
	st, err := m.recorded(stageTarget)
	must(t, err)
	if live.Active.ReleaseID != st.Active.ReleaseID || live.Active.Image != st.Active.Image || live.Active.Config != old.Config || !slices.Contains(d.env.Values, "LIVE_ONLY=private-value") {
		t.Fatal("wrong promotion")
	}
	d.changed = sourceImage
	if err = m.Rollback(ctx, stageSource, 2); err == nil || !strings.Contains(err.Error(), "runtime") {
		t.Fatal(err)
	}
	checkNodeWorkers(t, m, d, 2, node26)
	d.changed = ""
	a, stop = labAgent(t, m)
	a.success(agent.Request{Operation: "rollback", Domain: stageSource, ExpectedRevision: 2})
	stop()
	checkNodeWorkers(t, m, d, 3, node24)
}

func TestNodeInterruptedSwitch(t *testing.T) {
	ctx := t.Context()
	m, d, key := nodeHost(t)
	upgradeForNode(t, m, key)
	registerNode(t, m, stageSource)
	startNode(t, m, stageSource, "local")
	registerNode(t, m, "unrelated.test")
	next, err := m.Launch(ctx, stageSource, nextNodeImage, 1)
	must(t, err)
	activate := func(ctx context.Context) error { return m.Activate(ctx, stageSource, next.ID, "local", 1) }
	d.changed = nextNodeImage
	if err = activate(ctx); err == nil || !strings.Contains(err.Error(), "runtime") {
		t.Fatal(err)
	}
	d.changed = ""
	routes := m.router.(*testRoutes)
	bad, cancel := context.WithCancel(ctx)
	defer cancel()
	routes.down, routes.reject, routes.failRestore = true, cancel, true
	if activate(bad) == nil {
		t.Fatal("missed interrupted switch")
	}
	routes.down, routes.failRestore = false, false
	must(t, m.Reconcile(ctx))
	checkNodeWorkers(t, m, d, 1, node24)
	d.removeErr = errors.New("interrupted drain")
	if activate(ctx) == nil {
		t.Fatal("missed interrupted drain")
	}
	d.removeErr = nil
	d.changed = nextNodeImage
	if err = m.Reconcile(ctx); err == nil || !strings.Contains(err.Error(), "runtime") {
		t.Fatal(err)
	}
	// The release needs attention, but no host-wide lock should remain.
	_, err = m.ChangeSettings("unrelated.test", map[string]site.Setting{"CHECK": {Value: "ok"}})
	must(t, err)
	d.changed = ""
	must(t, m.Reconcile(ctx))
	checkNodeWorkers(t, m, d, 2, node26)
}
