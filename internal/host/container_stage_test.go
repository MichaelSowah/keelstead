// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

type stageDocker struct {
	*testDocker
	last       site.Site
	env        site.Environment
	runtime    string
	runtimeErr error
}

func (d *stageDocker) Create(ctx context.Context, s site.Site, env site.Environment) (string, error) {
	d.last = s
	d.env = env
	return d.testDocker.Create(ctx, s, env)
}
func (d *stageDocker) Runtime(context.Context, site.Site) (string, error) {
	return d.runtime, d.runtimeErr
}

const (
	stageRepo   = "ghcr.io/team/shop"
	stageSource = "shop.test"
	stageTarget = "preview.test"
)

var sourceImage = stageRepo + "@sha256:" + strings.Repeat("a", 64)

func stagingFixture(t *testing.T, kind, runtime string) (SiteManager, *stageDocker, site.CloneBaseline) {
	t.Helper()
	m, d, b, _ := stagingWithIdentity(t, kind, runtime)
	return m, d, b
}

func stagingWithIdentity(t *testing.T, kind, runtime string) (SiteManager, *stageDocker, site.CloneBaseline, *age.HybridIdentity) {
	t.Helper()
	l, o, identity := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	t.Cleanup(srv.Close)
	d := &stageDocker{testDocker: &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}, runtime: runtime}
	routes := &testRoutes{file: routing.Config{File: []byte(routing.Bootstrap)}}
	m := SiteManager{l, func() []Check { return nil }, func() error { return nil }, func() (candidateEngine, error) { return d, nil }, routes, false, siteTools{}}
	ctx := t.Context()
	_, err = m.Create(site.Spec{Domain: stageSource, Type: kind, Health: "/", Port: 8080})
	must(t, err)
	must(t, m.Authorize(stageSource, stageRepo))
	_, err = m.ChangeSettings(stageSource, map[string]site.Setting{"LIVE_ONLY": {Secret: true, Value: "production-test"}})
	must(t, err)
	c, err := m.Launch(ctx, stageSource, sourceImage, 0)
	must(t, err)
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 0))
	b, err := m.CloneBaseline(stageSource, stageTarget, 1, "")
	must(t, err)
	st, err := m.AllocateStaging(ctx, stageSource, stageTarget, b.ID)
	must(t, err)
	if st.Repository != "" || st.Config != 0 || st.Revision != 0 || st.Candidate.Open() {
		t.Fatal("inherited production state")
	}
	return m, d, b, identity
}

func TestDockerStage(t *testing.T) {
	m, d, b := stagingFixture(t, "docker", "")
	ctx := t.Context()
	launch := func() (site.Candidate, error) { return m.LaunchStaging(ctx, stageSource, stageTarget, b.ID) }
	if _, err := launch(); err == nil || m.Authorize(stageTarget, stageRepo+"-other") == nil {
		t.Fatal("unapproved image")
	}
	must(t, m.Authorize(stageTarget, stageRepo))
	if _, err := m.LaunchStaging(ctx, "other.test", stageTarget, b.ID); err == nil {
		t.Fatal("wrong source")
	}
	if _, err := m.LaunchStaging(ctx, stageSource, stageTarget, b.SourceID); err == nil {
		t.Fatal("wrong baseline")
	}
	_, err := m.ChangeSettings(stageTarget, map[string]site.Setting{"FIXTURE": {Value: "private", Secret: true}})
	must(t, err)
	original := m.services
	m.services = func() []Check { return []Check{{"bridge", errors.New("missing")}} }
	if _, err = launch(); err == nil || d.pulls != 1 {
		t.Fatal("launched without outbound protection")
	}
	m.services = original
	c, err := launch()
	must(t, err)
	if c.Image != sourceImage || c.ReleaseID != b.ReleaseID || c.ID == b.DeploymentID || d.last.EnvironmentName != "staging" {
		t.Fatal("wrong staging identity or release")
	}
	if !slices.Contains(d.env.Values, "FIXTURE=private") || len(d.env.Values) != len(d.last.StagingControls())+1 || d.last.VerifyIntegrations(d.env.Values) != nil || !slices.Equal(d.env.Mask, []string{"private"}) {
		t.Fatal("wrong staging settings")
	}
	retry, err := launch()
	must(t, err)
	if retry.ID != c.ID || d.pulls != 2 || d.creates != 2 {
		t.Fatal("duplicate candidate")
	}
	if m.Activate(ctx, stageTarget, c.ID, "public", 0) == nil {
		t.Fatal("public staging")
	}
	must(t, m.Activate(ctx, stageTarget, c.ID, "local", 0))
	if _, err = launch(); err == nil {
		t.Fatal("replaced active stage")
	}
	prod, err := m.Status(stageSource)
	must(t, err)
	if prod.Active.ID != b.DeploymentID || prod.Revision != 1 {
		t.Fatal("production changed")
	}
}

func TestStaleContainerStage(t *testing.T) {
	m, d, b := stagingFixture(t, "docker", "")
	must(t, m.Authorize(stageTarget, stageRepo))
	_, err := m.ChangeSettings(stageSource, map[string]site.Setting{"CHANGED": {Value: "yes"}})
	must(t, err)
	if _, err = m.LaunchStaging(t.Context(), stageSource, stageTarget, b.ID); err == nil || d.pulls != 1 {
		t.Fatal("launched stale baseline")
	}
}

func TestPHPStageUpgrade(t *testing.T) {
	const php84 = "FrankenPHP v1.0.0 PHP 8.4.1 extensions Core,json,pdo_pgsql"
	const php85 = "FrankenPHP v1.0.0 PHP 8.5.1 extensions Core,json,pdo_pgsql"
	m, d, b := stagingFixture(t, "php", php84)
	ctx := t.Context()
	must(t, m.Authorize(stageTarget, stageRepo))
	_, err := m.ChangeSettings(stageTarget, map[string]site.Setting{"APP_ENV": {Value: "staging"}})
	must(t, err)
	d.runtimeErr = errors.New("missing required PHP extension")
	if _, err = m.LaunchStaging(ctx, stageSource, stageTarget, b.ID); err == nil || d.removes != 1 {
		t.Fatal("skipped runtime verification")
	}
	d.runtimeErr = nil
	first, err := m.LaunchStaging(ctx, stageSource, stageTarget, b.ID)
	must(t, err)
	if first.Runtime != php84 || d.last.VerifyIntegrations(d.env.Values) != nil || len(d.env.Values) != len(d.last.StagingControls()) {
		t.Fatal("wrong PHP environment")
	}
	must(t, m.Activate(ctx, stageTarget, first.ID, "local", 0))
	d.runtime = php85
	next, err := m.Launch(ctx, stageTarget, stageRepo+"@sha256:"+strings.Repeat("b", 64), 1)
	must(t, err)
	must(t, m.Activate(ctx, stageTarget, next.ID, "local", 1))
	st, err := m.Status(stageTarget)
	must(t, err)
	prod, err := m.Status(stageSource)
	must(t, err)
	if st.Active.Runtime != php85 || st.Revision != 2 || prod.Active.Runtime != php84 || prod.Active.ID != b.DeploymentID {
		t.Fatal("PHP upgrade not isolated")
	}
	d.runtime = php84
	must(t, m.Rollback(ctx, stageTarget, 2))
	st, err = m.Status(stageTarget)
	must(t, err)
	if st.Active.Image != sourceImage || st.Active.Runtime != php84 || st.Revision != 3 {
		t.Fatal("wrong PHP rollback")
	}
}

func TestGoStageBuildAndCI(t *testing.T) {
	m, d, b := stagingFixture(t, "go", "go1.26.0")
	ctx := t.Context()
	must(t, m.Authorize(stageTarget, stageRepo))
	d.runtimeErr = errors.New("Go build information missing from entrypoint")
	if _, err := m.LaunchStaging(ctx, stageSource, stageTarget, b.ID); err == nil || d.removes != 1 {
		t.Fatal("unverified Go binary")
	}
	d.runtimeErr = nil
	c, err := m.LaunchStaging(ctx, stageSource, stageTarget, b.ID)
	must(t, err)
	if c.Runtime != "go1.26.0" || c.Image != sourceImage {
		t.Fatal("wrong Go release")
	}
	must(t, m.Activate(ctx, stageTarget, c.ID, "local", 0))
	if _, err = m.BindCI(stageTarget, "public", "runner"); err == nil {
		t.Fatal("public CI grant")
	}
	g, err := m.BindCI(stageTarget, "local", "runner")
	must(t, err)
	mismatch := g
	mismatch.Domain = stageSource
	next := stageRepo + "@sha256:" + strings.Repeat("c", 64)
	if _, err = m.DeployCI(ctx, mismatch, next, 1); err == nil {
		t.Fatal("staging grant reached production")
	}
	d.runtime = "go1.26.1"
	result, err := m.DeployCI(ctx, g, next, 1)
	must(t, err)
	st, err := m.Status(stageTarget)
	must(t, err)
	prod, err := m.Status(stageSource)
	must(t, err)
	if result.Revision != 2 || st.Active.Image != next || st.Active.Runtime != d.runtime || st.Mode != "local" || prod.Active.ID != b.DeploymentID || prod.Active.Image != sourceImage {
		t.Fatal("wrong Go deployment")
	}
}

func TestStagePolicyRecheckedAfterPull(t *testing.T) {
	m, d, b := stagingFixture(t, "docker", "")
	must(t, m.Authorize(stageTarget, stageRepo))
	m.services = func() []Check {
		if d.pulls > 1 {
			return []Check{{"bridge", errors.New("missing")}}
		}
		return nil
	}
	d.stopped = true
	if _, err := m.LaunchStaging(t.Context(), stageSource, stageTarget, b.ID); err == nil || !d.stopped || d.removes != 1 {
		t.Fatal("failed to stop before execution")
	}
}
