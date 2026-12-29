// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
)

// Record helpers are transaction-scoped. Progress and audit commit together.
type purgeRecord struct {
	id, server, lineage, environment, archive string
	waived                                    bool
}
type resourceRecord struct{ kind, digest string }

// purgeTable is where the steps of a kind are recorded.
func purgeTable(kind string) string {
	if kind == "trash" || kind == "sftp_user" {
		return "purge_extras"
	}
	return "purge_resources"
}

// purgeTables have the steps of a removal. purgeSteps reads them as one.
func purgeTables(version int) []string {
	if version < ProtectionSchemaVersion {
		return []string{"purge_resources"}
	}
	return []string{"purge_resources", "purge_extras"}
}

func purgeSteps(version int) string {
	return "(SELECT * FROM " + strings.Join(purgeTables(version), " UNION ALL SELECT * FROM ") + ")"
}

func dropPurgeSteps(tx *sql.Tx, version int, id string) error {
	for _, table := range purgeTables(version) {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE operation_id=?", id); err != nil {
			return err
		}
	}
	return nil
}

func recordHost(tx *sql.Tx) (r purgeRecord, err error) {
	err = tx.QueryRow(`SELECT id,(SELECT id FROM jobs WHERE operation IN ('init','host.restore') ORDER BY rowid DESC LIMIT 1)
 FROM server WHERE singleton=1`).Scan(&r.server, &r.lineage)
	if err == nil && (!canonicalID(r.server) || !canonicalID(r.lineage)) {
		err = errors.New("invalid inventory identity")
	}
	return
}

func (r purgeRecord) event(tx *sql.Tx, phase, reason string, ordinal *int) error {
	return change(tx, `INSERT INTO purge_audit(at_utc,actor_uid,server_id,inventory_id,operation_id,environment_id,phase,ordinal,archive_id,waived,reason)
 VALUES(?,?,?,?,?,nullif(?,''),?,?,nullif(?,''),?,?)`, time.Now().UTC().Format(time.RFC3339Nano), os.Geteuid(), r.server, r.lineage, r.id, r.environment, phase, ordinal, r.archive, r.waived, reason)
}

func recordUpgrade(tx *sql.Tx, target int, archive string) error {
	r, err := recordHost(tx)
	if err != nil {
		return err
	}
	r.id, r.archive = uuid.NewString(), archive
	// The released audit table fixes its list of reasons. The event order
	// and archive identify the later upgrade.
	reason := "schema27"
	if target > PurgeSchemaVersion {
		reason = "recorded"
	}
	return r.event(tx, "upgrade", reason, nil)
}

func recordIntent(tx *sql.Tx, id, environment, retirement, plan, archive string, waived bool, resources []resourceRecord) (purgeRecord, error) {
	r, err := recordHost(tx)
	if err != nil {
		return r, err
	}
	if !canonicalID(id) || !canonicalID(environment) || !canonicalID(retirement) || !sha.MatchString(plan) || len(resources) == 0 ||
		waived && archive != "" || !waived && !canonicalID(archive) {
		return r, errors.New("invalid intent metadata")
	}
	r.id, r.environment, r.archive, r.waived = id, environment, archive, waived
	err = change(tx, `INSERT INTO purge_intents
 SELECT ?,?,?,?,?,?,nullif(?,''),? WHERE EXISTS(
 SELECT 1 FROM archived_sites a JOIN sites s ON s.id=a.site_id JOIN environments e ON e.id=s.id
 WHERE a.site_id=? AND a.job_id=? AND s.domain='@'||s.id AND e.retired=1)
 AND NOT EXISTS(SELECT 1 FROM purge_audit WHERE operation_id=?)
 AND NOT EXISTS(SELECT 1 FROM purge_completions WHERE environment_id=? OR operation_id=?)
 AND (? OR EXISTS(SELECT 1 FROM purge_coverage WHERE archive_id=? AND server_id=? AND inventory_id=? AND environment_id=? AND retirement_job=?))`,
		id, r.server, r.lineage, environment, retirement, plan, archive, waived, environment, retirement, id, environment, id, waived, archive, r.server, r.lineage, environment, retirement)
	if err != nil {
		return r, err
	}
	for i, item := range resources {
		if !sha.MatchString(item.digest) {
			return r, errors.New("invalid resource fingerprint")
		}
		if err = change(tx, "INSERT INTO "+purgeTable(item.kind)+" VALUES(?,?,?,?,'planned')", id, i, item.kind, item.digest); err != nil {
			return r, err
		}
	}
	return r, r.event(tx, "intent", "recorded", nil)
}

func (r purgeRecord) progress(tx *sql.Tx, ordinal int, phase string) error {
	prior := "planned"
	if phase == "verified" {
		prior = "started"
	} else if phase != "started" {
		return errors.New("unknown progress phase")
	}
	version, err := purgeVersion(context.Background(), inspect.Queries(tx))
	if err != nil {
		return err
	}
	var moved int64
	for _, table := range purgeTables(version) {
		result, err := tx.Exec(`UPDATE `+table+` SET state=? WHERE operation_id=? AND ordinal=? AND state=?
 AND (?=0 OR EXISTS(SELECT 1 FROM `+purgeSteps(version)+` WHERE operation_id=? AND ordinal=?-1 AND state='verified'))
 AND EXISTS(SELECT 1 FROM purge_intents WHERE id=? AND inventory_id=(SELECT id FROM jobs WHERE operation IN ('init','host.restore') ORDER BY rowid DESC LIMIT 1)
 AND server_id=(SELECT id FROM server) AND environment_id=?)`, phase, r.id, ordinal, prior, ordinal, r.id, ordinal, r.id, r.environment)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		moved += n
	}
	if moved != 1 {
		return errors.New("removal step out of order")
	}
	return r.event(tx, phase, "recorded", &ordinal)
}

// Completion may only be recorded in a transaction where the target is
// already absent. This helper cannot change a site or a resource.
func (r purgeRecord) completion(tx *sql.Tx) error {
	version, err := purgeVersion(context.Background(), inspect.Queries(tx))
	if err != nil {
		return err
	}
	if err := change(tx, `INSERT INTO purge_completions
 SELECT i.id,i.server_id,i.inventory_id,i.environment_id,?,count(*) FROM purge_intents i
 JOIN `+purgeSteps(version)+` x ON x.operation_id=i.id
 WHERE i.id=? AND i.server_id=(SELECT id FROM server) AND i.environment_id=?
 AND i.inventory_id=(SELECT id FROM jobs WHERE operation IN ('init','host.restore') ORDER BY rowid DESC LIMIT 1)
 AND NOT EXISTS(SELECT 1 FROM sites WHERE id=i.environment_id)
 GROUP BY i.id HAVING min(x.state='verified')=1`, time.Now().UTC().Format(time.RFC3339Nano), r.id, r.environment); err != nil {
		return err
	}
	return r.event(tx, "completed", "complete", nil)
}

const outstandingPurge = `SELECT i.id FROM purge_intents i LEFT JOIN purge_completions c ON c.operation_id=i.id
 WHERE c.operation_id IS NULL`

func (s *Store) checkPurgeIdle(id string) error {
	v, err := s.schemaVersion()
	if err != nil || v < PurgeSchemaVersion {
		return err
	}
	var busy bool
	if err = s.db.QueryRow("SELECT EXISTS("+outstandingPurge+" AND (?1='' OR i.environment_id=?1))", id).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return errors.New("unsettled purge records, inspect removal audit")
	}
	return nil
}

// Export only structured, non-secret fields, without opening the agent queue.
type PurgeEvent struct {
	Sequence, ActorUID                                                     int
	UTC, Server, Inventory, Operation, Environment, Phase, Archive, Reason string
	Waived                                                                 bool
	Ordinal                                                                *int
	// Kept names the kept folders of the site, when a removal begins and ends.
	Kept []string `json:",omitempty"`
}

func ExportPurgeAudit(ctx context.Context, path string, w io.Writer) error {
	return inspect.Snapshot(ctx, path, func(q inspect.Reader, v int) error {
		if v < PurgeSchemaVersion {
			return errors.New("purge audit requires schema 27")
		}
		if err := checkPurgeLayout(ctx, q, v); err != nil {
			return err
		}
		kept := map[string][]string{}
		if err := eachText(ctx, q, "SELECT target,step FROM jobs WHERE operation='"+purgedFolderOp+"' ORDER BY target,step", func(id, folder string) { kept[id] = append(kept[id], folder) }); err != nil {
			return err
		}
		rows, err := q.QueryContext(ctx, `SELECT sequence,at_utc,actor_uid,server_id,inventory_id,operation_id,
 coalesce(environment_id,''),phase,ordinal,coalesce(archive_id,''),waived,reason FROM purge_audit ORDER BY sequence`)
		if err != nil {
			return err
		}
		defer rows.Close()
		enc := json.NewEncoder(w)
		for rows.Next() {
			var e PurgeEvent
			if err = rows.Scan(&e.Sequence, &e.UTC, &e.ActorUID, &e.Server, &e.Inventory, &e.Operation, &e.Environment, &e.Phase, &e.Ordinal, &e.Archive, &e.Waived, &e.Reason); err != nil {
				return err
			}
			if e.Phase == "intent" || e.Phase == "completed" {
				e.Kept = kept[e.Environment]
			}
			if err = enc.Encode(e); err != nil {
				return err
			}
		}
		return rows.Err()
	})
}

func eachText(ctx context.Context, q inspect.Reader, query string, fn func(a, b string)) error {
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b string
		if err = rows.Scan(&a, &b); err != nil {
			return err
		}
		fn(a, b)
	}
	return rows.Err()
}
