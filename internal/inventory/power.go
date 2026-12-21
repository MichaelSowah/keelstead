// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// A power change keeps the deployment and revision. The open job pins the
// affected site until its Docker state and saved route have been reconciled.
type Power struct {
	ID, Domain, Operation string
}

func (s *Store) PendingPower() (Power, error) {
	var p Power
	v, err := s.schemaVersion()
	if err != nil || v < 5 {
		return p, err
	}
	err = s.db.QueryRow(`SELECT j.id,s.domain,j.operation FROM jobs j JOIN sites s ON j.target=s.id
 WHERE j.operation IN ('site.start','site.stop') AND j.finished_at IS NULL LIMIT 1`).Scan(&p.ID, &p.Domain, &p.Operation)
	if errors.Is(err, sql.ErrNoRows) {
		return Power{}, nil
	}
	return p, err
}

func (s *Store) BeginPower(item site.Site, stop bool) (Power, error) {
	p := Power{uuid.NewString(), item.Domain, "site.start"}
	if stop {
		p.Operation = "site.stop"
	}
	v, err := s.schemaVersion()
	if err != nil {
		return Power{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Power{}, err
	}
	defer tx.Rollback()
	if v == 4 {
		if _, err = tx.Exec(powerSchema); err != nil {
			return Power{}, err
		}
	}
	err = change(tx, `INSERT INTO jobs(id,operation,target,step)
 SELECT ?,?,site_id,'switching' FROM site_policies
 WHERE site_id=? AND active_revision=? AND active_revision>0 AND stopped=?
 AND NOT EXISTS (SELECT 1 FROM jobs WHERE operation IN ('site.start','site.stop') AND finished_at IS NULL)`,
		p.ID, p.Operation, item.ID, item.Revision, item.Stopped)
	if err != nil {
		return Power{}, err
	}
	if err = s.linkJob(tx, p.ID); err != nil {
		return Power{}, err
	}
	return p, s.commitOperation(tx, p.ID)
}

func (s *Store) FinishPower(p Power, item site.Site, success bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	step := "failed"
	if success {
		step = "complete"
		if err = change(tx, `UPDATE site_policies SET stopped=? WHERE site_id=? AND active_revision=? AND stopped=?`, p.Operation == "site.stop", item.ID, item.Revision, item.Stopped); err != nil {
			return err
		}
	}
	if err = change(tx, `UPDATE jobs SET step=?,finished_at=CURRENT_TIMESTAMP WHERE id=? AND operation=? AND target=? AND finished_at IS NULL`, step, p.ID, p.Operation, item.ID); err != nil {
		return err
	}
	return tx.Commit()
}

const powerSchema = `ALTER TABLE site_policies ADD COLUMN stopped INTEGER NOT NULL DEFAULT 0 CHECK(stopped IN (0,1));
  PRAGMA user_version=5;`
