// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"

	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type catalogueDocker struct {
	*replicaDocker
	refusal string
}

func (d *catalogueDocker) CheckDefinition(context.Context, site.Site, []string) string {
	return d.refusal
}
func runtimeFixture(t *testing.T) (SiteManager, site.Site, *catalogueDocker) {
	t.Helper()
	m, web := deploymentLab(t)
	s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	must(t, m.Authorize(s.Domain, stageRepo))
	s = applyDeployment(t, m, s, "launch", management.Selection{Digest: strings.TrimPrefix(sourceImage, stageRepo+"@")})
	s = applyDeployment(t, m, s, "activate", management.Selection{Candidate: s.Candidate.ID, Visibility: "local"})
	d := &catalogueDocker{replicaDocker: &replicaDocker{processDocker: &processDocker{stageDocker: &stageDocker{testDocker: web}, owners: map[string]string{}}, live: map[string]string{}, identities: map[string]site.Process{}, stuck: map[string]bool{}}}
	m.connect = func() (candidateEngine, error) { return d, nil }
	return m, s, d
}
func TestDashboardGroupActions(t *testing.T) {
	m, s, d := runtimeFixture(t)
	ctx := t.Context()
	in := management.Selection{Group: "imports", Definition: "laravel-queue-v1", Replicas: 1, Drain: 30}
	for _, q := range []string{"", "priority", "high,default", "a,b,c,d"} {
		in.Queues = q
		p, _, e := m.ManagementDeployment(ctx, s.ID, "worker-enable", in)
		must(t, e)
		want := []string{"php", "artisan", "queue:work"}
		if q != "" {
			want = append(want, "--queue="+q)
		}
		if !slices.Equal(p.Command, want) || !p.Protected {
			t.Fatal(p)
		}
		applyDeployment(t, m, s, "worker-enable", in)
		if !slices.Equal(replicas(t, m)[0].Args, want) {
			t.Fatal(q)
		}
		stale, j := reviewDeployment(t, m, s, "worker-scale", management.Selection{Group: "imports", Replicas: 4})
		for _, n := range []int{4, 2} {
			applyDeployment(t, m, s, "worker-scale", management.Selection{Group: "imports", Replicas: n})
		}
		applyDeployment(t, m, s, "worker-disable", management.Selection{Group: "imports"})
		if got := m.Execute(ctx, stale, j, func() bool { t.Fatal("stale"); return true }); got.State != agent.Failed {
			t.Fatal(got)
		}
	}
	for _, id := range []string{"app-scheduler-v1", "laravel-scheduler-v1"} {
		applyDeployment(t, m, s, "scheduler-enable", management.Selection{Definition: id, Drain: 12})
		applyDeployment(t, m, s, "scheduler-disable", management.Selection{})
	}
	d.refusal = "artisan_missing"
	if _, _, err := m.ManagementDeployment(ctx, s.ID, "worker-enable", in); err != agent.Refusal(d.refusal) {
		t.Fatal(err)
	}
}

func TestDashboardSettingsReview(t *testing.T) {
	m, s, _ := runtimeFixture(t)
	v := "private-marker"
	in := management.Selection{Name: "APP_KEY", Mode: "add", Kind: "secret", Draft: "test-only", Value: &v}
	p, _, e := m.ManagementDeployment(t.Context(), s.ID, "env-set", in)
	must(t, e)
	v = "different"
	next, _, e := m.ManagementDeployment(t.Context(), s.ID, "env-set", in)
	must(t, e)
	if p.Plan != next.Plan || !p.Protected {
		t.Fatal("digest must bind draft reference, never value")
	}
	s = applyDeployment(t, m, s, "env-set", in)
	if s.Config == s.Active.Config {
		t.Fatal("implicitly applied")
	}
	in.Mode, in.Kind = "replace", "setting"
	if _, _, e = m.ManagementDeployment(t.Context(), s.ID, "env-set", in); e != agent.Refusal("setting_conflict") {
		t.Fatal(e)
	}
	in.Name = "PGPASSWORD"
	if _, _, e = m.ManagementDeployment(t.Context(), s.ID, "env-set", in); e != agent.Refusal("managed_setting") {
		t.Fatal(e)
	}
	s = applyDeployment(t, m, s, "env-unset", management.Selection{Name: "APP_KEY"})
	settings, e := m.ManagementSettings(t.Context(), s.ID)
	must(t, e)
	if len(settings.Variables) != 0 || !settings.Pending {
		t.Fatal(settings)
	}
}

type fullDatabase struct{ error }

func (fullDatabase) Code() int { return 13 }
func TestDashboardRuntimeFailures(t *testing.T) {
	for err, want := range map[error]string{fullDatabase{errors.New("full")}: "storage", syscall.ENOSPC: "storage", syscall.EDQUOT: "storage", site.ErrSettingsLimit: "settings_limit", os.ErrPermission: "unavailable"} {
		if code := settingFailure(fmt.Errorf("change: %w", err)); code != want {
			t.Fatal(code)
		}
	}
	if processRefusal(engine.ErrOvercommit) != "capacity" || processRefusal(&engine.BridgeCapacityError{}) != "network_capacity" {
		t.Fatal("late refusal")
	}
	if processCode(errors.Join(&processOutcome{"drain_pending", context.DeadlineExceeded}, os.ErrPermission)) != "" {
		t.Fatal("lost unknown outcome")
	}
	m, s, _ := runtimeFixture(t)

	j, r := reviewDeployment(t, m, s, "uploads-enable", management.Selection{})
	if got := m.Execute(t.Context(), j, r, func() bool { must(t, os.Rename(m.host.sites, m.host.sites+".saved")); return true }); got.State != agent.Failed || got.Info != "unavailable" {
		t.Fatal(got)
	}
}

func TestDashboardCombinedSettingsLimit(t *testing.T) {
	m, s, _ := runtimeFixture(t)
	_, e := m.ChangeSettings(s.Domain, map[string]site.Setting{"ONE": {Value: strings.Repeat("a", 65520)}, "TWO": {Value: strings.Repeat("b", 65520)}})
	must(t, e)
	s, e = m.recorded(s.Domain)
	must(t, e)
	v := strings.Repeat("c", 64)
	j, r := reviewDeployment(t, m, s, "env-set", management.Selection{Kind: "secret", Mode: "add", Draft: "fixture", Name: "THREE", Value: &v})
	out := m.Execute(t.Context(), j, r, func() bool { return true })
	if out.State != agent.Failed || out.Info != "settings_limit" {
		t.Fatal(out)
	}
	latest, e := m.recorded(s.Domain)
	must(t, e)
	if latest.Config != s.Config {
		t.Fatal("changed configuration")
	}
}
