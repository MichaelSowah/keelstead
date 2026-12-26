// SPDX-License-Identifier: AGPL-3.0-only
package host

import (
	"errors"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
	"os"
	"testing"
)

func TestDashboardProvisionDatabase(t *testing.T) {
	requireBackupLab(t)
	for _, interrupted := range []bool{false, true} {
		m, _ := deploymentLab(t)
		ctx := t.Context()
		s, e := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
		must(t, e)
		sel := management.Selection{Name: "orders"}
		const op = "database-create"
		j, r := reviewDeployment(t, m, s, op, sel)
		if interrupted {
			key, e := os.ReadFile(m.host.key())
			must(t, e)
			must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
				if e := db.BeginRequest(j.ID, op, s.ID, j.Fingerprint); e != nil {
					return e
				}
				d, e := db.PlanDatabase(s, sel.Name, key)
				s.Database = d
				return e
			}))
			if got := m.Recover(j); got.State != agent.Failed || m.Recover(j) != got {
				t.Fatal(got)
			}
			_, _, e = m.ManagementDeployment(ctx, s.ID, op, management.Selection{Name: "other"})
			if !errors.Is(e, agent.Refusal("database_incomplete")) {
				t.Fatal(e)
			}
			j, r = reviewDeployment(t, m, s, op, sel)
		}
		result := m.Execute(ctx, j, r, func() bool { return true })
		if result.State != agent.Success || m.Recover(j) != result {
			t.Fatal(result)
		}
		after, e := m.recorded(s.Domain)
		must(t, e)
		if after.Config != s.Config+1 || after.Database.State != "complete" || after.Revision != s.Revision || interrupted && after.Database.ID != s.Database.ID {
			t.Fatal(after.Database)
		}
		must(t, postgres.InspectManaged(ctx, after.Database, true))
		_, _, e = m.ManagementDeployment(ctx, s.ID, op, sel)
		if !errors.Is(e, agent.Refusal("database_exists")) {
			t.Fatal(e)
		}
		_, e = probeSQL(ctx, after, "GRANT CREATE ON SCHEMA public TO "+after.Database.Role(false))
		must(t, e)
		if postgres.InspectManaged(ctx, after.Database, true) == nil {
			t.Fatal("accepted grant drift")
		}
	}
}
