// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

const workerGroupVersion = 25

// Seed each stable group ID with its original generation UUID. Subsequent
// generations can change independently. A migrated worker keeps its old
// Docker slot until it has drained or is confirmed missing.
const workerGroupSchema = `
DROP VIEW scheduler_owners;
CREATE TABLE worker_groups(
 id TEXT PRIMARY KEY,
 environment_id TEXT NOT NULL REFERENCES environments(id),
 name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 32 AND name NOT GLOB '*[^a-z0-9-]*'
   AND substr(name,1,1)!='-' AND substr(name,-1)!='-'),
 generation TEXT NOT NULL UNIQUE,
 argv TEXT NOT NULL,
 grace_seconds INTEGER NOT NULL CHECK(grace_seconds BETWEEN 1 AND 60),
 enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
 replicas INTEGER NOT NULL CHECK(replicas BETWEEN 1 AND 32),
 UNIQUE(environment_id,name)
) STRICT;
CREATE TABLE worker_replicas(
 group_id TEXT NOT NULL REFERENCES worker_groups(id) ON DELETE CASCADE,
 slot INTEGER NOT NULL CHECK(slot BETWEEN 1 AND 32),
 draining INTEGER NOT NULL CHECK(draining IN (0,1)),
 legacy INTEGER NOT NULL DEFAULT 0 CHECK(legacy IN (0,1) AND (legacy=0 OR slot=1)),
 deployment_id TEXT REFERENCES candidates(job_id),
 container_id TEXT UNIQUE,
 CHECK((container_id IS NULL)=(deployment_id IS NULL)),
 PRIMARY KEY(group_id,slot)
) STRICT;
CREATE TABLE schedulers(
 environment_id TEXT PRIMARY KEY REFERENCES environments(id),
 generation TEXT NOT NULL UNIQUE,
 argv TEXT NOT NULL,
 grace_seconds INTEGER NOT NULL CHECK(grace_seconds BETWEEN 1 AND 60),
 enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
 draining INTEGER NOT NULL CHECK(draining IN (0,1))
) STRICT;
INSERT INTO worker_groups(id,environment_id,name,generation,argv,grace_seconds,enabled,replicas)
 SELECT generation,environment_id,'default',generation,argv,grace_seconds,enabled,1 FROM processes WHERE role='worker';
INSERT INTO worker_replicas(group_id,slot,draining,legacy)
 SELECT generation,1,draining,1 FROM processes WHERE role='worker';
INSERT INTO schedulers(environment_id,generation,argv,grace_seconds,enabled,draining)
 SELECT environment_id,generation,argv,grace_seconds,enabled,draining FROM processes WHERE role='scheduler';
ALTER TABLE suspended_processes ADD COLUMN group_id TEXT;
ALTER TABLE suspended_processes ADD COLUMN group_name TEXT;
ALTER TABLE suspended_processes ADD COLUMN replicas INTEGER;
UPDATE suspended_processes SET group_id=generation,group_name='default',replicas=1 WHERE role='worker';
` + normalizeSuspended + `
DROP TABLE processes;
CREATE VIEW processes AS
 SELECT environment_id,'scheduler' AS role,generation,argv,grace_seconds,enabled,draining,
 '' AS group_id,'' AS group_name,0 AS slot,0 AS legacy,'' AS container_id,'' AS deployment_id,0 AS replicas
 FROM schedulers
 UNION ALL
 SELECT g.environment_id,'worker',g.generation,g.argv,g.grace_seconds,g.enabled,r.draining,
 g.id,g.name,r.slot,r.legacy,coalesce(r.container_id,''),coalesce(r.deployment_id,''),g.replicas
 FROM worker_groups g LEFT JOIN worker_replicas r ON g.id=r.group_id;
` + schedulerView + ` PRAGMA user_version=25;`

func (s *Store) WorkerGroupsReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= workerGroupVersion, err
}

// UpgradeWorkers is explicitly requested under exclusive host admission.
// No Docker operation or request journal entry is needed.
func (s *Store) UpgradeWorkers() error {
	v, err := s.schemaVersion()
	if err != nil || v >= workerGroupVersion {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = upgradeWorkerTables(tx, v); err != nil {
		return err
	}
	return tx.Commit()
}

func upgradeWorkerTables(tx *sql.Tx, v int) error {
	if err := upgradeRequests(tx, v); err != nil {
		return err
	}
	var invalid bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM processes WHERE role NOT IN ('worker','scheduler'))`).Scan(&invalid); err != nil {
		return err
	}
	if invalid {
		return errors.New("unknown production process role")
	}
	_, err := tx.Exec(workerGroupSchema)
	return err
}

// The scheduler has no group, slot or replica count.
func insertProcess(tx *sql.Tx, item site.Site, p site.Process, argv string) error {
	const active = ` FROM environments e JOIN site_policies p ON p.site_id=e.id
 WHERE e.id=? AND e.name='production' AND e.retired=0 AND p.active_revision=? AND p.stopped=0`
	if p.Role == "scheduler" {
		return change(tx, `INSERT INTO schedulers(environment_id,generation,argv,grace_seconds,enabled,draining)
 SELECT e.id,?,?,?,1,0`+active, uuid.NewString(), argv, p.GraceSeconds, item.ID, item.Revision)
	}
	if p.Group == "" {
		p.Group = "default"
	}
	if p.Replicas == 0 {
		p.Replicas = 1
	}
	id := uuid.NewString()
	if err := change(tx, `INSERT INTO worker_groups(id,environment_id,name,generation,argv,grace_seconds,enabled,replicas)
 SELECT ?,e.id,?,?,?,?,1,?`+active, id, p.Group, uuid.NewString(), argv, p.GraceSeconds, p.Replicas, item.ID, item.Revision); err != nil {
		return err
	}
	return addSlots(tx, id, 1, p.Replicas)
}

func addSlots(tx *sql.Tx, id string, first, last int) error {
	for slot := first; slot <= last; slot++ {
		if err := change(tx, "INSERT INTO worker_replicas(group_id,slot,draining) VALUES(?,?,0)", id, slot); err != nil {
			return err
		}
	}
	return nil
}

// ResizeWorker commits every affected slot before signalling Docker.
// Zero disables the group. Its final draining slot owns the group row.
func (s *Store) ResizeWorker(item site.Site, p site.Process, n int) error {
	if p.Role != "worker" || p.GroupID == "" || n < 0 || n > site.MaxReplicas {
		return errors.New("invalid worker target")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if n == 0 {
		err = change(tx, "UPDATE worker_groups SET enabled=0 WHERE id=? AND environment_id=? AND generation=?", p.GroupID, item.ID, p.Generation)
	} else {
		err = change(tx, `UPDATE worker_groups SET replicas=? WHERE id=? AND environment_id=? AND generation=? AND enabled=1 AND replicas=?
 AND (? < replicas OR NOT EXISTS(SELECT 1 FROM worker_replicas WHERE group_id=? AND draining=1))`, n, p.GroupID, item.ID, p.Generation, p.Replicas, n, p.GroupID)
	}
	if err != nil {
		return err
	}
	if n > p.Replicas {
		err = addSlots(tx, p.GroupID, p.Replicas+1, n)
	} else {
		_, err = tx.Exec("UPDATE worker_replicas SET draining=1 WHERE group_id=? AND slot>? AND draining=0", p.GroupID, n)
	}
	if err != nil {
		return err
	}
	if err = s.processChange(tx, item.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// A committed target is evidence of a change, not of Docker convergence.
func (s *Store) processChange(tx *sql.Tx, id string) error {
	if s.request == "" {
		return nil
	}
	_, e := tx.Exec(`INSERT INTO jobs(id,operation,target,step,finished_at,request_id)
 SELECT ?,'site.process',?,'saved',CURRENT_TIMESTAMP,id FROM request_journal
 WHERE id=? AND operation IN ('worker-save','worker-scale','worker-disable','scheduler-disable','worker-enable','scheduler-enable')
 AND NOT EXISTS(SELECT 1 FROM jobs WHERE request_id=?)`, uuid.NewString(), id, s.request, s.request)
	return e
}

func updateProcess(tx *sql.Tx, item site.Site, p site.Process, enabled, draining bool) error {
	if p.Role == "scheduler" {
		if !enabled && !draining {
			return change(tx, "DELETE FROM schedulers WHERE environment_id=? AND generation=?", item.ID, p.Generation)
		}
		return change(tx, "UPDATE schedulers SET enabled=?,draining=? WHERE environment_id=? AND generation=?", enabled, draining, item.ID, p.Generation)
	}
	// Slot retirement must never cascade to other containers. A group
	// disable and a scale-down both keep the pending slots in inventory.
	const owner = ` AND EXISTS(SELECT 1 FROM worker_groups g WHERE g.id=worker_replicas.group_id AND g.environment_id=? AND g.generation=?)`
	args := []any{p.GroupID, p.Slot, item.ID, p.Generation}
	if !enabled && !draining {
		if err := change(tx, `DELETE FROM worker_replicas WHERE group_id=? AND slot=? AND draining=1
 AND EXISTS(SELECT 1 FROM worker_groups g WHERE g.id=worker_replicas.group_id AND (g.enabled=0 OR worker_replicas.slot>g.replicas))`+owner, args...); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM worker_groups WHERE id=? AND enabled=0 AND NOT EXISTS(SELECT 1 FROM worker_replicas WHERE group_id=?)`, p.GroupID, p.GroupID)
		return err
	}
	if draining {
		return change(tx, "UPDATE worker_replicas SET draining=1 WHERE group_id=? AND slot=?"+owner, args...)
	}
	return change(tx, `UPDATE worker_replicas SET draining=0,legacy=0,container_id=NULL,deployment_id=NULL
 WHERE group_id=? AND slot=?`+owner, args...)
}

// Remember only an inspected running container. Physical observations
// never supply the desired deployment or survive host recovery.
func (s *Store) BindWorker(item site.Site, p site.Process, id string) error {
	if id == "" || p.Role != "worker" || p.GroupID == "" {
		return errors.New("invalid worker observation")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, `UPDATE worker_replicas SET container_id=?,deployment_id=?
 WHERE group_id=? AND slot=? AND draining=0 AND container_id IS NULL
 AND EXISTS(SELECT 1 FROM worker_groups WHERE id=? AND environment_id=? AND generation=? AND enabled=1)`,
		id, item.Active.ID, p.GroupID, p.Slot, p.GroupID, item.ID, p.Generation); err != nil {
		return err
	}
	return tx.Commit()
}

// Both records.json and host recovery use desired definitions. Replica
// bindings, legacy names and partial drains belong only to the source host.
const processDefinitions = `SELECT environment_id,'worker' AS role,generation,argv,grace_seconds,enabled,
 id AS group_id,name AS group_name,replicas FROM worker_groups
 UNION ALL SELECT environment_id,'scheduler',generation,argv,grace_seconds,enabled,NULL,NULL,NULL FROM schedulers`

const definitionColumns = "environment_id,role,generation,argv,grace_seconds,enabled,group_id,group_name,replicas"

// Preserve historical generations, but only the last saved definition for
// a name may resume. A later disable must also supersede an older command.
// Normalize inside the same transaction, before VACUUM can renumber rows.
const deduplicateSuspended = `
 DELETE FROM suspended_processes WHERE rowid NOT IN (
   SELECT MAX(rowid) FROM suspended_processes GROUP BY environment_id,role,generation);`

const normalizeSuspended = deduplicateSuspended + `
 UPDATE suspended_processes SET enabled=0 WHERE rowid NOT IN (
   SELECT MAX(rowid) FROM suspended_processes GROUP BY environment_id,role,group_name);`

func suspendProcesses(tx *sql.Tx, v int) error {
	if v < workerGroupVersion {
		// Recovery upgrades pre-22 inventories before calling this function.
		const fields = "environment_id,role,generation,argv,grace_seconds,enabled"
		_, err := tx.Exec("INSERT INTO suspended_processes(" + fields + ",draining) SELECT " + fields + ",0 FROM processes ORDER BY environment_id,role; DELETE FROM processes;" + deduplicateSuspended)
		return err
	}
	_, err := tx.Exec(`INSERT INTO suspended_processes(` + definitionColumns + `,draining)
 SELECT ` + definitionColumns + `,0 FROM (` + processDefinitions + `) ORDER BY environment_id,role,group_name;
 DELETE FROM worker_groups;
 DELETE FROM schedulers;` + normalizeSuspended)
	return err
}
