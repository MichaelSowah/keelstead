// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// Database checks a managed database of a site and both of its logins.
func (m SiteManager) Database(ctx context.Context, domain, name string) (d site.Database, err error) {
	if err = site.DatabaseName(name); err != nil {
		return
	}
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) (e error) {
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		if s.Direct() {
			return errContainerOnly
		}
		for _, v := range s.Databases() {
			if v.Name == name {
				d = v
			}
		}
		if d.ID == "" {
			return errors.New("database not found")
		}
		if d.State == site.DatabaseRemoving {
			return site.ErrRemoving
		}
		if d.State != "complete" {
			return errors.New("provisioning incomplete; repeat database create")
		}
		d, e = m.provision(ctx, db, s, d)
		return e
	})
	return
}

// CreateDatabase makes the first or a further database of a site. The same
// choice finishes one that was interrupted.
func (m SiteManager) CreateDatabase(ctx context.Context, domain string, c site.DatabaseChoice) (d site.Database, err error) {
	if c, err = c.Complete(); err != nil {
		return
	}
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) (e error) {
		d, e = m.createDatabase(ctx, db, s, c)
		return e
	})
	return
}

// SiteDatabase makes a database for a site that was just registered.
func (m SiteManager) SiteDatabase(ctx context.Context, domain, engine string) (d site.Database, err error) {
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if s.Database.ID != "" {
			d, err = m.createDatabase(ctx, db, s, site.DatabaseChoice{Name: s.Database.Name, Owner: s.Database.Owner, App: s.Database.App, Engine: engine})
			return err
		}
		name := "app"
		named, e := db.ChosenNames()
		if e == nil && named {
			name, e = m.freeDatabaseName(ctx, db, s.Domain, engine)
		}
		if e != nil {
			return e
		}
		d, e = m.createDatabase(ctx, db, s, site.DatabaseChoice{Name: name, Engine: engine})
		return e
	})
	return
}

func (m SiteManager) createDatabase(ctx context.Context, db *inventory.Store, s site.Site, c site.DatabaseChoice) (d site.Database, err error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if s.Direct() {
		return d, errContainerOnly
	}
	named, err := db.ChosenNames()
	if err != nil {
		return d, err
	}
	known := slices.ContainsFunc(s.Databases(), func(d site.Database) bool { return d.Name == c.Name })
	if !known {
		if err = driverReady(s, c.Engine); err != nil {
			return d, err
		}
	}
	if named && !known {
		if err = m.tools.on(c.Engine).Free(ctx, c); err != nil {
			return d, err
		}
	}
	if d, err = m.reserve(db, s, c); err != nil {
		return d, err
	}
	return m.provision(ctx, db, s, d)
}

func (m SiteManager) reserve(db *inventory.Store, s site.Site, c site.DatabaseChoice) (d site.Database, err error) {
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return d, err
	}
	defer clear(key)
	return db.CreateDatabase(s, c, key)
}

// copyDatabase gives a staging copy its own database. Its real names are made
// from an ID, so they never meet those of production.
func (m SiteManager) copyDatabase(ctx context.Context, db *inventory.Store, s *site.Site, original site.Database) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return err
	}
	defer clear(key)
	d, err := db.PlanCopy(*s, original, key)
	if err != nil {
		return err
	}
	if d, err = m.provision(ctx, db, *s, d); err != nil {
		return err
	}
	fresh, err := db.Site(s.Domain)
	if err != nil {
		return err
	}
	s.Database, s.Further, s.Config = fresh.Database, fresh.Further, fresh.Config
	return nil
}

// provision finishes a reserved database, or checks one that is complete. The
// caller holds the inventory writer lock.
func (m SiteManager) provision(ctx context.Context, db *inventory.Store, s site.Site, d site.Database) (site.Database, error) {
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return d, err
	}
	defer clear(key)
	app, err := db.DatabasePassword(key, s, d, false)
	if err != nil {
		return d, err
	}
	ddl, err := db.DatabasePassword(key, s, d, true)
	if err != nil {
		return d, err
	}
	if d.State == "complete" {
		return d, m.tools.on(d.Engine).Check(ctx, d, app, ddl)
	}
	if err = m.tools.on(d.Engine).Provision(ctx, d, app, ddl); err != nil {
		return d, err
	}
	if err = db.FinishReserved(s, d); err != nil {
		return d, err
	}
	d.State = "complete"
	return d, nil
}

// mountSocket opens only the server that the site has a database on.
func mountSocket(env *site.Environment, d site.Database) {
	env.Postgres = env.Postgres || !d.MySQL()
	env.MySQL = env.MySQL || d.MySQL()
}

func attachDatabase(db *inventory.Store, key []byte, s site.Site, env *site.Environment, migration, names bool, links map[string]string) error {
	d := s.Database
	role := d.Role(migration)
	pw, err := "", error(nil)
	if migration {
		pw, err = db.Password(key, s, true)
	} else {
		role, pw, err = applicationLogin(db, key, s, d)
	}
	if err != nil {
		return err
	}
	if !d.MySQL() {
		env.Values = append(env.Values, "PGHOST="+site.Socket, "PGPORT=5432", "PGUSER="+role, "PGPASSWORD="+pw, "PGDATABASE="+d.Physical())
	}
	if names {
		env.Values = append(env.Values, d.Connection(s.NodeAddress(), role, pw)...)
	}
	linked, err := d.Follow(s.NodeAddress(), links, role, pw)
	if err != nil {
		return err
	}
	env.Values = append(env.Values, linked...)
	env.Mask = append(env.Mask, pw)
	mountSocket(env, d)
	return nil
}

// attachFurther adds the databases after the first one that are ready. One that
// a developer connects in their own way adds only the way to its server.
func attachFurther(db *inventory.Store, key []byte, s site.Site, config int64, settings map[string]site.Setting, env *site.Environment) error {
	for _, d := range s.Further {
		if d.State != "complete" || config < d.Config {
			continue
		}
		mountSocket(env, d)
		if s.DatabaseVariables(d, settings) == nil {
			continue
		}
		role, pw, err := applicationLogin(db, key, s, d)
		if err != nil {
			return err
		}
		env.Values = append(env.Values, d.FurtherConnection(s.NodeAddress(), role, pw)...)
		env.Mask = append(env.Mask, pw)
	}
	return nil
}
