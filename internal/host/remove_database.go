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
	// Continuing means that an earlier removal stopped.
	Continuing bool
	// Backup is the verified backup, made while nobody could use the database.
	Backup string
}

var errRemovalChanged = errors.New("the site or its database changed; start the removal again")

// RemoveDatabase deletes a further database of a site for good. It asks first.
// Then it closes the database, saves the site, and only then deletes anything.
// So the backup holds every row the database ever accepted.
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
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		now, err := m.removalPlan(ctx, db, s, name)
		if err != nil {
			return err
		}
		if now.Database.ID != p.Database.ID || now.Continuing != p.Continuing {
			return errRemovalChanged
		}
		d := now.Database
		if err = db.BeginRemoval(s, d); err != nil {
			return err
		}
		if p.Backup, err = m.removalBackup(ctx, db, s, d, version); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		defer cancel()
		if err = m.tools.on(d.Engine).Remove(ctx, d); err == nil {
			err = db.FinishRemoval(s, d)
		}
		if err != nil {
			return errors.Join(site.ErrRemoving, err)
		}
		return nil
	})
	return p, err
}

// removalBackup closes the database and returns a verified backup that was
// made while it was closed. One that an earlier attempt recorded counts only
// if it still passes and nobody was let in since. When there is no backup in
// the end, the database is open again and the removal never began.
func (m SiteManager) removalBackup(ctx context.Context, db *inventory.Store, s site.Site, d site.Database, version string) (string, error) {
	saved, digest, err := db.RemovalBackup(s, d)
	if err != nil {
		return "", err
	}
	pg := m.tools.on(d.Engine)
	was, err := pg.Close(ctx, d)
	// An earlier attempt can have closed it, also when this one cannot tell.
	closed := was.Exists || err != nil && d.State == site.DatabaseRemoving
	if err == nil {
		if saved != "" {
			if !was.Exists {
				return saved, nil
			}
			if r, e := m.VerifyBackup(saved); e == nil && r.SHA256 == digest && !was.Open {
				return saved, nil
			}
		} else if !was.Exists {
			err = errors.New("the database server has no such database")
		}
		var r Receipt
		if err == nil {
			r, err = m.closedBackup(ctx, db, s, d, version)
		}
		if err == nil {
			err = db.RecordRemovalBackup(s, d, r.ID, r.SHA256)
		}
		if err == nil {
			return r.ID, nil
		}
	}
	if saved != "" {
		// Its users can be gone already, so it stays closed.
		return "", errors.Join(site.ErrRemoving, fmt.Errorf("the backup before the removal no longer counts, and a new one failed: %w", err))
	}
	// Also after an interruption.
	again, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	var undo error
	if closed {
		undo = pg.Reopen(again, d, was)
	}
	if undo == nil {
		undo = db.CancelRemoval(s, d)
	}
	if undo != nil {
		return "", errors.Join(site.ErrRemoving, err, undo)
	}
	return "", fmt.Errorf("nothing was removed, because the backup before it failed: %w", err)
}

func (m SiteManager) closedBackup(ctx context.Context, db *inventory.Store, s site.Site, d site.Database, version string) (Receipt, error) {
	h, err := db.Server()
	if err != nil {
		return Receipt{}, err
	}
	r, err := m.track("manual", s.Domain, func() (Receipt, error) { return m.captureLocked(ctx, db, h, s.Domain, version, d.ID) })
	if err != nil {
		return r, err
	}
	return m.VerifyBackup(r.ID)
}

func (m SiteManager) removalPlan(ctx context.Context, db *inventory.Store, s site.Site, name string) (p DatabaseRemoval, err error) {
	if s.Direct() {
		return p, errContainerOnly
	}
	p.Domain = s.Domain
	if err = m.checkSaved(db, s.ID); err != nil {
		return p, err // The backup before the removal could not be restored.
	}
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
