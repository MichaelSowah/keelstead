// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

const settingsSchema = `ALTER TABLE sites ADD COLUMN config INTEGER NOT NULL DEFAULT 0;
ALTER TABLE candidates ADD COLUMN config INTEGER NOT NULL DEFAULT 0;
CREATE TABLE settings (
 site_id TEXT NOT NULL REFERENCES sites(id), revision INTEGER NOT NULL,
 name TEXT NOT NULL, secret INTEGER NOT NULL, removed INTEGER NOT NULL,
 PRIMARY KEY(site_id,name,revision)
) STRICT;
PRAGMA user_version=7;`

func (s *Store) Upgrade() error {
	v, err := s.schemaVersion()
	if err != nil || v >= deploymentVersion {
		return err
	}
	if v < 2 {
		return errors.New("site required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = upgrade(tx, v); err != nil {
		return err
	}
	return tx.Commit()
}

func scope(item site.Site, name string, revision int64) vault.Scope {
	return vault.Scope{Site: item.ID, Environment: item.EnvironmentName, Name: "env/" + strconv.FormatInt(revision, 10) + "/" + name}
}

// Metadata reads never decrypt a value. Each revision only stores changes.
func (s *Store) Settings(item site.Site, rev int64, key []byte) (map[string]site.Setting, error) {
	values := map[string]site.Setting{}
	if rev == 0 {
		return values, nil
	}
	rows, err := s.db.Query(`SELECT name,secret,revision,removed FROM settings
 JOIN (SELECT site_id,name,max(revision) AS revision FROM settings
 WHERE site_id=? AND revision<=? GROUP BY site_id,name) USING(site_id,name,revision)`, item.ID, rev)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := map[string]int64{}
	for rows.Next() {
		var name string
		var version int64
		var secret, removed bool
		if err = rows.Scan(&name, &secret, &version, &removed); err != nil {
			return nil, err
		}
		if !removed {
			values[name] = site.Setting{Secret: secret}
			versions[name] = version
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if key != nil {
		for name, v := range values {
			data, err := s.environmentSecret(key, scope(item, name, versions[name]))
			if err != nil {
				return nil, errors.New("cannot decrypt application settings")
			}
			v.Value = string(data)
			values[name] = v
		}
	}
	return values, nil
}

func (s *Store) ChangeSettings(item site.Site, key []byte, batch map[string]site.Setting) (int64, error) {
	return s.changeSettings(item, key, batch, nil)
}

func (s *Store) changeSettings(item site.Site, key []byte, batch map[string]site.Setting, with func(*sql.Tx) error) (int64, error) {
	if item.Candidate.Open() {
		return 0, errors.New("resolve the private candidate before changing settings")
	}
	if err := site.ValidateChanges(batch); err != nil {
		return 0, err
	}
	if err := item.CheckIntegrations(batch); err != nil {
		return 0, err
	}
	if item.Type == "php" && item.Active.Folder != "" {
		for name, v := range batch {
			if !v.Unset && site.ServerVariable(name) {
				return 0, site.FolderSetting
			}
		}
	}
	existing, err := s.Settings(item, item.Config, key)
	if err != nil {
		return 0, err
	}
	for k, v := range batch {
		prior, found := existing[k]
		if v.Unset {
			if !found {
				return 0, errors.New("setting does not exist")
			}
			delete(existing, k)
		} else {
			if prior.Secret && !v.Secret {
				return 0, errors.New("use --secret to replace a secret")
			}
			existing[k] = v
		}
	}
	if len(existing) > 0 {
		if err = site.ValidateChanges(existing); err != nil {
			return 0, err
		}
	}
	if err = s.Upgrade(); err != nil {
		return 0, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rev := item.Config + 1
	if err = change(tx, "UPDATE sites SET config=? WHERE id=? AND config=?", rev, item.ID, item.Config); err != nil {
		return 0, err
	}
	for name, v := range batch {
		if !v.Unset {
			sc := scope(item, name, rev)
			record, e := seal(tx, key, sc, []byte(v.Value))
			if e != nil {
				return 0, e
			}
			if e = put(tx, sc, record); e != nil {
				return 0, e
			}
		}
		if _, err = tx.Exec("INSERT INTO settings(site_id,revision,name,secret,removed) VALUES(?,?,?,?,?)", item.ID, rev, name, v.Secret, v.Unset); err != nil {
			return 0, err
		}
	}
	job := uuid.NewString()
	if _, err = tx.Exec("INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.env',?,?,CURRENT_TIMESTAMP)", job, item.ID, fmt.Sprintf("revision-%d", rev)); err != nil {
		return 0, err
	}
	if err = s.linkJob(tx, job); err != nil {
		return 0, err
	}
	if with != nil {
		if err = with(tx); err != nil {
			return 0, err
		}
	}
	return rev, tx.Commit()
}
