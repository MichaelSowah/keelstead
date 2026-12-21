// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"os"
	"testing"
)

func TestDashboardStageData(t *testing.T) {
	requireBackupLab(t)
	for _, op := range []string{"stage-create", "stage-seed"} {
		t.Run(op, func(t *testing.T) {
			m, d := deploymentLab(t)
			ctx := t.Context()
			m.connect = func() (candidateEngine, error) { return &processDocker{stageDocker: &stageDocker{testDocker: d}}, nil }
			s, err := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
			must(t, err)
			must(t, m.EnableUploads(s.Domain))
			s.Database, err = m.Database(ctx, s.Domain, "orders", true)
			must(t, err)
			_, err = probeSQL(ctx, s, "SET ROLE "+s.Database.Role(true)+";CREATE TABLE customers(email text);INSERT INTO customers VALUES('original')")
			must(t, err)
			must(t, m.Authorize(s.Domain, stageRepo))
			c, err := m.Launch(ctx, s.Domain, sourceImage, 0)
			must(t, err)
			must(t, m.Activate(ctx, s.Domain, c.ID, "local", 0))
			s, err = m.recorded(s.Domain)
			must(t, err)
			dir, e := m.host.uploadDir(s, false, 65532)
			must(t, e)
			must(t, os.WriteFile(dir+"/private", []byte("production only"), 0600))
			in := management.Selection{StageDomain: stageTarget}
			s = applyDeployment(t, m, s, "stage-prepare", in)
			facts, e := m.ManagementStaging(ctx, s.ID)
			must(t, e)
			in.Baseline = facts.BaselineID
			if op == "stage-seed" {
				root := m.host.config + "/staging-masks"
				must(t, os.Mkdir(root, 0700))
				path := root + "/" + s.ID + ".json"
				policy := []byte(`[{"table":"customers","column":"email","action":"null"}]`)
				must(t, os.WriteFile(path, policy, 0600))
				facts, e = m.ManagementStaging(ctx, s.ID)
				must(t, e)
				in.Policy = facts.PolicyID
				if in.Policy == "" {
					t.Fatal("missing mask")
				}
				j, r := reviewDeployment(t, m, s, op, in)
				must(t, os.WriteFile(path, append(policy, ' '), 0600))
				if got := m.Execute(ctx, j, r, func() bool { t.Fatal("started changed policy"); return true }); got.State != agent.Failed {
					t.Fatal(got)
				}
				must(t, os.WriteFile(path, policy, 0600))
			}
			s = applyDeployment(t, m, s, op, in)
			st, e := m.recorded(stageTarget)
			must(t, e)
			if st.Database.ID == s.Database.ID || st.Database.State != "complete" || !st.Uploads || st.MemoryLimit() != 256 {
				t.Fatal(st)
			}
			dir, e = m.host.uploadDir(st, false, 65532)
			must(t, e)
			if _, e = os.Stat(dir + "/private"); !os.IsNotExist(e) {
				t.Fatal("copied uploads")
			}
			row := "SELECT to_regclass('public.customers') IS NULL"
			if op == "stage-seed" {
				row = "SELECT email IS NULL FROM customers"
			}
			value, e := probeSQL(ctx, st, row)
			must(t, e)
			if value != "t" {
				t.Fatal(value)
			}
			value, e = probeSQL(ctx, s, "SELECT email FROM customers")
			must(t, e)
			if value != "original" {
				t.Fatal(value)
			}
		})
	}
}
