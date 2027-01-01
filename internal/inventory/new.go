// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"runtime"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
)

// Create runs only on a new private file, and the caller publishes that file
// after it returns. It takes the same steps as an existing server, so both end
// with the same tables. They run before the first row, when there is nothing
// to back up, and leave no upgrade in the audit.
func (s *Store) Create(osName, recipient, dir string) error {
	ctx := context.Background()
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	if err := s.UpgradeWorkers(); err != nil {
		return err
	}
	if err := s.UpgradeNodeSchema(ctx); err != nil {
		return err
	}
	return rebuilding(ctx, s.db, func(conn *sql.Conn) error { return newest(ctx, conn, osName, recipient, dir) })
}

func newest(ctx context.Context, conn *sql.Conn, osName, recipient, dir string) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for v := PurgeSchemaVersion; v <= NewestVersion; v++ {
		if err = applySchema(ctx, tx, v); err != nil {
			return err
		}
	}
	id, job := uuid.NewString(), uuid.NewString()
	if _, err = tx.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?, 'init', ?, 'planned')", job, id); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO server(singleton,id,os,architecture,init_job,recipient,recovery_dir) VALUES(1,?,?,?,?,?,?)", id, osName, runtime.GOARCH, job, recipient, dir); err != nil {
		return err
	}
	if err = validateUpgrade(ctx, inspect.Queries(tx), NewestVersion); err != nil {
		return err
	}
	return tx.Commit()
}

// CheckNew accepts only a server that never held anything: the first version,
// which every change used to leave, or the current one with nothing but its
// completed initialization. An upgraded server has an upgrade in its audit.
func (s *Store) CheckNew(ctx context.Context) error {
	refused := errors.New("restore requires a newly initialized empty target")
	v, err := s.schemaVersion()
	if err != nil || v == 1 {
		return err
	}
	if v != NewestVersion {
		return refused
	}
	q := inspect.Queries(s.db)
	if err = checkPurgeLayout(ctx, q, v); err != nil {
		return err
	}
	var ready bool
	if err = s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM jobs)=1 AND (SELECT count(*) FROM secrets)=1
 AND EXISTS(SELECT 1 FROM server s JOIN jobs j ON j.id=s.init_job JOIN secrets p ON p.site='@host' AND p.environment=s.id AND p.name='key-check'
 WHERE j.operation='init' AND j.step='complete' AND j.finished_at IS NOT NULL AND s.pending_export IS NULL)`).Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return refused
	}
	// Name no table here, so that a later one cannot be forgotten.
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' AND name NOT IN ('jobs','secrets','server')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return err
		}
		tables = append(tables, name)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, name := range tables {
		var used bool
		unchanged := ""
		if name == "metric_alerts" {
			// Every new server has the one for the disk.
			unchanged = " WHERE (id,metric,threshold,email,slack,enabled) IS NOT (" + diskAlert + ",1)"
		}
		if err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM "`+name+`"`+unchanged+`)`).Scan(&used); err != nil {
			return err
		}
		if used {
			return refused
		}
	}
	return nil
}
