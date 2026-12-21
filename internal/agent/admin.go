// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Local root operations use their own connection to the migrated queue.
// They must never claim jobs, run recovery or create a missing database.
type Admin struct{ db *sql.DB }

// Pre-account queues need no revocation. Do not create or migrate a
// queue during emergency shutdown, or swallow corruption as an old version.
func DisableAccess(ctx context.Context, path string) error {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil
	}
	db, err := queueDB(path, false)
	if err != nil {
		return err
	}
	defer db.Close()
	var v int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v >= 0 && v < 3 {
		var valid bool
		if err = db.QueryRowContext(ctx, `SELECT count(*)=2 AND NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE name IN ('operator','sessions'))
          FROM sqlite_schema WHERE type='table' AND name IN ('control','requests')`).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return errors.New("invalid legacy queue")
		}
		var integrity string
		if err = db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&integrity); err != nil || integrity != "ok" {
			return errors.New("damaged legacy queue")
		}
		return nil
	}
	if v != 3 && v != 4 && v != 5 && v != queueSchemaVersion {
		return errors.New("unsupported queue version")
	}
	return (&Admin{db}).Control(ctx, "api.disable")
}

func OpenAdmin(path string) (*Admin, error) {
	db, e := queueDB(path, false)
	if e != nil {
		return nil, e
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != queueSchemaVersion {
		db.Close()
		return nil, errors.New("start the matching agent to upgrade queue.db before managing the operator")
	}
	return &Admin{db}, nil
}
func (a *Admin) Close() error { return a.db.Close() }

func (a *Admin) Ready(ctx context.Context) error {
	var id string
	if err := a.db.QueryRowContext(ctx, "SELECT id FROM operator WHERE singleton=1").Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("run keelstead operator create first")
		}
		return err
	}
	return nil
}

type hasher func(context.Context, []byte, []byte) ([]byte, error)

const MaxPassword = 1024

func (a *Admin) Password(ctx context.Context, reset bool, password []byte) error {
	return a.password(ctx, reset, password, isolatedHash)
}
func (a *Admin) password(ctx context.Context, reset bool, password []byte, hash hasher) error {
	if !utf8.Valid(password) || utf8.RuneCount(password) < 15 || len(password) > MaxPassword {
		return errors.New("password requires at least 15 characters and at most 1024 UTF-8 bytes")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	verifier, err := hash(ctx, salt, password)
	if err != nil {
		return err
	}
	defer clear(verifier)
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var res sql.Result
	event := "operator.create"
	if reset {
		event = "operator.reset"
		res, err = tx.ExecContext(ctx, "UPDATE operator SET salt=?,verifier=?,generation=generation+1,failures=0,last_failure=0,retry=0 WHERE singleton=1", salt, verifier)
	} else {
		res, err = tx.ExecContext(ctx, "INSERT INTO operator(singleton,id,salt,verifier) VALUES(1,?,?,?) ON CONFLICT(singleton) DO NOTHING", uuid.NewString(), salt, verifier)
	}
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return errors.New("use create for a new operator or reset for an existing one")
	}
	if reset {
		if err = revoke(ctx, tx); err != nil {
			return err
		}
	}
	if err = record(ctx, tx, "local-root", event, ""); err != nil {
		return err
	}
	return tx.Commit()
}

func revoke(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions"); err != nil {
		return err
	}
	return record(ctx, tx, "local-root", "sessions.revoke", "")
}

func (a *Admin) Control(ctx context.Context, action string) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	switch action {
	case "api.enable":
		if _, err = tx.ExecContext(ctx, "UPDATE operator SET enabled=1,generation=generation+1"); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM sessions"); err != nil {
			return err
		}
	case "api.disable", "operator.revoke":
		if _, err = tx.ExecContext(ctx, "UPDATE operator SET generation=generation+1,enabled=CASE WHEN ?='api.disable' THEN 0 ELSE enabled END", action); err != nil {
			return err
		}
		if err = revoke(ctx, tx); err != nil {
			return err
		}
	default:
		return errors.New("unknown operator action")
	}
	if err = record(ctx, tx, "local-root", action, ""); err != nil {
		return err
	}
	return tx.Commit()
}

func (a *Admin) Enabled(ctx context.Context) bool {
	var enabled bool
	return a.db.QueryRowContext(ctx, "SELECT enabled FROM operator").Scan(&enabled) == nil && enabled
}
