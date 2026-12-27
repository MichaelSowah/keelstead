// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package activity keeps short-lived data beside the inventory: routing drafts,
// the runs of scheduled jobs and the output of commands. A job every minute must
// not write to the inventory. This file is in no backup, and nothing on the
// server depends on it. Losing it loses history only.
package activity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/keelstead/keelstead/internal/inspect"
)

const (
	schemaVersion = 1
	layoutHash    = "f3d9968694ee554fb1a98b21c50ceeb17eef6f181ca9faf61b76b09a170203f1"

	// Runs is how many runs of one job are kept.
	Runs = 50
	// Kept is how long the output of a command is kept.
	Kept = 30 * 24 * time.Hour
	// MaxDraft and MaxOutput are in bytes.
	MaxDraft  = 64 << 10
	MaxOutput = 64 << 10
)

// Times are Unix seconds. A draft without a document was discarded or applied.
// Its row stays, so that its number is never used for another draft.
const schema = `CREATE TABLE drafts(
 site_id TEXT PRIMARY KEY, number INTEGER NOT NULL CHECK(number>0),
 document BLOB CHECK(length(document)<=65536), saved INTEGER NOT NULL
) STRICT;
CREATE TABLE runs(
 id TEXT PRIMARY KEY, job_id TEXT NOT NULL, site_id TEXT NOT NULL,
 due INTEGER NOT NULL, manual INTEGER NOT NULL CHECK(manual IN (0,1)),
 state TEXT NOT NULL CHECK(state IN ('running','ok','failed','timed_out','skipped','stopped','interrupted')),
 reason TEXT NOT NULL CHECK(length(reason)<=64),
 exit_code INTEGER CHECK(exit_code BETWEEN 0 AND 255),
 started INTEGER, finished INTEGER,
 CHECK((state='running')=(finished IS NULL)), CHECK((state='skipped')=(started IS NULL))
) STRICT;
CREATE UNIQUE INDEX one_run ON runs(job_id) WHERE state='running';
CREATE UNIQUE INDEX one_start ON runs(job_id,due) WHERE manual=0;
CREATE INDEX site_runs ON runs(site_id,due);
CREATE TABLE outputs(
 id TEXT PRIMARY KEY, site_id TEXT NOT NULL, body BLOB NOT NULL CHECK(length(body)<=65536),
 cut INTEGER NOT NULL CHECK(cut IN (0,1)), saved INTEGER NOT NULL
) STRICT;
CREATE INDEX site_outputs ON outputs(site_id);
PRAGMA user_version=1;`

type Store struct{ db *sql.DB }

var errDamaged = errors.New("damaged activity file")

// Open creates the file when it is missing. A damaged one is moved aside, so
// that lost history never stops a deployment. Several processes can have it
// open at once. They open it one after the other, or a second one could move
// away the new file that the first has just made.
func Open(path string) (*Store, error) {
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return nil, err
	}
	s, err := open(path)
	if !errors.Is(err, errDamaged) {
		return s, err
	}
	// A journal belongs to the file beside it, never to the next one.
	if err = os.Remove(path + "-journal"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err = os.Rename(path, path+".damaged"); err != nil {
		return nil, err
	}
	return open(path)
}

func open(path string) (*Store, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err == nil {
		err = f.Close()
	} else if os.IsExist(err) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	if err = Check(path); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw&_txlock=immediate&_pragma=secure_delete(ON)&_pragma=synchronous(FULL)&_pragma=busy_timeout(3000)&_pragma=trusted_schema(OFF)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = prepare(db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

// Check accepts only a private file of the current user.
func Check(path string) error {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0600 || int(st.Uid) != os.Geteuid() || st.Nlink != 1 {
		return errors.New("unsafe activity file")
	}
	return nil
}

func prepare(db *sql.DB) error {
	// The transaction holds the write lock, so only one process creates the
	// tables of a new file.
	tx, err := db.Begin()
	if err != nil {
		return damaged(err)
	}
	defer tx.Rollback()
	var version int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return damaged(err)
	}
	if version > schemaVersion {
		return fmt.Errorf("unsupported activity.db version %d", version)
	}
	if version == 0 {
		var tables int
		if err = tx.QueryRow("SELECT count(*) FROM sqlite_schema").Scan(&tables); err != nil {
			return damaged(err)
		}
		if tables != 0 {
			return errDamaged
		}
		if _, err = tx.Exec(schema); err != nil {
			return err
		}
	}
	got, err := inspect.LayoutHash(context.Background(), inspect.Queries(tx))
	if err != nil {
		return damaged(err)
	}
	if got != layoutHash {
		return fmt.Errorf("%w: unknown layout (%s)", errDamaged, got)
	}
	return tx.Commit()
}

func damaged(err error) error {
	var e *sqlite.Error
	if errors.As(err, &e) && (e.Code()&0xff == sqlite3.SQLITE_NOTADB || e.Code()&0xff == sqlite3.SQLITE_CORRUPT) {
		return errDamaged
	}
	return err
}

func (s *Store) Close() error { return s.db.Close() }

// Forget removes everything about a site that is removed for good.
func (s *Store) Forget(site string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"drafts", "runs", "outputs"} {
		if _, err = tx.Exec("DELETE FROM "+table+" WHERE site_id=?", site); err != nil {
			return err
		}
	}
	return tx.Commit()
}
