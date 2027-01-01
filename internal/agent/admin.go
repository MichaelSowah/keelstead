// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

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
	switch v {
	case teamSchemaVersion:
		return (&Admin{db}).Control(ctx, "api.disable")
	case 3, 4, 5, queueSchemaVersion, factorSchemaVersion:
		return disableOperator(ctx, db)
	}
	return errors.New("unsupported queue version")
}

// disableOperator closes the dashboard in a queue that no agent of this release
// has opened yet. It may not upgrade the queue.
func disableOperator(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, step := range []string{"UPDATE operator SET generation=generation+1,enabled=0", "DELETE FROM sessions"} {
		if _, err = tx.ExecContext(ctx, step); err != nil {
			return err
		}
	}
	for _, event := range []string{"sessions.revoke", "api.disable"} {
		if err = record(ctx, tx, localActor, event, ""); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func OpenAdmin(path string) (*Admin, error) {
	db, e := queueDB(path, false)
	if e != nil {
		return nil, e
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != teamSchemaVersion {
		db.Close()
		return nil, errors.New("start the matching agent to upgrade queue.db before managing accounts")
	}
	return &Admin{db}, nil
}
func (a *Admin) Close() error { return a.db.Close() }

// ErrNoAccount says that the dashboard waits for its first account.
var ErrNoAccount = errors.New("there is no account yet: run keelstead operator setup-code")

// Ready reports an error as long as nobody could sign in.
func (a *Admin) Ready(ctx context.Context) error {
	var any bool
	err := a.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM accounts)").Scan(&any)
	if err == nil && !any {
		err = ErrNoAccount
	}
	return err
}

// Accounts lists everybody who has an account.
func (a *Admin) Accounts(ctx context.Context) ([]Account, error) { return listAccounts(ctx, a.db) }

// begin opens a transaction that holds the write lock and finds the account that
// a command is about. Without an email it is the only one.
func (a *Admin) begin(ctx context.Context, email string) (*sql.Tx, string, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	id, err := func() (id string, err error) {
		if _, err = tx.ExecContext(ctx, "UPDATE access SET enabled=enabled"); err != nil {
			return "", err
		}
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT count(*),coalesce(min(id),'') FROM accounts").Scan(&count, &id); err != nil {
			return "", err
		}
		switch {
		case count == 0:
			return "", ErrNoAccount
		case email == "" && count > 1:
			return "", errors.New("there is more than one account: add the email, see keelstead operator list")
		case email == "":
			return id, nil
		}
		if email, err = CleanEmail(email); err != nil {
			return "", err
		}
		err = tx.QueryRowContext(ctx, "SELECT id FROM accounts WHERE email=?", email).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			err = errors.New("no account has this email: see keelstead operator list")
		}
		return id, err
	}()
	if err != nil {
		return nil, "", errors.Join(err, tx.Rollback())
	}
	return tx, id, nil
}

type hasher func(context.Context, []byte, []byte) ([]byte, error)

// terminalHash is for root in the terminal. Strangers who sign in at the public
// address can keep the helper busy, and the agent holds no place for the terminal.
var terminalHash = untilFree(isolatedHash, 15*time.Second)

func untilFree(hash hasher, limit time.Duration) hasher {
	return func(ctx context.Context, salt, password []byte) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, limit+5*time.Second)
		defer cancel()
		for end := time.Now().Add(limit); ; {
			out, err := hash(ctx, salt, password)
			if !errors.Is(err, errBusy) || !time.Now().Before(end) {
				return out, err
			}
			select {
			case <-ctx.Done():
				return nil, err
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
}

const MaxPassword = 1024

// Password makes the first account, or gives the only one a new password.
func (a *Admin) Password(ctx context.Context, reset bool, password []byte) error {
	return a.password(ctx, reset, password, terminalHash)
}

func (a *Admin) password(ctx context.Context, reset bool, password []byte, hash hasher) error {
	if reset {
		return a.reset(ctx, "", password, hash)
	}
	salt, verifier, err := passwordFor(ctx, password, hash)
	if err != nil {
		return err
	}
	defer clear(verifier)
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := uuid.NewString()
	first, err := changed(tx.ExecContext(ctx, `INSERT INTO accounts(id,role,all_sites,salt,verifier)
 SELECT ?,'administrator',1,?,? WHERE NOT EXISTS(SELECT 1 FROM accounts)`, id, salt, verifier))
	if err != nil {
		return err
	}
	if !first {
		return errors.New("there is an account already: reset its password, or add another one with keelstead operator create EMAIL")
	}
	// The page for the first account is no longer needed.
	if _, err = tx.ExecContext(ctx, "DELETE FROM setup_code"); err != nil {
		return err
	}
	if err = accountEvent(ctx, tx, localActor, "operator.create", id, "success"); err != nil {
		return err
	}
	return tx.Commit()
}

// Add makes another account.
func (a *Admin) Add(ctx context.Context, in Account, password []byte) error {
	_, err := addAccount(ctx, a.db, visitor{id: localActor}, in, password, terminalHash)
	return err
}

// Reset gives an account a new password and ends its sessions.
func (a *Admin) Reset(ctx context.Context, email string, password []byte) error {
	return a.reset(ctx, email, password, terminalHash)
}

func (a *Admin) reset(ctx context.Context, email string, password []byte, hash hasher) error {
	salt, verifier, err := passwordFor(ctx, password, hash)
	if err != nil {
		return err
	}
	defer clear(verifier)
	tx, id, err := a.begin(ctx, email)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE accounts SET salt=?,verifier=?,generation=generation+1,failures=0,last_failure=0,retry=0 WHERE id=?", salt, verifier, id); err != nil {
		return err
	}
	if err = revoke(ctx, tx, id); err != nil {
		return err
	}
	if err = accountEvent(ctx, tx, localActor, "operator.reset", id, "success"); err != nil {
		return err
	}
	return tx.Commit()
}

// Revoke ends the sessions and the waiting jobs of an account.
func (a *Admin) Revoke(ctx context.Context, email string) error {
	tx, id, err := a.begin(ctx, email)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE accounts SET generation=generation+1 WHERE id=?", id); err != nil {
		return err
	}
	if err = revoke(ctx, tx, id); err != nil {
		return err
	}
	if err = accountEvent(ctx, tx, localActor, "operator.revoke", id, "success"); err != nil {
		return err
	}
	return tx.Commit()
}

// revoke signs a person out everywhere. Root asked for it, so nothing that the
// person started may go on to its next step either.
func revoke(ctx context.Context, tx *sql.Tx, id string) error {
	for _, step := range []string{
		"DELETE FROM sessions WHERE account=?",
		"DELETE FROM finishing WHERE job IN (SELECT id FROM requests WHERE actor=?)",
	} {
		if _, err := tx.ExecContext(ctx, step, id); err != nil {
			return err
		}
	}
	return accountEvent(ctx, tx, localActor, "sessions.revoke", id, "success")
}

// Control opens and closes the dashboard for everybody.
func (a *Admin) Control(ctx context.Context, action string) error {
	on := action == "api.enable"
	if !on && action != "api.disable" {
		return errors.New("unknown operator action")
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE access SET enabled=?", on); err != nil {
		return err
	}
	for _, step := range []string{"UPDATE accounts SET generation=generation+1", "DELETE FROM sessions", "DELETE FROM finishing", "DELETE FROM setup_code"} {
		if _, err = tx.ExecContext(ctx, step); err != nil {
			return err
		}
	}
	if !on {
		if err = record(ctx, tx, localActor, "sessions.revoke", ""); err != nil {
			return err
		}
	}
	if err = record(ctx, tx, localActor, action, ""); err != nil {
		return err
	}
	return tx.Commit()
}

func (a *Admin) Enabled(ctx context.Context) bool {
	var enabled bool
	return a.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM access WHERE enabled=1)").Scan(&enabled) == nil && enabled
}
