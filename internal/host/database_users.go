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
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

// The owner runs a site's migrations. It is no added user, but its password
// changes in the same way.
const ownerRole = "owner"

// databaseLogin finds the login a request is about. The application's own is
// not among them: its password has an action that keeps the site online.
func databaseLogin(db *inventory.Store, s site.Site, op string, in management.Selection) (d site.Database, u site.DatabaseUser, continuing bool, err error) {
	i := slices.IndexFunc(s.Databases(), func(d site.Database) bool { return d.Name == in.Database })
	if i < 0 {
		return d, u, false, agent.Refusal("not_found")
	}
	if d = s.Databases()[i]; d.State != "complete" {
		return d, u, false, agent.Refusal("database_incomplete")
	}
	users, err := db.Users(d)
	if err != nil {
		return d, u, false, err
	}
	known := slices.IndexFunc(users, func(u inventory.User) bool { return u.Name == in.Name && u.Role != site.UserSecond })
	if op == "database-user-add" {
		u = site.DatabaseUser{Name: in.Name, Role: in.Permission}
		if known >= 0 && users[known].DatabaseUser == u && users[known].State == "adding" {
			return d, u, true, nil
		}
		if err = u.Validate(); err == nil {
			err = db.MayAddUser(d, u)
		}
		return d, u, false, err
	}
	if known >= 0 {
		u, state := users[known].DatabaseUser, users[known].State
		if op == "database-user-password" && state != "complete" && state != "password" {
			return d, u, false, agent.Refusal("user_incomplete")
		}
		return d, u, state == "password" || state == "removing", nil
	}
	if op == "database-user-password" && in.Name == d.Role(true) {
		pending, e := db.PasswordPending(s, d, true)
		return d, site.DatabaseUser{Name: in.Name, Role: ownerRole}, pending, e
	}
	return d, u, false, agent.Refusal("not_found")
}

func (m SiteManager) databaseUserReview(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	if !s.Container() || s.EnvironmentName != "production" || s.Recovery {
		return p, agent.Refusal("invalid")
	}
	d, u, continuing, e := databaseLogin(db, s, p.Action, in)
	if e == nil && p.Action == "database-user-add" && !continuing {
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		e = m.tools.postgres().FreeUser(probe, d, u)
	}
	var code agent.Refusal
	if errors.As(e, &code) {
		return p, code
	}
	if e != nil {
		return p, nameRefusal(e)
	}
	p.Database, p.DatabaseUser, p.Permission, p.Continuing = d.Name, u.Name, u.Role, continuing
	// Somebody else can change this login's password, or remove a user and add
	// another with the same name.
	last, e := db.UserChange(d, u.Name)
	if u.Role == ownerRole {
		last, e = db.OwnerChange(s, d)
	}
	if e != nil {
		return p, e
	}
	b.Action = ""
	p.Plan = planHash("database-user/v3", b, p, d, last)
	return p, nil
}

// beginLogin records what changes before the database server is asked.
func beginLogin(db *inventory.Store, key []byte, s site.Site, d site.Database, u site.DatabaseUser, op, password string) (inventory.AccountChange, error) {
	c := inventory.AccountChange{Database: d.ID, Name: u.Name, Role: u.Role, Step: "removing"}
	if op == "database-user-remove" {
		return c, db.StopUser(s, d, u)
	}
	c.Step = "password"
	if u.Role == ownerRole {
		return c, db.BeginPassword(key, s, d, true, password)
	}
	v, err := postgres.Verifier(password)
	if err != nil {
		return c, err
	}
	if op == "database-user-add" {
		c.Step = "adding"
		return c, db.AddUser(s, d, u, v, key)
	}
	return c, db.ChangeUser(s, d, u, v, key)
}

// loginWork turns a recorded change into the work on the database server and
// the record that it is done. Everything it needs was recorded, so a change
// can also be finished after a crash.
func (m SiteManager) loginWork(db *inventory.Store, key []byte, s site.Site, c inventory.AccountChange) (work func(context.Context) error, finish func() error, err error) {
	i := slices.IndexFunc(s.Databases(), func(d site.Database) bool { return d.ID == c.Database })
	if i < 0 {
		return nil, nil, errors.New("database not found")
	}
	d, u, pg := s.Databases()[i], site.DatabaseUser{Name: c.Name, Role: c.Role}, m.tools.postgres()
	finish = func() error { return db.FinishUser(d, u.Name) }
	if u.Role == ownerRole || c.Step == "removing" && u.Role == site.UserMigration {
		// A migration user could act as the owner, so the owner's password is
		// set again. A change of it that was begun earlier ends here too.
		owner, e := db.NextPassword(key, s, d, true)
		if e != nil {
			return nil, nil, e
		}
		if owner != "" {
			finish = func() error { return db.FinishPassword(key, s, d, true) }
		}
		if u.Role == ownerRole {
			if owner == "" {
				return nil, nil, errors.New("no password change was begun")
			}
			return func(ctx context.Context) error { return pg.SetOwnerPassword(ctx, d, owner) }, finish, nil
		}
		change := finish
		finish = func() error { return db.FinishUser(d, u.Name) }
		if owner != "" {
			finish = func() error { return errors.Join(change(), db.FinishUser(d, u.Name)) }
		} else if owner, e = db.DatabasePassword(key, s, d, true); e != nil {
			return nil, nil, e
		}
		return func(ctx context.Context) error { return pg.RemoveUser(ctx, d, u, owner) }, finish, nil
	}
	if c.Step == "removing" {
		return func(ctx context.Context) error { return pg.RemoveUser(ctx, d, u, "") }, finish, nil
	}
	v, err := db.UserVerifier(key, s, d, u)
	if err != nil {
		return nil, nil, err
	}
	if c.Step == "adding" {
		return func(ctx context.Context) error { return pg.AddUser(ctx, d, u, v) }, finish, nil
	}
	return func(ctx context.Context) error { return pg.SetUserPassword(ctx, d, u, v) }, finish, nil
}

// endLogin records how the work ended. Somebody else may have made a login
// with the same name in the meantime. Then there is nothing to continue.
func endLogin(db *inventory.Store, c inventory.AccountChange, finish func() error, err error) error {
	if err == nil {
		return finish()
	}
	if c.Step == "adding" && errors.Is(err, site.ErrNameTaken) {
		return errors.Join(err, db.DropUser(c.Database, c.Name))
	}
	return err
}

func (m SiteManager) databaseUserRequest(parent context.Context, db *inventory.Store, r agent.Request) agent.Result {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 60*time.Second)
	defer cancel()
	failed := agent.Result{State: agent.Failed, Info: "user_incomplete"}
	s, e := db.Site(r.Domain)
	if e != nil {
		return interrupted
	}
	key, e := os.ReadFile(m.host.key())
	if e != nil {
		return failed
	}
	defer clear(key)
	d, u, _, e := databaseLogin(db, s, r.Operation, *r.Selection)
	if e != nil {
		return failed
	}
	c, e := beginLogin(db, key, s, d, u, r.Operation, r.Selection.Password)
	if e != nil {
		return failed
	}
	work, finish, e := m.loginWork(db, key, s, c)
	if e != nil {
		return failed
	}
	_, lost, e := m.withoutWriter(ctx, db, s, d, func() error { return work(ctx) })
	if lost {
		return interrupted
	}
	if e = endLogin(db, c, finish, e); errors.Is(e, site.ErrNameTaken) {
		return agent.Result{State: agent.Failed, Info: "name_taken"}
	}
	if e != nil {
		return failed
	}
	return agent.Result{State: agent.Success, Info: "complete"}
}

// completeLogin finishes the change of a request the agent did not end. Its
// password was already shown, so it has to become the real one.
func (m SiteManager) completeLogin(j agent.Job) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = m.inventoryContext(asCaller(ctx, agentWriter), true, func(db *inventory.Store, h inventory.Server) error {
		if matches, err := db.MatchesInventory(j.Inventory); err != nil || !matches || h.ID != j.Server {
			return err
		}
		c, err := db.PendingAccount(j.ID)
		if err != nil || c.Step == "" {
			return err
		}
		s, err := db.Site(j.Domain)
		if err != nil {
			return err
		}
		return m.applyLogin(ctx, db, s, c)
	})
}

// applyLogin does the whole change while the caller holds the writer lock.
func (m SiteManager) applyLogin(ctx context.Context, db *inventory.Store, s site.Site, c inventory.AccountChange) error {
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return err
	}
	defer clear(key)
	work, finish, err := m.loginWork(db, key, s, c)
	if err != nil {
		return err
	}
	return endLogin(db, c, finish, work(ctx))
}

func (m SiteManager) changeLogin(ctx context.Context, domain, op string, in management.Selection) (password string, err error) {
	if management.MakesPassword(op) {
		password = agent.NewDatabasePassword()
	}
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		if s.Direct() {
			return errContainerOnly
		}
		d, u, continuing, e := databaseLogin(db, s, op, in)
		var code agent.Refusal
		if errors.As(e, &code) {
			switch code {
			case "not_found":
				return errors.New("this site has no such database or user")
			case "database_incomplete":
				return errors.New("provisioning incomplete; repeat database create")
			case "user_incomplete":
				return errors.New("an earlier change of this user is not finished; repeat or remove it")
			}
		}
		if e == nil && op == "database-user-add" && !continuing {
			e = m.tools.postgres().FreeUser(ctx, d, u)
		}
		if e != nil {
			return e
		}
		key, e := os.ReadFile(m.host.key())
		if e != nil {
			return e
		}
		defer clear(key)
		c, e := beginLogin(db, key, s, d, u, op, password)
		if e != nil {
			return e
		}
		return m.applyLogin(ctx, db, s, c)
	})
	if err != nil {
		password = ""
	}
	return
}

// AddDatabaseUser returns the new user's password. It is not kept.
func (m SiteManager) AddDatabaseUser(ctx context.Context, domain, database string, u site.DatabaseUser) (string, error) {
	if !slices.Contains(site.Permissions, u.Role) {
		return "", errors.New("expected --permission=read, write or migration")
	}
	return m.changeLogin(ctx, domain, "database-user-add", management.Selection{Database: database, Name: u.Name, Permission: u.Role})
}

// ChangeDatabasePassword gives an added user or the owner a new password.
func (m SiteManager) ChangeDatabasePassword(ctx context.Context, domain, database, name string) (string, error) {
	return m.changeLogin(ctx, domain, "database-user-password", management.Selection{Database: database, Name: name})
}

func (m SiteManager) RemoveDatabaseUser(ctx context.Context, domain, database, name string) error {
	_, err := m.changeLogin(ctx, domain, "database-user-remove", management.Selection{Database: database, Name: name})
	return err
}

// DatabaseLogins lists every login of a database, Keelstead's own first.
func (m SiteManager) DatabaseLogins(ctx context.Context, domain, database string) (list []management.DatabaseUser, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		s, e := db.Site(domain)
		if e != nil {
			return e
		}
		for _, d := range s.Databases() {
			if d.Name == database {
				list, e = databaseLogins(db, s, d)
				return e
			}
		}
		return errors.New("database not found")
	})
	return
}

func databaseLogins(db *inventory.Store, s site.Site, d site.Database) ([]management.DatabaseUser, error) {
	list := []management.DatabaseUser{}
	for _, v := range []struct {
		name      string
		migration bool
	}{{ownerRole, true}, {"application", false}} {
		pending, err := db.PasswordPending(s, d, v.migration)
		if err != nil {
			return nil, err
		}
		if !v.migration {
			if pending, err = applicationPending(db, s, d); err != nil {
				return nil, err
			}
		}
		u := management.DatabaseUser{Name: d.Role(v.migration), Permission: v.name, System: true, Status: "ready"}
		if pending {
			u.Status, u.PendingAction = "incomplete", "password"
		}
		if d.State != "complete" {
			u.Status, u.PendingAction = "incomplete", ""
		}
		list = append(list, u)
	}
	users, err := db.Users(d)
	if err != nil {
		return nil, err
	}
	for _, v := range users {
		if v.Role == site.UserSecond {
			continue
		}
		u := management.DatabaseUser{Name: v.Name, Permission: v.Role, Status: "ready"}
		if v.State != "complete" {
			u.Status, u.PendingAction = "incomplete", v.State
		}
		if d.State != "complete" {
			u.Status, u.PendingAction = "incomplete", ""
		}
		list = append(list, u)
	}
	return list, nil
}
