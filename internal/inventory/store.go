// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package inventory owns the single-host SQLite inventory and operation journal.
package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"

	"github.com/google/uuid"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/vault"
)

const schema = `
CREATE TABLE jobs (
 id TEXT PRIMARY KEY, operation TEXT NOT NULL, target TEXT NOT NULL,
 step TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 1,
 started_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, finished_at TEXT
) STRICT;
CREATE TABLE server (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 id TEXT UNIQUE NOT NULL, os TEXT NOT NULL, architecture TEXT NOT NULL,
 init_job TEXT NOT NULL REFERENCES jobs(id), recipient TEXT NOT NULL,
 recovery_dir TEXT NOT NULL, pending_export BLOB
) STRICT;
CREATE TABLE secrets (
 site TEXT NOT NULL, environment TEXT NOT NULL, name TEXT NOT NULL,
 key_version INTEGER NOT NULL, nonce BLOB NOT NULL, ciphertext BLOB NOT NULL,
 PRIMARY KEY(site,environment,name)
) STRICT;
PRAGMA user_version=1;`

type Store struct {
	db             *sql.DB
	request        string
	claimOperation func(string) error
	// holder marks the pauses of this program. See PauseCron.
	holder string
}

// TrackOperations lets the host publish ownership before a command, route
// or power journal becomes visible. The next operation gets a fresh job ID.
func (s *Store) TrackOperations(claim func(string) error) { s.claimOperation = claim }

func (s *Store) commitOperation(tx *sql.Tx, id string) error {
	if s.claimOperation != nil {
		if err := s.claimOperation(id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type Server struct {
	ID, OS, Architecture, Job, Step, Recipient, RecoveryDir string
	Pending                                                 []byte
}

// NeedsRollback identifies a hot rollback journal left by an interrupted
// transaction. Only an admitted writer may reopen the inventory for recovery.
func NeedsRollback(err error) bool {
	var dbErr *sqlite.Error
	return errors.As(err, &dbErr) && dbErr.Code() == sqlite3.SQLITE_READONLY_ROLLBACK
}

func Open(path string, readOnly bool) (*Store, error) {
	mode := "rw"
	if readOnly {
		mode = "ro&_pragma=query_only(1)"
	}
	return open(path, mode+"&_pragma=busy_timeout(3000)")
}

// OpenAtOnce is for a short change beside the program that holds the host. Such
// a program may not lose its own next change to it. So this one takes the whole
// file or nothing, and never waits while others read. Try again while Busy.
func OpenAtOnce(path string) (*Store, error) {
	return open(path, "rw&_txlock=exclusive&_pragma=busy_timeout(0)")
}

// Busy reports that another program is using the file at this moment.
func Busy(err error) bool {
	var dbErr *sqlite.Error
	return errors.As(err, &dbErr) && dbErr.Code()&0xff == sqlite3.SQLITE_BUSY
}

func open(path, options string) (*Store, error) {
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=" + options + "&_pragma=foreign_keys(1)"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	// A new, empty file is version zero until Create. Refuse a newer
	// inventory before returning a handle, even for read-only operations.
	v, err := s.readVersion()
	if err == nil && v >= NodeSchemaVersion {
		err = checkNodeLayout(db, v)
		if err == nil && v >= PurgeSchemaVersion {
			err = checkPurgeLayout(context.Background(), inspect.Queries(db), v)
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) schemaVersion() (int, error) {
	version, err := s.readVersion()
	if err == nil && version < 1 {
		return 0, errors.New("unsupported inventory schema")
	}
	return version, err
}

func (s *Store) readVersion() (int, error) {
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return 0, err
	}
	if version > NewestVersion {
		return 0, fmt.Errorf("unsupported inventory schema %d (this build supports up to %d)", version, NewestVersion)
	}
	return version, nil
}

func (s *Store) Server() (Server, error) {
	var h Server
	if _, err := s.schemaVersion(); err != nil {
		return h, err
	}
	err := s.db.QueryRow(`SELECT s.id,s.os,s.architecture,j.id,j.step,s.recipient,s.recovery_dir,s.pending_export
 FROM server s JOIN jobs j ON j.id=s.init_job WHERE s.singleton=1 AND j.operation='init' AND j.target=s.id`).
		Scan(&h.ID, &h.OS, &h.Architecture, &h.Job, &h.Step, &h.Recipient, &h.RecoveryDir, &h.Pending)
	if err != nil {
		return h, err
	}
	if _, err = uuid.Parse(h.ID); err != nil {
		return h, errors.New("invalid server ID")
	}
	return h, nil
}

func (s *Store) Retry(id string) error {
	_, err := s.db.Exec("UPDATE jobs SET attempts=attempts+1 WHERE id=? AND finished_at IS NULL", id)
	return err
}

// Stage commits a key check and the exact encrypted bytes to publish together.
// A retry can recognize an already published export after a crash.
func (s *Store) Stage(h Server, proof vault.Record, export []byte) error {
	return s.advance(h, "planned", "exporting", export, func(tx *sql.Tx) error {
		return put(tx, Proof(h.ID), proof)
	})
}

func (s *Store) Complete(h Server) error {
	return s.advance(h, "exporting", "complete", nil, nil)
}

// WaitForDownload preserves the original ciphertext until the operator confirms
// their copy. Mounted exports keep the original v0.1.1 completion path.
func (s *Store) WaitForDownload(h Server) error {
	return s.advance(h, "exporting", "awaiting_confirmation", h.Pending, nil)
}

func (s *Store) ConfirmDownload(h Server) error {
	return s.advance(h, "awaiting_confirmation", "complete", nil, nil)
}

func (s *Store) advance(h Server, from, to string, export []byte, write func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE jobs SET step=?, finished_at=CASE WHEN ?='complete' THEN CURRENT_TIMESTAMP END
 WHERE id=? AND target=? AND step=?`, to, to, h.Job, h.ID, from)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("unexpected job state")
	}
	if write != nil {
		if err = write(tx); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("UPDATE server SET pending_export=? WHERE init_job=?", export, h.Job); err != nil {
		return err
	}
	return tx.Commit()
}

func Proof(id string) vault.Scope {
	return vault.Scope{Site: "@host", Environment: id, Name: "key-check"}
}

type executor interface {
	Exec(string, ...any) (sql.Result, error)
}

func put(db executor, scope vault.Scope, r vault.Record) error {
	_, err := db.Exec(`INSERT INTO secrets VALUES(?,?,?,?,?,?)
 ON CONFLICT(site,environment,name) DO UPDATE SET
 key_version=excluded.key_version,nonce=excluded.nonce,ciphertext=excluded.ciphertext`,
		scope.Site, scope.Environment, scope.Name, r.Version, r.Nonce, r.Ciphertext)
	return err
}

func (s *Store) PutSecret(key []byte, scope vault.Scope, value []byte) error {
	if scope.Site == "@host" {
		return errors.New("reserved secret scope")
	}
	r, err := seal(s.db, key, scope, value)
	if err != nil {
		return err
	}
	return put(s.db, scope, r)
}

func (s *Store) Secret(key []byte, scope vault.Scope) ([]byte, error) {
	var r vault.Record
	err := s.db.QueryRow("SELECT key_version,nonce,ciphertext FROM secrets WHERE site=? AND environment=? AND name=?", scope.Site, scope.Environment, scope.Name).
		Scan(&r.Version, &r.Nonce, &r.Ciphertext)
	if err != nil {
		return nil, err
	}
	return vault.Open(key, scope, r)
}

// Early staging records used the production label with the staging UUID.
// Only a missing entry permits the older label. Never change the environment
// UUID or try another label after an authentication error.
func (s *Store) environmentSecret(key []byte, sc vault.Scope) ([]byte, error) {
	value, err := s.Secret(key, sc)
	if errors.Is(err, sql.ErrNoRows) && sc.Environment == "staging" {
		sc.Environment = "production"
		return s.Secret(key, sc)
	}
	return value, err
}
