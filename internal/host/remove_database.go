// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// DatabaseRemoval is what an operator reads before typing the name.
type DatabaseRemoval struct {
	Domain   string
	Database site.Database
	Bytes    int64
	// Users lose their access. Variables go with the next start of the site.
	Users, Variables []string
	// Continuing means that an earlier removal stopped. Its backup exists.
	Continuing bool
	// Backup is the verified backup made just before the removal.
	Backup string
}

var errRemovalChanged = errors.New("the site or its database changed; start the removal again")

// RemoveDatabase deletes a further database of a site for good. It asks first,
// then saves the site, and only then touches anything.
func (m SiteManager) RemoveDatabase(ctx context.Context, domain, name, version string, confirm func(DatabaseRemoval) error) (p DatabaseRemoval, err error) {
	if confirm == nil {
		return p, errors.New("removing a database needs a confirmation")
	}
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) (e error) {
		p, e = m.removalPlan(ctx, db, s, name)
		return e
	})
	if err != nil {
		return p, err
	}
	if err = confirm(p); err != nil {
		return p, err
	}
	if !p.Continuing {
		r, err := m.Backup(ctx, domain, version)
		if err == nil {
			_, err = m.VerifyBackup(r.ID)
		}
		if err != nil {
			return p, fmt.Errorf("nothing was removed, because the backup before it failed: %w", err)
		}
		p.Backup = r.ID
	}
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		now, err := m.removalPlan(ctx, db, s, name)
		if err != nil {
			return err
		}
		if now.Database.ID != p.Database.ID || now.Continuing != p.Continuing {
			return errRemovalChanged
		}
		ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		defer cancel()
		d := now.Database
		if err = db.BeginRemoval(s, d); err != nil {
			return err
		}
		if err = m.tools.postgres().Remove(ctx, d); err == nil {
			err = db.FinishRemoval(s, d)
		}
		if err != nil {
			return errors.Join(site.ErrRemoving, err)
		}
		return nil
	})
	return p, err
}

func (m SiteManager) removalPlan(ctx context.Context, db *inventory.Store, s site.Site, name string) (p DatabaseRemoval, err error) {
	if s.Direct() {
		return p, errContainerOnly
	}
	p.Domain = s.Domain
	for _, d := range s.Databases() {
		if d.Name == name {
			p.Database = d
		}
	}
	d := p.Database
	switch {
	case d.ID == "":
		return p, errors.New("database not found")
	case d.ID == s.Database.ID:
		return p, errors.New("this is the main database of the site; it goes when you retire the site and remove it for good")
	case s.Candidate.Open():
		return p, errors.New("finish or discard the prepared version of the site first")
	case d.State == site.DatabaseRemoving:
		p.Continuing = true
		return p, nil
	case s.Provisioning():
		return p, errors.New("finish the database that was started first")
	}
	users, err := db.Users(d)
	if err != nil {
		return p, err
	}
	for _, u := range users {
		if u.Role != site.UserSecond {
			p.Users = append(p.Users, u.Name)
		}
	}
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return p, err
	}
	defer clear(key)
	vars, err := db.Settings(s, s.Config, key)
	if err != nil {
		return p, err
	}
	p.Variables = s.DatabaseVariables(d, vars)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// The size only helps to recognise the database.
	p.Bytes, _ = databaseSize(ctx, d)
	return p, nil
}
