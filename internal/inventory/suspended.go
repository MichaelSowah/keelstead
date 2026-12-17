// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

// Suspended definitions have no slots. Enabled records retain the source
// intent, never permission to start on a recovery host.
type SuspendedProcess struct {
	site.Process
	Active bool
}

const savedDefinitions = `SELECT role,generation,argv,grace_seconds,enabled,
 COALESCE(group_id,''),COALESCE(group_name,''),COALESCE(replicas,0),
 CASE WHEN role='worker' THEN EXISTS(SELECT 1 FROM worker_groups g
 WHERE g.environment_id=x.environment_id AND g.name=x.group_name)
 ELSE EXISTS(SELECT 1 FROM schedulers s WHERE s.environment_id=x.environment_id) END
 FROM suspended_processes x WHERE environment_id=?`

func savedProcess(row interface{ Scan(...any) error }) (SuspendedProcess, error) {
	var p SuspendedProcess
	var argv string
	if err := row.Scan(&p.Role, &p.Generation, &argv, &p.GraceSeconds, &p.Enabled, &p.GroupID, &p.Group, &p.Replicas, &p.Active); err != nil {
		return p, err
	}
	if uuid.Validate(p.Generation) != nil || json.Unmarshal([]byte(argv), &p.Args) != nil || p.Validate() != nil {
		return p, errors.New("invalid suspended process")
	}
	if p.Role == "worker" && (!site.ValidGroup(p.Group) || uuid.Validate(p.GroupID) != nil || p.Replicas < 1 || p.Replicas > site.MaxReplicas) {
		return p, errors.New("invalid suspended worker group")
	}
	return p, nil
}

func (s *Store) SuspendedProcesses(ctx context.Context, item site.Site) ([]SuspendedProcess, error) {
	rows, err := s.db.QueryContext(ctx, savedDefinitions+" ORDER BY role,group_name,enabled DESC,generation", item.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var saved []SuspendedProcess
	for rows.Next() {
		p, e := savedProcess(rows)
		if e != nil {
			return nil, e
		}
		saved = append(saved, p)
	}
	return saved, rows.Err()
}

// ResumeWorker stages the fresh identity and consumes exactly one reviewed
// definition. Admission runs before commit and must not re-enter this store.
// A crash after commit leaves ordinary missing slots for reconciliation.
func (s *Store) ResumeWorker(ctx context.Context, item site.Site, group string, admit func(int) error) error {
	if !site.ValidGroup(group) || !item.CanRunProcesses() || item.Mode != "public" || item.Stopped || admit == nil {
		return errors.New("worker resume requires a running production site after public cutover")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var active bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM worker_groups WHERE environment_id=? AND name=?)", item.ID, group).Scan(&active); err != nil {
		return err
	}
	if active {
		return errors.New("worker group already active, inspect --status or run site reconcile")
	}
	p, err := savedProcess(tx.QueryRow(savedDefinitions+" AND role='worker' AND group_name=? AND enabled=1", item.ID, group))
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("no resumable worker group with that name, inspect --suspended")
	}
	if err != nil {
		return err
	}
	// change requires exactly one row. Reject ambiguous histories instead
	// of choosing an arbitrary command, even on a damaged inventory.
	if err = change(tx, `DELETE FROM suspended_processes WHERE environment_id=? AND role='worker'
 AND group_name=? AND enabled=1 AND NOT EXISTS(SELECT 1 FROM restored_sites WHERE site_id=?)`, item.ID, group, item.ID); err != nil {
		return err
	}
	argv, err := json.Marshal(p.Args)
	if err != nil {
		return err
	}
	if err = insertProcess(tx, item, p.Process, string(argv)); err != nil {
		return err
	}
	if err = admit(p.Replicas); err != nil {
		return err
	}
	return tx.Commit()
}
