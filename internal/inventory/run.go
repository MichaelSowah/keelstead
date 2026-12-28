// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

type CommandJob struct {
	ID, Domain, Step string
	// Deploy is a command of a version, which has its own record. See BeginStep.
	Deploy bool
}

func (s *Store) PendingCommand() (CommandJob, error) {
	var p CommandJob
	v, err := s.schemaVersion()
	if err != nil || v < 2 {
		return p, err
	}
	err = s.db.QueryRow(`SELECT j.id,s.domain,j.step,j.operation='site.command' FROM jobs j JOIN sites s ON j.target=s.id WHERE j.operation IN ('site.run','site.migrate','site.command') AND j.finished_at IS NULL LIMIT 1`).Scan(&p.ID, &p.Domain, &p.Step, &p.Deploy)
	if errors.Is(err, sql.ErrNoRows) {
		return CommandJob{}, nil
	}
	return p, err
}

func (s *Store) BeginCommand(item site.Site, migrate bool) (string, error) {
	op := "site.run"
	if migrate {
		op = "site.migrate"
	}
	id := uuid.NewString()
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if err = change(tx, `INSERT INTO jobs(id,operation,target,step) VALUES(?,?,?,'running')`, id, op, item.ID); err != nil {
		return "", err
	}
	if err = s.linkJob(tx, id); err != nil {
		return "", err
	}
	return id, s.commitOperation(tx, id)
}

func (s *Store) FinishCommand(id string, code int) error {
	step := "uncertain"
	if code >= 0 {
		step = fmt.Sprintf("exit-%d", code)
	}
	res, err := s.db.Exec(`UPDATE jobs SET step=?,finished_at=CURRENT_TIMESTAMP WHERE id=? AND operation IN ('site.run','site.migrate') AND finished_at IS NULL`, step, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("one-off journal changed")
	}
	return nil
}

// Keep a durable exit status if cleanup is interrupted after container removal.
func (s *Store) RecordExit(id string, code int) error {
	if code < 0 || code > 255 {
		return errors.New("invalid exit status")
	}
	res, err := s.db.Exec("UPDATE jobs SET step=? WHERE id=? AND operation IN ('site.run','site.migrate') AND finished_at IS NULL AND step IN ('running',?)", fmt.Sprintf("exit-%d", code), id, fmt.Sprintf("exit-%d", code))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("one-off exit changed")
	}
	return nil
}

// OpenCommands holds the IDs of all jobs, command steps and commands that create
// files that are not finished. The container of a command has the ID of one of them.
func (s *Store) OpenCommands() (map[string]bool, error) {
	v, err := s.schemaVersion()
	if err != nil {
		return nil, err
	}
	query := "SELECT id FROM jobs WHERE finished_at IS NULL"
	if v >= RoutingSchemaVersion {
		query += " UNION SELECT job_id FROM command_steps WHERE state='started'"
	}
	if v >= FilesSchemaVersion {
		query += " UNION SELECT r.id FROM file_command_runs r JOIN jobs j ON j.id=r.job_id WHERE r.state='started' AND j.finished_at IS NULL"
	}
	rows, err := s.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	open := map[string]bool{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		open[id] = true
	}
	return open, rows.Err()
}
