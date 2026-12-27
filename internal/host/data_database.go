// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// nameRefusal turns a refused name into what the screen shows.
func nameRefusal(err error) error {
	var known agent.Refusal
	if errors.As(err, &known) {
		return err
	}
	for cause, code := range map[error]agent.Refusal{
		site.ErrName: "invalid", site.ErrNameReserved: "name_reserved", site.ErrNameTaken: "name_taken",
		site.ErrDatabaseLimit: "database_limit", site.ErrUserLimit: "user_limit", site.DatabasesUpgrade: "database_upgrade",
	} {
		if errors.Is(err, cause) {
			return site.InField(site.RefusedField(err), code)
		}
	}
	return errors.Join(agent.Refusal("unavailable"), err)
}

// wholeDatabases refuses while a site has a database that is not finished, or
// one whose removal is not. Every review that needs them all asks this first,
// so the page can always point to that database.
func wholeDatabases(sites ...site.Site) error {
	if slices.ContainsFunc(sites, site.Site.Provisioning) {
		return agent.Refusal("database_incomplete")
	}
	return nil
}

func (m SiteManager) databaseReview(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	if !s.Container() || s.EnvironmentName != "production" || s.Recovery {
		return p, agent.Refusal("invalid")
	}
	c, e := in.NewDatabase().Complete()
	if e != nil {
		return p, nameRefusal(e)
	}
	if s.Candidate.Open() {
		return p, agent.Refusal("candidate_pending")
	}
	if registrationReady(db) != nil {
		return p, agent.Refusal("unavailable")
	}
	vars, e := db.Settings(s, s.Config, nil)
	if e != nil {
		return p, e
	}
	d, e := db.FindDatabase(s, c)
	if errors.Is(e, site.ErrRemoving) {
		return p, agent.Refusal("database_incomplete")
	}
	exists := site.InField(site.FieldName, agent.Refusal("database_exists"))
	if e != nil {
		return p, exists
	}
	switch {
	case d.State == "complete":
		return p, exists
	case d.ID != "" && d.Config != s.Config+1:
		return p, agent.Refusal("stale_plan")
	case d.ID != "":
		p.Continuing = true
	case s.Provisioning():
		return p, wholeDatabases(s)
	default:
		if e = driverReady(s, c.Engine); e != nil {
			return p, e
		}
		if s.Database.ID == "" && c.Engine != site.MySQL {
			for k := range vars {
				if site.Reserved(k) {
					return p, agent.Refusal("setting_conflict")
				}
			}
		}
		if e = db.MayCreate(s, c); e != nil {
			return p, nameRefusal(e)
		}
		named, e := db.ChosenNames()
		if e != nil {
			return p, e
		}
		if d = (site.Database{Name: c.Name, Engine: c.Engine}); named {
			d.Real, d.Owner, d.App = c.Name, c.Owner, c.App
			probe, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			if e = m.tools.on(c.Engine).Free(probe, c); e != nil {
				return p, nameRefusal(e)
			}
		}
	}
	p.Database, p.DatabaseOwner, p.DatabaseUser = c.Name, d.Owner, d.App
	names := s
	if s.Database.ID == "" {
		names.Database = d
	}
	// The first database of a site that has run before without the standard
	// names gets only the ones PostgreSQL itself reads.
	uses, e := db.UsesNames(s)
	if e != nil {
		return p, e
	}
	if d.ID != names.Database.ID || supplied(d, uses) {
		p.Supplied = names.DatabaseVariables(d, vars)
		if p.Supplied == nil {
			p.LeftAlone = names.DatabaseVariables(d, nil)
		}
	}
	b.Action = ""
	p.Plan = planHash("database/v2", b, p, s.Database, s.Further, s.Stopped, s.Active.ID)
	return p, nil
}

// The request journal and the provisioning reservation precede every
// change on a database server. No open SQLite transaction spans the external work.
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
	d, e := db.CreateDatabase(s, r.Selection.NewDatabase(), key)
	if e != nil || d.State != "provisioning" {
		return failed
	}
	app, e := db.DatabasePassword(key, s, d, false)
	if e != nil {
		return failed
	}
	ddl, e := db.DatabasePassword(key, s, d, true)
	if e != nil {
		return failed
	}
	fresh, lost, e := m.withoutWriter(ctx, db, s, d, func() error { return m.tools.on(d.Engine).Provision(ctx, d, app, ddl) })
	if lost || e == nil && fresh.Candidate.Open() {
		return interrupted
	}
	if e != nil {
		return failed
	}
	if db.FinishProvisioning(fresh, d) != nil {
		return interrupted
	}
	return agent.Result{State: agent.Success, Info: "complete"}
}

// withoutWriter works on the database server while other sites can change. The
// request keeps this site to itself. Lost means that nobody can say any more
// what the site looks like, or that the writer lock did not come back.
func (m SiteManager) withoutWriter(ctx context.Context, db *inventory.Store, s site.Site, d site.Database, work func() error) (fresh site.Site, lost bool, err error) {
	guard := ctx.Value(captureKey{}).(*captureOwner).guard
	if err = guard.handoff(ctx, []site.Site{s}, ".work"); err != nil {
		return s, guard.writer == nil, err
	}
	err = work()
	// The reservation outlives the helper deadline. Take the writer directly:
	// a queued waiter may itself be waiting for our site.
	finish, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	var e error
	if guard.writer, e = gateLock(finish, m.host.data); e != nil {
		return s, true, e
	}
	fresh, e = db.Site(s.Domain)
	if e != nil || fresh.ID != s.ID || fresh.ServerID != s.ServerID || fresh.Revision != s.Revision || fresh.Config != s.Config || !slices.Contains(fresh.Databases(), d) {
		return s, true, errors.New("site changed")
	}
	return fresh, false, err
}
