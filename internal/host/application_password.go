// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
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

// applicationLogin is what a new copy of the site opens a database with. That
// is the second login from the moment it works until the application's own has
// its new password.
func applicationLogin(db *inventory.Store, key []byte, s site.Site, d site.Database) (name, password string, err error) {
	second, err := db.SecondLogin(d)
	if err != nil {
		return "", "", err
	}
	if second.State == "complete" {
		next, err := db.NextPassword(key, s, d, false)
		if err != nil || next != "" {
			return second.Name, next, err
		}
	}
	password, err = db.DatabasePassword(key, s, d, false)
	return d.Role(false), password, err
}

// applicationPending reports a password change that was begun and not finished.
func applicationPending(db *inventory.Store, s site.Site, d site.Database) (bool, error) {
	pending, err := db.PasswordPending(s, d, false)
	if err != nil || pending {
		return pending, err
	}
	second, err := db.SecondLogin(d)
	return second.Name != "", err
}

// applicationReview refuses what would stop halfway. The site restarts twice,
// so everything that refuses a restart refuses this.
func applicationReview(db *inventory.Store, s site.Site, name string) (d site.Database, continuing bool, err error) {
	i := slices.IndexFunc(s.Databases(), func(d site.Database) bool { return d.Name == name })
	if i < 0 {
		return d, false, agent.Refusal("not_found")
	}
	if d = s.Databases()[i]; d.State != "complete" {
		return d, false, agent.Refusal("database_incomplete")
	}
	named, err := db.ChosenNames()
	switch {
	case err != nil:
		return d, false, err
	case !named:
		return d, false, agent.Refusal("database_upgrade")
	case s.Candidate.Open():
		return d, false, stagingBlocker(s)
	case s.Revision == 0:
		return d, false, agent.Refusal("deployment_required")
	case s.Stopped:
		// A stopped copy keeps the values it was made with.
		return d, false, agent.Refusal("site_stopped")
	case s.Allows(s.Active.Image) != nil:
		return d, false, agent.Refusal("stale_plan")
	}
	continuing, err = applicationPending(db, s, d)
	return d, continuing, err
}

func applicationPlan(db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	if !s.Container() || s.EnvironmentName != "production" || s.Recovery {
		return p, agent.Refusal("invalid")
	}
	d, continuing, e := applicationReview(db, s, in.Database)
	if e != nil {
		return p, e
	}
	p.Database, p.DatabaseUser, p.Continuing = d.Name, d.Role(false), continuing
	b.Action = ""
	p.Plan = planHash("application-password/v1", b, p, d, s.Active, s.Candidate)
	return p, nil
}

// A failed restart leaves the site on the copy that was serving, with a login
// that still works.
var errApplicationRestart = errors.New("the site did not restart; repeat the same command to continue")

// ChangeApplicationPassword gives the site's own login a new password. Nobody
// sees it. No login ends while a copy of the site uses it: a second one, which
// acts as the application, serves the site in between.
//
// Every step is recorded before the next begins and is safe to repeat. After
// an interruption both logins work, and the same command continues.
func (m SiteManager) ChangeApplicationPassword(ctx context.Context, domain, database string) error {
	step := func(work func(context.Context, *inventory.Store, []byte, site.Site, site.Database) error) error {
		return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
			d, _, e := applicationReview(db, s, database)
			if e != nil {
				return e
			}
			key, e := os.ReadFile(m.host.key())
			if e != nil {
				return e
			}
			defer clear(key)
			ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()
			return work(ctx, db, key, s, d)
		})
	}
	changed := false
	if err := step(func(ctx context.Context, db *inventory.Store, key []byte, s site.Site, d site.Database) (e error) {
		changed, e = m.openSecond(ctx, db, key, s, d)
		return e
	}); err != nil {
		return err
	}
	if !changed {
		if err := m.renew(ctx, domain); err != nil {
			return errors.Join(errApplicationRestart, err)
		}
		// Every copy now uses the second login.
		if err := step(func(ctx context.Context, db *inventory.Store, key []byte, s site.Site, d site.Database) error {
			next, e := db.NextPassword(key, s, d, false)
			if e != nil {
				return e
			}
			if e = m.tools.on(d.Engine).SetApplicationPassword(ctx, d, next); e != nil {
				return e
			}
			// In PostgreSQL such an application can change the login of the owner as
			// well, and would keep it.
			if d.Owns && !d.MySQL() {
				owner, e := db.DatabasePassword(key, s, d, true)
				if e != nil {
					return e
				}
				if e = m.tools.on(d.Engine).SetOwnerPassword(ctx, d, owner); e != nil {
					return e
				}
			}
			return db.FinishPassword(key, s, d, false)
		}); err != nil {
			return err
		}
	}
	if err := m.renew(ctx, domain); err != nil {
		return errors.Join(errApplicationRestart, err)
	}
	// Every copy now uses the application's own login again.
	return step(m.closeSecond)
}

// openSecond records the new password and makes the second login with it. It
// reports whether an earlier attempt already gave the application its password.
func (m SiteManager) openSecond(ctx context.Context, db *inventory.Store, key []byte, s site.Site, d site.Database) (changed bool, err error) {
	next, err := db.NextPassword(key, s, d, false)
	if err != nil {
		return false, err
	}
	second, err := db.SecondLogin(d)
	if err != nil {
		return false, err
	}
	if next == "" {
		if second.Name != "" {
			return true, nil
		}
		next = agent.NewDatabasePassword()
		if err = db.BeginPassword(key, s, d, false, next); err != nil {
			return false, err
		}
	}
	if second.State == "complete" {
		return false, nil
	}
	u := second.DatabaseUser
	if u.Name == "" {
		u = site.SecondLogin()
	}
	verifier, err := serverOf(d).Verifier(next)
	if err != nil {
		return false, err
	}
	if err = db.AddUser(s, d, u, verifier, key); err != nil {
		return false, err
	}
	if err = m.tools.on(d.Engine).AddUser(ctx, d, u, verifier); errors.Is(err, site.ErrNameTaken) {
		return false, errors.Join(err, db.DropUser(d.ID, u.Name))
	}
	if err != nil {
		return false, err
	}
	return false, db.FinishUser(d, u.Name)
}

func (m SiteManager) closeSecond(ctx context.Context, db *inventory.Store, _ []byte, s site.Site, d site.Database) error {
	second, err := db.SecondLogin(d)
	if err != nil {
		return err
	}
	if err = db.StopUser(s, d, second.DatabaseUser); err != nil {
		return err
	}
	if err = m.tools.on(d.Engine).RemoveUser(ctx, d, second.DatabaseUser, ""); err != nil {
		return err
	}
	return db.FinishUser(d, second.Name)
}

func (m SiteManager) applicationRequest(ctx context.Context, db *inventory.Store, r agent.Request) agent.Result {
	err := m.ChangeApplicationPassword(ctx, r.Domain, r.Selection.Database)
	if err == nil {
		return agent.Result{State: agent.Success, Info: "complete"}
	}
	code := "user_incomplete"
	if errors.Is(err, errApplicationRestart) {
		code = inventory.RestartFailed
		err = m.dropRestart(ctx, db, r.Domain)
	} else {
		err = nil
	}
	if err != nil || requireSettled(db) != nil {
		if rev, e := db.RequestRevision(r.ID); e == nil && rev > 0 {
			return switched(rev)
		}
		return interrupted
	}
	return agent.Result{State: agent.Failed, Info: code}
}
