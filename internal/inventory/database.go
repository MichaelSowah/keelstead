// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

const databaseSchema = `CREATE TABLE databases(
 id TEXT PRIMARY KEY REFERENCES jobs(id),
 site_id TEXT NOT NULL UNIQUE REFERENCES sites(id),
 name TEXT NOT NULL,
 config INTEGER NOT NULL
) STRICT;
PRAGMA user_version=8;`

func (s *Store) loadDatabase(item *site.Site) error {
	d := &item.Database
	err := s.db.QueryRow(`SELECT d.id,d.name,j.step,d.config FROM databases d JOIN jobs j ON j.id=d.id WHERE d.site_id=?`, item.ID).Scan(&d.ID, &d.Name, &d.State, &d.Config)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return d.Validate()
}
func dbScope(item site.Site, d site.Database, migration bool) vault.Scope {
	return vault.Scope{Site: item.ID, Environment: item.EnvironmentName, Name: "postgres/" + d.Role(migration)}
}
func (s *Store) Password(key []byte, item site.Site, migration bool) (string, error) {
	sc := dbScope(item, item.Database, migration)
	p, err := s.environmentSecret(key, sc)
	if err != nil {
		return "", errors.New("cannot read database credential")
	}
	return string(p), nil
}

func (s *Store) PlanDatabase(item site.Site, name string, key []byte) (site.Database, error) {
	d := site.Database{ID: uuid.NewString(), Name: name, Config: item.Config + 1, State: "provisioning"}
	if err := d.Validate(); err != nil {
		return site.Database{}, err
	}
	if item.Database.ID != "" {
		if item.Database.Name != name {
			return site.Database{}, errors.New("site already has a managed database")
		}
		return item.Database, nil
	}
	if item.Candidate.Open() {
		return site.Database{}, errors.New("resolve the candidate before provisioning")
	}
	vars, err := s.Settings(item, item.Config, nil)
	if err != nil {
		return site.Database{}, err
	}
	for k := range vars {
		if site.Reserved(k) {
			return site.Database{}, errors.New("remove conflicting database settings first")
		}
	}
	if err = s.Upgrade(); err != nil {
		return site.Database{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return site.Database{}, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?,'database.create',?,'provisioning')", d.ID, item.ID); err != nil {
		return site.Database{}, err
	}
	if err = s.linkJob(tx, d.ID); err != nil {
		return site.Database{}, err
	}
	if _, err = tx.Exec("INSERT INTO databases(id,site_id,name,config) VALUES(?,?,?,?)", d.ID, item.ID, name, d.Config); err != nil {
		return site.Database{}, err
	}
	for _, migration := range []bool{false, true} {
		raw := make([]byte, 32)
		rand.Read(raw)
		sc := dbScope(item, d, migration)
		sealed, e := seal(tx, key, sc, []byte(hex.EncodeToString(raw)))
		if e != nil {
			return site.Database{}, e
		}
		if e = put(tx, sc, sealed); e != nil {
			return site.Database{}, e
		}
	}
	return d, tx.Commit()
}

func (s *Store) FinishDatabase(item site.Site) error {
	return s.finishDatabase(item, false)
}

func (s *Store) FinishProvisioning(item site.Site) error {
	if s.request == "" {
		return errors.New("missing database request")
	}
	return s.finishDatabase(item, true)
}

func (s *Store) finishDatabase(item site.Site, queued bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, "UPDATE sites SET config=? WHERE id=? AND config=?", item.Database.Config, item.ID, item.Database.Config-1); err != nil {
		return err
	}
	if err = change(tx, "UPDATE jobs SET step='complete',finished_at=CURRENT_TIMESTAMP WHERE id=? AND step='provisioning'", item.Database.ID); err != nil {
		return err
	}
	if queued {
		if err = change(tx, "UPDATE request_journal SET state='succeeded',result='complete',finished_at=CURRENT_TIMESTAMP WHERE id=? AND target=? AND state='started' AND operation='database-create'", s.request, item.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
