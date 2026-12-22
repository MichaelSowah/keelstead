// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"os"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

func databaseReview(db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, name string) (management.DeploymentPlan, error) {
	if !s.Container() || s.EnvironmentName != "production" || s.Recovery || site.DatabaseName(name) != nil {
		return p, agent.Refusal("invalid")
	}
	if s.Candidate.Open() {
		return p, agent.Refusal("candidate_pending")
	}
	if registrationReady(db) != nil {
		return p, agent.Refusal("unavailable")
	}
	if d := s.Database; d.ID != "" {
		if d.Name != name || d.State != "provisioning" {
			return p, agent.Refusal("database_exists")
		}
		if d.Config != s.Config+1 {
			return p, agent.Refusal("stale_plan")
		}
		p.Continuing = true
	} else {
		vars, e := db.Settings(s, s.Config, nil)
		if e != nil {
			return p, e
		}
		for k := range vars {
			if site.Reserved(k) {
				return p, agent.Refusal("setting_conflict")
			}
		}
	}
	p.Database = name
	p.Protected = true
	b.Action = ""
	p.Plan = planHash("database/v1", b, p, s.Database, s.Stopped, s.Active.ID)
	return p, nil
}

// The request journal and the provisioning reservation precede every
// PostgreSQL mutation. No open SQLite transaction spans the external work.
func (m SiteManager) databaseRequest(parent context.Context, db *inventory.Store, r agent.Request) agent.Result {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 60*time.Second)
	defer cancel()
	failed := agent.Result{State: agent.Failed, Info: "database_incomplete"}
	s, e := db.Site(r.Domain)
	if e != nil {
		return interrupted
	}
	key, e := os.ReadFile(m.host.key())
	if e != nil {
		return failed
	}
	defer clear(key)
	d, e := db.PlanDatabase(s, r.Selection.Name, key)
	if e != nil || d.State != "provisioning" {
		return failed
	}
	s.Database = d
	app, e := db.Password(key, s, false)
	if e != nil {
		return failed
	}
	ddl, e := db.Password(key, s, true)
	if e != nil {
		return failed
	}
	owner := ctx.Value(captureKey{}).(*captureOwner)
	guard := owner.guard
	if e = guard.handoff(ctx, []site.Site{s}, ".work"); e != nil {
		if guard.writer == nil {
			return interrupted
		}
		return failed
	}
	err := postgres.ProvisionManaged(ctx, d, app, ddl)
	// The reservation outlives the helper deadline. Take the writer directly:
	// a queued waiter may itself be waiting for our site.
	finish, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	guard.writer, e = gateLock(finish, m.host.data)
	if e != nil {
		return interrupted
	}
	fresh, e := db.Site(r.Domain)
	if e != nil || fresh.ID != s.ID || fresh.ServerID != s.ServerID || fresh.Revision != s.Revision || fresh.Config != s.Config || fresh.Database != d || fresh.Candidate.Open() {
		return interrupted
	}
	if err != nil {
		return failed
	}
	if db.FinishProvisioning(fresh) != nil {
		return interrupted
	}
	return agent.Result{State: agent.Success, Info: "complete"}
}
