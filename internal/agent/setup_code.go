// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
)

// setup_code opens the page for the first account. There is at most one code, and
// none once somebody has an account. Only a digest is kept: 12 characters are 60
// bits, which nobody tries out within 30 minutes.
const setupTable = `CREATE TABLE setup_code(
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 digest BLOB NOT NULL CHECK(length(digest)=32),
 until INTEGER NOT NULL, wrong INTEGER NOT NULL DEFAULT 0
) STRICT`

const (
	setupLife  = 30 * time.Minute
	setupTries = 5
	// setupLetters leaves out I, O, 0 and 1.
	setupLetters = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

var errSetupOver = errors.New("there is an account already: sign in, or run keelstead operator reset")

// SetupCode makes a new code for the page of the first account and ends the one
// before. It returns the code as the terminal shows it.
func (a *Admin) SetupCode(ctx context.Context) (string, error) {
	return a.setupCode(ctx, time.Now())
}

func (a *Admin) setupCode(ctx context.Context, now time.Time) (string, error) {
	var raw [management.SetupCodeLength]byte
	rand.Read(raw[:])
	for i, b := range raw {
		raw[i] = setupLetters[int(b)%len(setupLetters)] // 256 is a multiple of 32.
	}
	code := string(raw[:])
	d := sha256.Sum256(raw[:])
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	made, err := changed(tx.ExecContext(ctx, `INSERT OR REPLACE INTO setup_code(singleton,digest,until)
 SELECT 1,?,? WHERE NOT EXISTS(SELECT 1 FROM accounts)`, d[:], now.Add(setupLife).Unix()))
	if err != nil {
		return "", err
	}
	if !made {
		return "", errSetupOver
	}
	if err = record(ctx, tx, localActor, "operator.setup_code", ""); err != nil {
		return "", err
	}
	return code[:4] + "-" + code[4:8] + "-" + code[8:], tx.Commit()
}

// SetupMessage is what the terminal prints with a code.
func SetupMessage(code string) string {
	return "Setup code " + code + " (valid for 30 minutes, works once)\nOpen the dashboard and enter it to make the first account."
}

// unclaimed says that the dashboard is on and waits for its first account.
func (s *store) unclaimed(ctx context.Context) (waits bool, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM access WHERE enabled=1) AND NOT EXISTS(SELECT 1 FROM accounts)").Scan(&waits)
	return
}

// spendCode judges a code. An empty answer means that it is good, and it stays so
// until the account is saved. Each wrong one counts, in the transaction that read
// the code.
func (s *store) spendCode(ctx context.Context, code string, now time.Time) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	d := sha256.Sum256([]byte(code))
	var wrong, until int64
	// The write comes first. It takes the lock before anything is read.
	err = tx.QueryRowContext(ctx, "UPDATE setup_code SET wrong=wrong+(digest<>?) WHERE wrong<? RETURNING wrong,until", d[:], setupTries).Scan(&wrong, &until)
	if errors.Is(err, sql.ErrNoRows) || err == nil && until <= now.Unix() {
		return "setup_expired", nil
	}
	if err != nil {
		return "", err
	}
	var right bool
	if err = tx.QueryRowContext(ctx, "SELECT digest=? FROM setup_code", d[:]).Scan(&right); err != nil || right {
		return "", err
	}
	if err = denialAt(ctx, tx, "setup_invalid", now); err != nil {
		return "", err
	}
	return "setup_invalid", tx.Commit()
}

// firstAccount makes the administrator of a new server and signs in.
func (a *authenticator) firstAccount(ctx context.Context, r management.Request, id string) (management.Response, error) {
	var empty management.Response
	if !a.consume(r.Challenge, r.Proof) {
		return a.deny(ctx, "csrf"), nil
	}
	in, ok := management.ParseAccount(r.Body)
	if !ok || len(r.Password) == 0 {
		return a.deny(ctx, "invalid"), nil
	}
	person, err := Account{Name: in.Name, Email: in.Email, TimeZone: in.TimeZone, Role: RoleAdministrator}.clean()
	if err == nil {
		err = checkPassword(r.Password)
	}
	if err != nil {
		return a.accountRefusal(ctx, err)
	}
	if waits, err := a.s.unclaimed(ctx); err != nil {
		return empty, err
	} else if !waits {
		return a.deny(ctx, "setup_invalid"), nil
	}
	if code, err := a.s.spendCode(ctx, in.SetupCode, a.now()); err != nil {
		return empty, err
	} else if code == "setup_invalid" {
		return management.Response{Code: code}, nil // It is counted already.
	} else if code != "" {
		return a.deny(ctx, code), nil
	}
	if !a.hashing.TryLock() {
		res := a.deny(ctx, "busy")
		res.Retry = 1
		return res, nil
	}
	defer a.hashing.Unlock()
	salt, verifier, err := passwordFor(ctx, r.Password, a.hash)
	if err != nil {
		return empty, err
	}
	defer clear(verifier)
	if a.authority() != r.Host {
		return a.deny(ctx, "origin"), nil
	}
	now := a.now()
	tx, err := a.s.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	// Only one request can take the code away, and only that one gets the account.
	d := sha256.Sum256([]byte(in.SetupCode))
	mine, err := changed(tx.ExecContext(ctx, `DELETE FROM setup_code WHERE digest=? AND until>? AND wrong<?
 AND EXISTS(SELECT 1 FROM access WHERE enabled=1) AND NOT EXISTS(SELECT 1 FROM accounts)`, d[:], now.Unix(), setupTries))
	if err != nil {
		return empty, err
	}
	if !mine {
		return a.deny(ctx, "setup_invalid"), nil
	}
	person.ID = uuid.NewString()
	if err = insertAccount(ctx, tx, person, salt, verifier); err != nil {
		return empty, err
	}
	if err = accountEvent(ctx, tx, person.ID, "account.first", person.ID, "success"); err != nil {
		return empty, err
	}
	return a.openSession(ctx, tx, r, person.ID, id, now, nil)
}
