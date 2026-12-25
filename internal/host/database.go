// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

func (m SiteManager) Database(ctx context.Context, domain, name string, create bool) (result site.Database, err error) {
	if err = site.DatabaseName(name); err != nil {
		return
	}
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if err := m.ensureDatabase(ctx, db, &s, name, create); err != nil {
			return err
		}
		result = s.Database
		return nil
	})
	return
}

// The caller holds the inventory writer lock. Provisioning is journaled
// before touching PostgreSQL so retries use the same database and roles.
func (m SiteManager) ensureDatabase(ctx context.Context, db *inventory.Store, s *site.Site, name string, create bool) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if s.Direct() {
		return errContainerOnly
	}
	key, e := os.ReadFile(m.host.key())
	if e != nil {
		return e
	}
	if create {
		s.Database, e = db.PlanDatabase(*s, name, key)
		if e != nil {
			return e
		}
	}
	d := s.Database
	if d.ID == "" || d.Name != name {
		return errors.New("database not found")
	}
	app, e := db.Password(key, *s, false)
	if e != nil {
		return e
	}
	ddl, e := db.Password(key, *s, true)
	if e != nil {
		return e
	}
	if d.State == "provisioning" && create {
		if e = postgres.Provision(ctx, d, app, ddl); e != nil {
			return e
		}
		if e = db.FinishDatabase(*s); e != nil {
			return e
		}
		s.Database.State = "complete"
		s.Config = d.Config
	} else if d.State != "complete" {
		return errors.New("provisioning incomplete; repeat database create")
	} else if e = postgres.Check(ctx, d, app, ddl); e != nil {
		return e
	}
	return nil
}

func attachDatabase(db *inventory.Store, key []byte, s site.Site, env *site.Environment, migration, names bool) error {
	d := s.Database
	pw, err := db.Password(key, s, migration)
	if err != nil {
		return err
	}
	env.Values = append(env.Values, "PGHOST="+site.Socket, "PGPORT=5432", "PGUSER="+d.Role(migration), "PGPASSWORD="+pw, "PGDATABASE="+d.Physical())
	if names {
		env.Values = append(env.Values, d.Connection(migration, pw)...)
	}
	env.Mask = append(env.Mask, pw)
	env.Postgres = true
	return nil
}
