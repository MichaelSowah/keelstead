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
	if err = s.loadNamed(item); err != nil {
		return err
	}
	for _, d := range item.Databases() {
		if err = d.Validate(); err != nil {
			return err
		}
	}
	d.Tables = item.WordPress.Mode != ""
	item.Database.Owns = item.OwnImage.Clients
	for i := range item.Further {
		item.Further[i].Owns = item.OwnImage.Clients
	}
	return nil
}
func dbScope(item site.Site, d site.Database, migration bool) vault.Scope {
	return vault.Scope{Site: item.ID, Environment: item.EnvironmentName, Name: "postgres/" + d.Role(migration)}
}

// Password reads the password of the site's first database.
func (s *Store) Password(key []byte, item site.Site, migration bool) (string, error) {
	return s.DatabasePassword(key, item, item.Database, migration)
}

func (s *Store) DatabasePassword(key []byte, item site.Site, d site.Database, migration bool) (string, error) {
	sc := dbScope(item, d, migration)
	p, err := s.environmentSecret(key, sc)
	if err != nil {
		return "", errors.New("cannot read database credential")
	}
	return string(p), nil
}

// PlanDatabase reserves the first database under names made from its ID. A
// staging copy and a restore next to the original always use it.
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
	return s.reserveDatabase(item, d, key)
}

// PlanCopy reserves the next database of a staging copy or of a restore next to
// the original, also under names made from its ID. The copy is on the same
// database server as the original. It is safe to repeat.
func (s *Store) PlanCopy(item site.Site, original site.Database, key []byte) (site.Database, error) {
	name := original.Name
	if item.Database.ID == "" && !original.MySQL() {
		return s.PlanDatabase(item, name, key)
	}
	for _, d := range item.Databases() {
		if d.Name == name {
			return d, nil
		}
	}
	if named, err := s.ChosenNames(); err != nil || !named {
		return site.Database{}, errors.Join(err, site.DatabasesUpgrade)
	}
	d := site.Database{ID: uuid.NewString(), Name: name, Config: item.Config + 1, State: "provisioning"}
	if original.MySQL() {
		d = d.OnMySQL()
	}
	if err := d.Validate(); err != nil {
		return site.Database{}, err
	}
	return s.reserveDatabase(item, d, key)
}

// reserveDatabase is journaled before anything touches the database server,
// so a retry uses the same names and passwords.
func (s *Store) reserveDatabase(item site.Site, d site.Database, key []byte) (site.Database, error) {
	if item.Candidate.Open() {
		return site.Database{}, errors.New("resolve the candidate before provisioning")
	}
	if item.Provisioning() {
		return site.Database{}, errors.New("finish the database that was started first")
	}
	vars, err := s.Settings(item, item.Config, nil)
	if err != nil {
		return site.Database{}, err
	}
	for k := range vars {
		if site.Reserved(k) && !d.MySQL() && !item.Database.MySQL() {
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
	if d.Real != "" {
		if err = nameFree(tx, d); err != nil {
			return site.Database{}, err
		}
	}
	if _, err = tx.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?,'database.create',?,'provisioning')", d.ID, item.ID); err != nil {
		return site.Database{}, err
	}
	if err = s.linkJob(tx, d.ID); err != nil {
		return site.Database{}, err
	}
	table := "databases"
	if item.Database.ID != "" {
		table = "further_databases"
	}
	if _, err = tx.Exec("INSERT INTO "+table+"(id,site_id,name,config) VALUES(?,?,?,?)", d.ID, item.ID, d.Name, d.Config); err != nil {
		return site.Database{}, err
	}
	if d.Real != "" {
		if err = saveNames(tx, item, d); err != nil {
			return site.Database{}, err
		}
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
	d.Tables = table == "databases" && item.WordPress.Mode != ""
	d.Owns = item.OwnImage.Clients
	return d, tx.Commit()
}

func (s *Store) FinishDatabase(item site.Site) error {
	return s.finishDatabase(item, item.Database, false)
}

// FinishReserved completes any database of a site.
func (s *Store) FinishReserved(item site.Site, d site.Database) error {
	return s.finishDatabase(item, d, false)
}

func (s *Store) FinishProvisioning(item site.Site, d site.Database) error {
	if s.request == "" {
		return errors.New("missing database request")
	}
	return s.finishDatabase(item, d, true)
}

func (s *Store) finishDatabase(item site.Site, d site.Database, queued bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, "UPDATE sites SET config=? WHERE id=? AND config=?", d.Config, item.ID, d.Config-1); err != nil {
		return err
	}
	if err = change(tx, "UPDATE jobs SET step='complete',finished_at=CURRENT_TIMESTAMP WHERE id=? AND step='provisioning'", d.ID); err != nil {
		return err
	}
	if queued {
		if err = change(tx, "UPDATE request_journal SET state='succeeded',result='complete',finished_at=CURRENT_TIMESTAMP WHERE id=? AND target=? AND state='started' AND operation='database-create'", s.request, item.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
