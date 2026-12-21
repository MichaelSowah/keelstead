// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"os"
	"path/filepath"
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
