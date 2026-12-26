// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// BeginRemoval records that a further database is going away. From here on its
// data can be gone, so only FinishRemoval ends this. It is safe to repeat.
func (s *Store) BeginRemoval(item site.Site, d site.Database) error {
	if d.ID == item.Database.ID {
		return errors.New("the main database stays as long as its site")
	}
	if item.Candidate.Open() {
		return errors.New("resolve the candidate before removing a database")
	}
	if d.State == site.DatabaseRemoving {
		return nil
	}
	if d.State != "complete" || item.Provisioning() {
		return errors.New("finish the database that was started first")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := uuid.NewString()
	if _, err = tx.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?,'database.remove',?,'removing')", id, item.ID); err != nil {
		return err
	}
	if err = change(tx, "UPDATE further_databases SET removal=? WHERE id=? AND site_id=? AND removal IS NULL", id, d.ID, item.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// FinishRemoval forgets a database that no longer exists. The site needs a
// start to lose its variables, so this counts as a change of the settings.
func (s *Store) FinishRemoval(item site.Site, d site.Database) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, "UPDATE jobs SET step='complete',finished_at=CURRENT_TIMESTAMP WHERE step='removing' AND id=(SELECT removal FROM further_databases WHERE id=? AND site_id=?)", d.ID, item.ID); err != nil {
		return err
	}
	if err = change(tx, "UPDATE sites SET config=config+1 WHERE id=? AND config=?", item.ID, item.Config); err != nil {
		return err
	}
	for _, name := range []string{dbScope(item, d, false).Name, dbScope(item, d, true).Name} {
		if _, err = tx.Exec("DELETE FROM secrets WHERE site=? AND name=?", item.ID, name); err != nil {
			return err
		}
	}
	for _, q := range []string{
		"DELETE FROM secrets WHERE name IN (SELECT 'postgres-user/'||database_id||'/'||name FROM database_accounts WHERE database_id=?)",
		"UPDATE jobs SET step='complete' WHERE operation='database.user' AND id IN (SELECT job_id FROM database_accounts WHERE database_id=?)",
		"DELETE FROM database_accounts WHERE database_id=?",
		"DELETE FROM database_names WHERE database_id=?",
		"DELETE FROM further_databases WHERE id=?",
	} {
		if _, err = tx.Exec(q, d.ID); err != nil {
			return err
		}
	}
	for _, migration := range []bool{false, true} {
		if err = forgetNext(tx, item, d, migration); err != nil {
			return err
		}
	}
	return tx.Commit()
}
