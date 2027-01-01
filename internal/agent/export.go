// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/keelstead/keelstead/internal/inspect"
)

// Copy in rowid order including holes. Hash both sides through the same
// typed encoding (blobs are base64). Never install triggers until loaded.
func transferRows(ctx context.Context, src inspect.Reader, to *sql.Tx, table string) (string, error) {
	filter := ""
	if table == "api_actions" {
		filter = " WHERE operation IN ('register','rollback')"
	}
	rows, err := src.QueryContext(ctx, "SELECT rowid,* FROM "+table+filter+" ORDER BY rowid")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return "", err
	}
	n := len(cols)
	vals, ptr := make([]any, n), make([]any, n)
	for i := range vals {
		ptr[i] = &vals[i]
	}
	var stmt *sql.Stmt
	if to != nil {
		stmt, err = to.PrepareContext(ctx, "INSERT INTO "+table+"(rowid,"+strings.Join(cols[1:], ",")+") VALUES(?"+strings.Repeat(",?", n-1)+")")
		if err != nil {
			return "", err
		}
		defer stmt.Close()
	}
	h := sha256.New()
	enc := json.NewEncoder(h)
	for rows.Next() {
		if err = rows.Scan(ptr...); err != nil {
			return "", err
		}
		if err = enc.Encode(vals); err != nil {
			return "", err
		}
		if stmt != nil {
			if _, err = stmt.ExecContext(ctx, vals...); err != nil {
				return "", err
			}
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), rows.Err()
}

func checkedLayout(ctx context.Context, q inspect.Reader, want string) error {
	hash, err := inspect.LayoutHash(ctx, q)
	if err != nil || hash != want {
		return errors.New("unexpected queue layout")
	}
	var ok string
	if err = q.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&ok); err != nil || ok != "ok" {
		return errors.New("queue integrity check failed")
	}
	if err = q.QueryRowContext(ctx, "PRAGMA foreign_key_check").Scan(&ok); !errors.Is(err, sql.ErrNoRows) {
		return errors.New("queue foreign key check failed")
	}
	return nil
}

func copyFive(ctx context.Context, src inspect.Reader, path string) error {
	db, err := queueDB(path, true)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	accounts, _, _ := strings.Cut(accountSchema, "CREATE TRIGGER")
	backups, _, _ := strings.Cut(apiBackupSchema, "CREATE TRIGGER")
	actions, _, _ := strings.Cut(fiveSchema, "CREATE TRIGGER")
	if _, err = tx.ExecContext(ctx, schema+accounts+backups+actions+"DELETE FROM control;"); err != nil {
		return err
	}
	sums := map[string]string{}
	for _, table := range []string{"control", "operator", "requests", "acknowledgements", "api_backups", "api_actions", "dispatch_block", "audit", "denials", "sqlite_sequence"} {
		if table == "sqlite_sequence" {
			if _, err = tx.ExecContext(ctx, "DELETE FROM sqlite_sequence"); err != nil {
				return err
			}
		}
		sums[table], err = transferRows(ctx, src, tx, table)
		if err != nil {
			return fmt.Errorf("copy %s: %w", table, err)
		}
	}
	if _, err = tx.ExecContext(ctx, accountSchema+apiBackupSchema+fiveSchema+"PRAGMA user_version=5;"); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	q := inspect.Queries(db)
	if err = checkedLayout(ctx, q, fiveHash); err != nil {
		return err
	}
	for table, sum := range sums {
		if got, e := transferRows(ctx, q, nil, table); e != nil || got != sum {
			return fmt.Errorf("verification failed for %s", table)
		}
	}
	return db.Close()
}

func writePrivate(path string, write func(io.Writer) error) error {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	return errors.Join(write(f), f.Sync(), f.Close())
}

func checksum(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	_, e = io.Copy(h, f)
	return fmt.Sprintf("%x", h.Sum(nil)), e
}

// ExportFive only writes inside a new private staging directory. The host
// holds both locks and publishes the entire directory with RENAME_NOREPLACE.
func ExportFive(ctx context.Context, path, dir, server, inventory string, key []byte) error {
	return inspect.Snapshot(ctx, path, func(q inspect.Reader, v int) error {
		if v == teamSchemaVersion {
			return errors.New("queue 8 has the accounts of a team, which no release with queue 5 can open")
		}
		if v == factorSchemaVersion {
			return errors.New("queue 7 belongs to inventory 31, which no release with queue 5 can open")
		}
		if err := checkedLayout(ctx, q, currentHash); err != nil {
			return err
		}
		var n int
		var pending []string
		if err := retirementQueue(ctx, q, v, "", &n, &pending); err != nil {
			return err
		}
		var idle bool
		if err := q.QueryRowContext(ctx, `SELECT paused AND NOT EXISTS(SELECT 1 FROM operator WHERE enabled)
 AND `+settledHistory+` FROM control`).Scan(&idle); err != nil || !idle || len(pending) > 0 {
			return errors.New("disable management, settle all work and pause dispatch before export")
		}
		db := filepath.Join(dir, "queue.db")
		if err := copyFive(ctx, q, db); err != nil {
			return err
		}
		evidence := filepath.Join(dir, "api_actions.jsonl")
		expected := sha256.New()
		if err := writePrivate(evidence, func(w io.Writer) error {
			rows, e := q.QueryContext(ctx, actionJobs+" ORDER BY id")
			if e != nil {
				return e
			}
			defer rows.Close()
			enc := json.NewEncoder(io.MultiWriter(w, expected))
			for rows.Next() {
				a, e := verifiedRow(rows, &store{key: key})
				if e != nil {
					return e
				}
				if e = enc.Encode(a); e != nil {
					return e
				}
			}
			return rows.Err()
		}); err != nil {
			return err
		}
		rows, e := q.QueryContext(ctx, "SELECT * FROM api_actions ORDER BY job")
		if e != nil {
			return e
		}
		defer rows.Close()
		original := sha256.New()
		enc := json.NewEncoder(original)
		for rows.Next() {
			var a actionRow
			if e = rows.Scan(&a.Actor, &a.KeyHash, &a.Job, &a.Generation, &a.Operation, &a.Server, &a.Inventory, &a.Environment, &a.Domain, &a.Revision, &a.Fingerprint, &a.Inputs, &a.Accepted, &a.State, &a.Outcome); e != nil {
				return e
			}
			if e = enc.Encode(a); e != nil {
				return e
			}
		}
		if e = rows.Err(); e != nil {
			return e
		}
		sum, e := checksum(evidence)
		if e != nil || sum != fmt.Sprintf("%x", original.Sum(nil)) || sum != fmt.Sprintf("%x", expected.Sum(nil)) {
			return errAction
		}
		qsum, e := checksum(db)
		if e != nil {
			return e
		}
		return writePrivate(filepath.Join(dir, "SHA256SUMS"), func(w io.Writer) error {
			_, err := fmt.Fprintf(w, "# server %s inventory %s\n%s  queue.db\n%s  api_actions.jsonl\n", server, inventory, qsum, sum)
			return err
		})
	})
}
