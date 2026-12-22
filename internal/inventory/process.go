// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

// Derive the owner directly from the committed route. A cutover or stop
// changes eligibility in the same transaction, with no second lease to
// expire or renew. A draining process retains its physical slot until gone.
const schedulerVersion = 21
const schedulerView = `CREATE VIEW scheduler_owners AS
 SELECT e.id AS environment_id,x.generation,r.candidate_id AS deployment_id
 FROM environments e JOIN processes x ON x.environment_id=e.id
 JOIN site_policies p ON p.site_id=e.id
 JOIN route_changes r ON r.site_id=e.id AND r.revision=p.active_revision AND r.committed=1
 WHERE e.name='production' AND e.retired=0 AND p.stopped=0
 AND x.role='scheduler' AND x.enabled=1 AND x.draining=0;`
const schedulerSchema = schedulerView + ` PRAGMA user_version=21;`

func (s *Store) SchedulerOwner(item site.Site, p site.Process) (string, error) {
	var owner string
	err := s.db.QueryRow(`SELECT COALESCE((SELECT deployment_id FROM scheduler_owners
 WHERE environment_id=? AND generation=?),'')`, item.ID, p.Generation).Scan(&owner)
	if err == nil && owner != "" && owner != item.Active.ID {
		return "", errors.New("scheduler deployment changed")
	}
	return owner, err
}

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
	fields := "role,generation,argv,grace_seconds,enabled,draining"
	order := "role"
	if v >= workerGroupVersion {
		fields += ",group_id,group_name,slot,legacy,container_id,deployment_id,replicas"
		order += ",group_name,slot"
	}
	rows, err := s.db.Query("SELECT "+fields+" FROM processes WHERE environment_id=? ORDER BY "+order, item.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []site.Process
	peers := make(map[string]site.WorkerIdentity)
	for rows.Next() {
		var p site.Process
		var args string
		dest := []any{&p.Role, &p.Generation, &args, &p.GraceSeconds, &p.Enabled, &p.Draining}
		if v >= workerGroupVersion {
			dest = append(dest, &p.GroupID, &p.Group, &p.Slot, &p.Legacy, &p.ContainerID, &p.DeploymentID, &p.Replicas)
		}
		if err = rows.Scan(dest...); err != nil {
			return nil, err
		}
		if v >= workerGroupVersion && p.Role == "worker" {
			if !site.ValidGroup(p.Group) || p.Slot < 1 || uuid.Validate(p.GroupID) != nil || p.Legacy && p.Group != "default" {
				return nil, errors.New("invalid worker group or missing replica")
			}
			// Surplus slots remain bound until their drain completes.
			p.Enabled = p.Enabled && p.Slot <= p.Replicas
			p.Peers = peers
			peers[p.ContainerName(item)] = site.WorkerIdentity{GroupID: p.GroupID, Generation: p.Generation, ContainerID: p.ContainerID, Slot: p.Slot, Legacy: p.Legacy}
		}

		if p.Role == "scheduler" && v < schedulerVersion || !item.CanRunProcesses() || uuid.Validate(p.Generation) != nil || json.Unmarshal([]byte(args), &p.Args) != nil || p.Validate() != nil {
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
	if p.Group != "" || p.Replicas != 0 {
		if v < workerGroupVersion || p.Role != "worker" || p.Group != "" && !site.ValidGroup(p.Group) || p.Replicas < 0 || p.Replicas > site.MaxReplicas {
			return errors.New("invalid or unsupported worker group")
		}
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
	if p.Role == "scheduler" && v < schedulerVersion {
		if _, err = tx.Exec(schedulerSchema); err != nil {
			return err
		}
	}
	data, err := json.Marshal(p.Args)
	if err != nil {
		return err
	}
	if v >= workerGroupVersion {
		if err = insertProcess(tx, item, p, string(data)); err != nil {
			return err
		}
		if err = s.processChange(tx, item.ID); err != nil {
			return err
		}
		return tx.Commit()
	}

	if err = change(tx, `INSERT INTO processes(environment_id,role,generation,argv,grace_seconds,enabled)
 SELECT e.id,?,?,?,?,1 FROM environments e JOIN site_policies p ON p.site_id=e.id
 WHERE e.id=? AND e.name='production' AND e.retired=0 AND p.active_revision=? AND p.stopped=0`, p.Role, uuid.NewString(), string(data), p.GraceSeconds, item.ID, item.Revision); err != nil {
		return err
	}
	return tx.Commit()
}

// SetDrainIntent fences the entire handoff in one commit. If the scheduler
// refused to stop, undo only new, unsignalled worker intents. Unlike a
// completed drain, this must retain their original names and bindings.
func (s *Store) SetDrainIntent(item site.Site, ps []site.Process, begin bool) error {
	grouped, err := s.WorkerGroupsReady()
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, p := range ps {
		if p.Draining || (!begin && p.Role == "scheduler") {
			continue
		}
		switch {
		case !grouped:
			err = change(tx, "UPDATE processes SET draining=? WHERE environment_id=? AND role=? AND generation=?", begin, item.ID, p.Role, p.Generation)
		case p.Role == "scheduler":
			err = change(tx, "UPDATE schedulers SET draining=1 WHERE environment_id=? AND generation=?", item.ID, p.Generation)
		default:
			err = change(tx, `UPDATE worker_replicas SET draining=? WHERE group_id=? AND slot=?
 AND EXISTS(SELECT 1 FROM worker_groups WHERE id=? AND environment_id=? AND generation=?)`, begin, p.GroupID, p.Slot, p.GroupID, item.ID, p.Generation)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SetProcessState(item site.Site, p site.Process, enabled, draining bool) error {
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if v >= workerGroupVersion {
		if err = updateProcess(tx, item, p, enabled, draining); err != nil {
			return err
		}
		if p.Role == "scheduler" && !enabled && draining {
			if err = s.processChange(tx, item.ID); err != nil {
				return err
			}
		}
		return tx.Commit()
	}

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
