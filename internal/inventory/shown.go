// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// ShownWorkers lists the generations whose command the screens may show. A
// command that was saved in the terminal may hold something private, so it
// stays hidden until somebody saves it on the screen. An older inventory shows
// none.
func (s *Store) ShownWorkers(item site.Site) (map[string]bool, error) {
	out := map[string]bool{}
	if ready, err := s.CommandsReady(); err != nil || !ready {
		return out, err
	}
	rows, err := s.db.Query("SELECT generation FROM shown_commands WHERE environment_id=?", item.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var generation string
		if err = rows.Scan(&generation); err != nil {
			return nil, err
		}
		out[generation] = true
	}
	return out, rows.Err()
}

// ShowWorker lets the screens show the command of a group.
func (s *Store) ShowWorker(item site.Site, group string) error {
	if ready, err := s.CommandsReady(); err != nil || !ready {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = showWorker(tx, item, group); err != nil {
		return err
	}
	if err = s.processChange(tx, item.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func showWorker(tx *sql.Tx, item site.Site, group string) error {
	if _, err := tx.Exec("DELETE FROM shown_commands WHERE environment_id=?1 AND generation NOT IN (SELECT generation FROM worker_groups WHERE environment_id=?1)", item.ID); err != nil {
		return err
	}
	_, err := tx.Exec("INSERT INTO shown_commands(generation,environment_id) SELECT generation,environment_id FROM worker_groups WHERE environment_id=? AND name=? ON CONFLICT DO NOTHING", item.ID, group)
	return err
}

// ReplaceWorker gives a group another command, grace period and size in one
// step. Every old worker has drained before, so none is ever taken for a new
// one. Until this commit a repair starts the old command again, and after it
// the new one.
func (s *Store) ReplaceWorker(item site.Site, old, p site.Process) error {
	argv, err := json.Marshal(p.Args)
	if err != nil {
		return err
	}
	if err = p.Validate(); err != nil {
		return err
	}
	ready, err := s.CommandsReady()
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, `UPDATE worker_groups SET argv=?,grace_seconds=?,replicas=?,generation=?
 WHERE id=? AND environment_id=? AND generation=? AND enabled=1
 AND NOT EXISTS(SELECT 1 FROM worker_replicas WHERE group_id=worker_groups.id AND (draining=1 OR container_id IS NOT NULL))`,
		string(argv), p.GraceSeconds, p.Replicas, uuid.NewString(), old.GroupID, item.ID, old.Generation); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM worker_replicas WHERE group_id=? AND slot>?", old.GroupID, p.Replicas); err != nil {
		return err
	}
	if err = addSlots(tx, old.GroupID, old.Replicas+1, p.Replicas); err != nil {
		return err
	}
	if ready {
		if err = showWorker(tx, item, old.Group); err != nil {
			return err
		}
	}
	if err = s.processChange(tx, item.ID); err != nil {
		return err
	}
	return tx.Commit()
}
