// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// BeginRemoval records that a further database is going away. Nothing is lost
// yet: CancelRemoval still ends this. It is safe to repeat.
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

// A removal has step 'removing' until its backup is recorded, and then
// 'removing/<backup>/<digest>'.
const removalOf = "id=(SELECT removal FROM further_databases WHERE id=? AND site_id=?)"

// RemovalBackup is the recorded backup of a removal with its digest, if any.
func (s *Store) RemovalBackup(item site.Site, d site.Database) (id, digest string, err error) {
	var step string
	if err = s.db.QueryRow("SELECT step FROM jobs WHERE operation='database.remove' AND finished_at IS NULL AND "+removalOf, d.ID, item.ID).Scan(&step); err != nil {
		return "", "", err
	}
	rest, _ := strings.CutPrefix(step, "removing/")
	id, digest, _ = strings.Cut(rest, "/")
	if uuid.Validate(id) != nil || digest == "" {
		return "", "", nil
	}
	return id, digest, nil
}

// RecordRemovalBackup allows the data to go. The backup was made and checked
// while nobody could write to the database.
func (s *Store) RecordRemovalBackup(item site.Site, d site.Database, id, digest string) error {
	if uuid.Validate(id) != nil || digest == "" {
		return errors.New("expected a backup with its digest")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, "UPDATE jobs SET step=? WHERE operation='database.remove' AND finished_at IS NULL AND "+removalOf, "removing/"+id+"/"+digest, d.ID, item.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// CancelRemoval ends a removal that has not touched anything. With a recorded
// backup it refuses, because then the data can be gone.
func (s *Store) CancelRemoval(item site.Site, d site.Database) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, "UPDATE jobs SET step='cancelled',finished_at=CURRENT_TIMESTAMP WHERE step='removing' AND "+removalOf, d.ID, item.ID); err != nil {
		return err
	}
	if err = change(tx, "UPDATE further_databases SET removal=NULL WHERE id=? AND site_id=?", d.ID, item.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// RemovalBackupReady is BackupReady for the backup inside a removal, whose own
// journal entry is open.
func (s *Store) RemovalBackupReady(item site.Site, d site.Database) error {
	return s.backupReady(item.ID, "SELECT removal FROM further_databases WHERE id=? AND site_id=?", d.ID, item.ID)
}

// FinishRemoval forgets a database that no longer exists. The site needs a
// start to lose its variables, so this counts as a change of the settings.
func (s *Store) FinishRemoval(item site.Site, d site.Database) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, "UPDATE jobs SET step='complete',finished_at=CURRENT_TIMESTAMP WHERE step LIKE 'removing/%' AND "+removalOf, d.ID, item.ID); err != nil {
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
