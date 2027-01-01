// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
)

const (
	cleanDB = "no journal"
	coldDB  = "inactive journal"
	hotDB   = "hot journal"
)

type recoveryFile struct {
	path          string
	file, journal os.FileInfo
	kind          string
	check         func(int, string) error
	before        recoveryProof
	tx            *sql.Tx
}

// Reject unsafe paths and non-DELETE formats before any SQLite connection
// can perform recovery. A queue may be absent on a CLI-only installation.
func (r *recoveryFile) classify(dir *os.File) error {
	name := filepath.Base(r.path)
	entries, err := os.ReadDir(dir.Name())
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), name+"-") && e.Name() != name+"-journal" {
			return errors.New("unexpected database sidecar (WAL and shared memory unsupported)")
		}
	}
	r.file, err = os.Lstat(r.path)
	if os.IsNotExist(err) && name == "queue.db" {
		if _, e := os.Lstat(r.path + "-journal"); os.IsNotExist(e) {
			return nil
		}
		return errors.New("orphan queue journal")
	}
	if err != nil {
		return err
	}
	if err = private(r.path, false); err != nil {
		return err
	}
	f, err := inspect.Child(dir, name)
	if err != nil {
		return err
	}
	defer f.Close()
	var header [20]byte
	if _, err = io.ReadFull(f, header[:]); err != nil || string(header[:16]) != "SQLite format 3\x00" || header[18] != 1 || header[19] != 1 {
		return errors.New("expected rollback-journal SQLite header")
	}
	j, err := inspect.Child(dir, name+"-journal")
	if os.IsNotExist(err) {
		r.kind = cleanDB
		return nil
	}
	if err != nil {
		return err
	}
	defer j.Close()
	if err = private(j.Name(), false); err != nil {
		return err
	}
	r.journal, err = j.Stat()
	if err != nil {
		return err
	}
	var buf [28]byte
	n, err := io.ReadFull(j, buf[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	if (n == 0 && r.journal.Size() == 0) || (n > 0 && buf[0] == 0) {
		r.kind = coldDB
		return nil
	}
	// Never present an arbitrary nonzero file to SQLite as a hot journal.
	sector := binary.BigEndian.Uint32(buf[20:24])
	page := binary.BigEndian.Uint32(buf[24:])
	size := binary.BigEndian.Uint16(header[16:])
	if n != len(buf) || !bytes.Equal(buf[:8], []byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}) ||
		sector < 32 || sector > 65536 || sector&(sector-1) != 0 || page < 512 || page > 65536 || page&(page-1) != 0 ||
		!(uint32(size) == page || size == 1 && page == 65536) || r.journal.Size() < int64(sector)+int64(page)+8 {
		return errors.New("unrecognized rollback journal")
	}
	r.kind = hotDB
	return nil
}

type recoveryProof struct {
	version         int
	layout, records string
}

func (r *recoveryFile) recoveryState(ctx context.Context, q inspect.Reader, version int) (recoveryProof, error) {
	var zero recoveryProof
	layout, err := inspect.LayoutHash(ctx, q)
	if err != nil {
		return zero, err
	}
	if err = r.check(version, layout); err != nil {
		return zero, err
	}
	var mode, ok string
	if err := q.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "delete" {
		return zero, errors.New("expected DELETE journal mode")
	}
	if err := q.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&ok); err != nil || ok != "ok" {
		return zero, errors.New("inventory recovery integrity_check failed")
	}
	rows, err := q.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return zero, err
	}
	bad := rows.Next()
	if err = errors.Join(rows.Close(), rows.Err()); err != nil {
		return zero, err
	}
	if bad {
		return zero, errors.New("foreign_key_check failed")
	}
	p := recoveryProof{version: version, layout: layout}
	if version >= inventory.PurgeSchemaVersion {
		if err = inventory.CheckVisitors(ctx, q, version); err != nil {
			return zero, err
		}
		h := sha256.New()
		orders := []string{
			"purge_intents ORDER BY id",
			"purge_resources ORDER BY operation_id,ordinal",
			"purge_audit ORDER BY sequence",
			"purge_completions ORDER BY operation_id",
			"purge_coverage ORDER BY inventory_id,archive_id,environment_id",
		}
		if version >= inventory.FolderSchemaVersion {
			orders = append(orders, "release_folders ORDER BY job_id", "migration_folders ORDER BY job_id")
		}
		if version >= inventory.SetupSchemaVersion {
			orders = append(orders, "release_details ORDER BY job_id", "private_sites ORDER BY site_id", "address_changes ORDER BY site_id",
				"planned_changes ORDER BY id", "planned_stages ORDER BY change_id,ordinal")
		}
		if version >= inventory.DatabasesSchemaVersion {
			orders = append(orders, "further_databases ORDER BY id", "database_names ORDER BY database_id", "database_accounts ORDER BY name",
				"visible_settings ORDER BY site_id,name,revision")
		}
		if version >= inventory.ServingSchemaVersion {
			orders = append(orders, "credentials ORDER BY id", "release_serving ORDER BY job_id", "site_limits ORDER BY site_id")
		}
		if version >= inventory.RoutingSchemaVersion {
			orders = append(orders, "site_names ORDER BY site_id,name", "route_edits ORDER BY job_id", "certificates ORDER BY id",
				"certificate_names ORDER BY site_id,name", "routing_versions ORDER BY site_id,number", "site_routing ORDER BY site_id",
				"command_sets ORDER BY site_id,number", "release_commands ORDER BY job_id", "command_steps ORDER BY version,command,database_id",
				"cron_jobs ORDER BY id", "cron_pauses ORDER BY site_id,source", "shown_commands ORDER BY generation")
		}
		if version >= inventory.FilesSchemaVersion {
			orders = append(orders, "file_sources ORDER BY site_id", "release_files ORDER BY job_id", "migration_files ORDER BY job_id",
				"prepared_files ORDER BY id", "site_folders ORDER BY site_id,path,kept", "file_command_sets ORDER BY site_id,number",
				"access_secrets ORDER BY id", "access_uses ORDER BY site_id,access_id",
				// Like every output of a command, theirs is no evidence.
				"(SELECT id,job_id,site_id,folders,number,command,state,exit_code,started_at,finished_at FROM file_command_runs) ORDER BY id")
		}
		if version >= inventory.CISchemaVersion {
			orders = append(orders, "ci_keys ORDER BY site_id,fingerprint", "ci_commands ORDER BY site_id", "ci_address ORDER BY singleton", "release_php ORDER BY job_id", "ci_files ORDER BY id")
		}
		if version >= inventory.ProtectionSchemaVersion {
			orders = append(orders, "visitor_names ORDER BY site_id,name", "sftp_accounts ORDER BY name", "backup_schedules ORDER BY id", "trash ORDER BY id",
				"cloudflare_networks ORDER BY singleton", "purge_extras ORDER BY operation_id,ordinal")
		}
		if version >= inventory.NodeFilesSchemaVersion {
			orders = append(orders, "release_start ORDER BY job_id", "node_clients ORDER BY site_id")
		}
		if version >= inventory.StaticFilesSchemaVersion {
			orders = append(orders, "release_static ORDER BY job_id", "removed_files ORDER BY site_id,digest")
		}
		if version >= inventory.TypesSchemaVersion {
			orders = append(orders, "go_clients ORDER BY site_id", "package_groups ORDER BY site_id")
		}
		if version >= inventory.AppsSchemaVersion {
			orders = append(orders, "wordpress ORDER BY site_id", "release_wordpress ORDER BY job_id", "image_sites ORDER BY site_id",
				"release_image ORDER BY job_id", "proxy_sites ORDER BY site_id", "release_proxy ORDER BY job_id", "site_news ORDER BY site_id")
		}
		if version >= inventory.ServerSchemaVersion {
			orders = append(orders, "restored_from ORDER BY site_id", "site_checks ORDER BY site_id", "disk_limits ORDER BY site_id", "server_details ORDER BY singleton",
				"destinations ORDER BY id", "schedule_destinations ORDER BY schedule_id", "remote_copies ORDER BY destination_id,backup_id", "message_services ORDER BY kind",
				"muted_events ORDER BY event", "metric_alerts ORDER BY id", "panel_address ORDER BY singleton")
		}
		for _, order := range orders {
			if err = digestPurgeRows(ctx, q, h, order); err != nil {
				return zero, err
			}
		}
		p.records = fmt.Sprintf("%x", h.Sum(nil))
	}
	return p, nil
}

// Canonical row order, type-preserving Go literals (including NULL and
// escaped raw text), and table boundaries. Never log the row contents.
func digestPurgeRows(ctx context.Context, q inspect.Reader, h io.Writer, order string) error {
	rows, err := q.QueryContext(ctx, "SELECT * FROM "+order)
	if err != nil {
		return err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return err
	}
	values := make([]any, len(columns))
	dest := make([]any, len(columns))
	for i := range values {
		dest[i] = &values[i]
	}
	fmt.Fprintln(h, order)
	for rows.Next() {
		if err = rows.Scan(dest...); err != nil {
			return err
		}
		fmt.Fprintf(h, "%#v\n", values)
	}
	return rows.Err()
}

// BEGIN IMMEDIATE lets SQLite recover hot pages before reading the committed
// baseline. It also excludes queue writers outside the host coordinator.
func (r *recoveryFile) reserve(ctx context.Context) (func(), error) {
	u := url.URL{Scheme: "file", Path: r.path, RawQuery: "mode=rw&_txlock=immediate&_pragma=trusted_schema(OFF)&_pragma=foreign_keys(ON)&_pragma=synchronous(FULL)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		db.Close()
		return nil, err
	}
	r.tx = tx
	return func() { tx.Rollback(); db.Close() }, nil
}

func (r *recoveryFile) validate(ctx context.Context) error {
	info, err := os.Lstat(r.path)
	if err != nil || !os.SameFile(info, r.file) {
		return errors.New("database changed during admission")
	}
	j, err := os.Lstat(r.path + "-journal")
	if r.kind == coldDB {
		if err != nil || !os.SameFile(j, r.journal) || j.Size() != r.journal.Size() || j.ModTime() != r.journal.ModTime() {
			return errors.New("inactive journal changed")
		}
	} else if !os.IsNotExist(err) {
		return errors.New("journal still present or changed after SQLite open")
	}
	q := inspect.Queries(r.tx)
	var v int
	if err = q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	r.before, err = r.recoveryState(ctx, q, v)
	return err
}

func (r *recoveryFile) finish(ctx context.Context) error {
	if r.kind == coldDB {
		if _, err := r.tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", r.before.version)); err != nil {
			return err
		}
	}
	if err := r.tx.Commit(); err != nil {
		return err
	}
	// SQLite has just cleared the journal. One that is there now is a finding.
	return inspect.Snapshot(inspect.AtOnce(ctx), r.path, func(q inspect.Reader, v int) error {
		info, err := os.Lstat(r.path)
		if err != nil || !os.SameFile(info, r.file) {
			return errors.New("database replaced during recovery")
		}
		after, err := r.recoveryState(ctx, q, v)
		if err != nil {
			return err
		}
		if after != r.before {
			return errors.New("schema, version or purge records changed during recovery")
		}
		return nil
	})
}

// RecoverInventory performs no host operations, schema upgrades or queue
// migrations. Only SQLite touches the journals. Each database is independently
// recoverable if the command itself is interrupted between commits.
func (m SiteManager) RecoverInventory(ctx context.Context, out io.Writer) error {
	if err := m.supported(); err != nil {
		return err
	}
	l := m.host
	if err := l.directories(false); err != nil {
		return err
	}
	guard, err := l.admitWriter(asCaller(ctx, exclusive))
	if err != nil {
		return err
	}
	defer guard.Close()
	if err = l.checkRestore(); err != nil {
		return err
	}
	dir, err := inspect.Open(l.data)
	if err != nil {
		return err
	}
	defer dir.Close()
	files := []*recoveryFile{
		{path: l.database(), check: inventory.CheckRecoveryLayout},
		{path: filepath.Join(l.data, "queue.db"), check: agent.CheckRecoveryLayout},
	}
	for _, r := range files {
		if err = r.classify(dir); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(r.path), err)
		}
	}
	if files[1].file == nil {
		files = files[:1]
	}
	for _, r := range files {
		release, e := r.reserve(ctx)
		if e != nil {
			return fmt.Errorf("%s: reserve SQLite writer: %w", filepath.Base(r.path), e)
		}
		defer release()
		if err = r.validate(ctx); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(r.path), err)
		}
	}
	// Verify the installation against the recovered committed state without
	// running the normal writer's service reconciliation.
	if err = m.inventoryContext(ctx, false, func(*inventory.Store, inventory.Server) error { return nil }); err != nil {
		return err
	}
	for _, r := range files {
		if err = r.finish(ctx); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(r.path), err)
		}
		action := "no journal, no write"
		switch r.kind {
		case coldDB:
			action = "SQLite cleared inactive journal"
		case hotDB:
			action = "SQLite rolled back hot journal"
		}
		if _, err = fmt.Fprintf(out, "%s: %s. Schema %d unchanged. Integrity and foreign keys verified.\n", filepath.Base(r.path), action, r.before.version); err != nil {
			return err
		}
	}
	if len(files) == 1 {
		_, err = fmt.Fprintln(out, "queue.db absent. No queue created.")
		return err
	}
	return nil
}
