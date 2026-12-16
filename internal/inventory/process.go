// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

const processVersion = 20
const processSchema = `CREATE TABLE processes(
 environment_id TEXT NOT NULL REFERENCES environments(id),
 role TEXT NOT NULL,
 generation TEXT NOT NULL UNIQUE,
 argv TEXT NOT NULL,
 grace_seconds INTEGER NOT NULL CHECK(grace_seconds BETWEEN 1 AND 60),
 enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
 draining INTEGER NOT NULL DEFAULT 0 CHECK(draining IN (0,1)),
 PRIMARY KEY(environment_id,role)
) STRICT;
PRAGMA user_version=20;`

func (s *Store) Processes(item site.Site) ([]site.Process, error) {
	v, err := s.schemaVersion()
	if err != nil || v < processVersion {
		return nil, err
	}
	rows, err := s.db.Query("SELECT role,generation,argv,grace_seconds,enabled,draining FROM processes WHERE environment_id=? ORDER BY role", item.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []site.Process
	for rows.Next() {
		var p site.Process
		var args string
		if err = rows.Scan(&p.Role, &p.Generation, &args, &p.GraceSeconds, &p.Enabled, &p.Draining); err != nil {
			return nil, err
		}
		if !item.CanRunProcesses() || uuid.Validate(p.Generation) != nil || json.Unmarshal([]byte(args), &p.Args) != nil || p.Validate() != nil {
			return nil, errors.New("invalid production process record")
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// Save intent before Docker work. Never overwrite a command until its
// previous container has drained and its record has been removed.
func (s *Store) EnableProcess(item site.Site, p site.Process) error {
	if !item.CanRunProcesses() || item.Stopped || p.Validate() != nil {
		return errors.New("expected an active production container and valid command")
	}
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = upgrade(tx, v); err != nil {
		return err
	}
	for _, step := range []struct {
		version int
		schema  string
	}{{cloneVersion, cloneSchema}, {stagingVersion, stagingSchema}, {promotionVersion, promotionSchema}, {processVersion, processSchema}} {
		if v < step.version {
			if _, err = tx.Exec(step.schema); err != nil {
				return err
			}
		}
	}
	data, err := json.Marshal(p.Args)
	if err != nil {
		return err
	}
	if err = change(tx, `INSERT INTO processes(environment_id,role,generation,argv,grace_seconds,enabled)
 SELECT e.id,?,?,?,?,1 FROM environments e JOIN site_policies p ON p.site_id=e.id
 WHERE e.id=? AND e.name='production' AND e.retired=0 AND p.active_revision=? AND p.stopped=0`, p.Role, uuid.NewString(), string(data), p.GraceSeconds, item.ID, item.Revision); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SetProcessState(item site.Site, p site.Process, enabled, draining bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := `UPDATE processes SET enabled=?,draining=? WHERE environment_id=? AND role=? AND generation=?`
	if err = change(tx, q, enabled, draining, item.ID, p.Role, p.Generation); err != nil {
		return err
	}
	if !enabled && !draining {
		if err = change(tx, `DELETE FROM processes WHERE environment_id=? AND role=? AND generation=?`, item.ID, p.Role, p.Generation); err != nil {
			return err
		}
	}
	return tx.Commit()
}
