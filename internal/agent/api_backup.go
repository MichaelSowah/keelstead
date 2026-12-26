// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// Keep attribution and the terminal answer independently of job and audit
// retention. Neither keys in the clear nor sessions are needed for dispatch.
const apiBackupSchema = `
CREATE TABLE IF NOT EXISTS api_backups(
 actor TEXT NOT NULL, key_hash BLOB NOT NULL, job TEXT NOT NULL UNIQUE,
 generation INTEGER NOT NULL, server TEXT NOT NULL, inventory TEXT NOT NULL,
 environment TEXT NOT NULL, domain TEXT NOT NULL, revision INTEGER NOT NULL,
 fingerprint BLOB NOT NULL, accepted INTEGER NOT NULL, state TEXT NOT NULL,
 PRIMARY KEY(actor,key_hash)
) STRICT;
CREATE INDEX IF NOT EXISTS api_recent ON api_backups(environment,accepted);
CREATE INDEX IF NOT EXISTS api_pending ON api_backups(state);
CREATE TRIGGER IF NOT EXISTS api_progress AFTER UPDATE OF state ON requests
 WHEN NEW.actor<>'local-root' AND NEW.operation='backup' BEGIN
 UPDATE api_backups SET state=NEW.state WHERE job=NEW.id AND actor=NEW.actor;
END;
CREATE TRIGGER IF NOT EXISTS api_withdraw AFTER UPDATE OF generation ON operator
 WHEN NEW.generation<>OLD.generation BEGIN
 UPDATE requests SET state='cancelled',result='operator access revoked',step='done',
 finished=strftime('%Y-%m-%dT%H:%M:%fZ','now'),payload=NULL
 WHERE actor=OLD.id AND operation='backup' AND state IN ('queued','waiting','incompatible');
 DELETE FROM dispatch_block WHERE request_id IN (SELECT job FROM api_backups WHERE actor=OLD.id AND state='cancelled');
END;
`

var ErrRevision = errors.New("environment revision changed")

type backupHost interface {
	ManagementBackup(context.Context, string, int64) (string, Binding, error)
	ManagementTarget(context.Context, string, string, string, string) error
}

func (a *authenticator) retryBackup(ctx context.Context, h backupHost, r management.Request, actor string, key []byte) (management.Response, error) {
	var job, server, inv, env, domain, state string
	var revision int64
	var fp []byte
	err := a.s.db.QueryRowContext(ctx, `SELECT job,server,inventory,environment,domain,revision,fingerprint,state
 FROM api_backups WHERE actor=? AND key_hash=?`, actor, key).Scan(&job, &server, &inv, &env, &domain, &revision, &fp, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return management.Response{}, nil
	}
	if err != nil {
		return management.Response{}, err
	}
	if r.Target != env || *r.Revision != revision {
		return a.deny(ctx, "conflict"), nil
	}
	input := Request{ID: job, Operation: "backup", Domain: domain, ExpectedRevision: revision}
	data, _ := json.Marshal(input)
	if domain == "" || input.Validate() != nil || !hmac.Equal(fp, a.s.fingerprint(actor, env, data)) {
		return management.Response{}, errors.New("unverified retry")
	}
	if err = h.ManagementTarget(ctx, server, inv, env, domain); errors.Is(err, site.ErrMissing) {
		return a.deny(ctx, "not_found"), nil
	} else if err != nil {
		return management.Response{}, err
	}
	current, _, err := a.authenticated(ctx, digest(r.Session), false)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (current != actor || a.authority() != r.Host) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return management.Response{}, err
	}
	state, _ = resultCodes(state)
	return management.Response{Code: "replayed", Submission: &management.Submission{JobID: job, State: state}}, nil
}

func (a *authenticator) submitBackup(ctx context.Context, r management.Request) (management.Response, error) {
	var empty management.Response
	d := digest(r.Session)
	actor, _, err := a.authenticated(ctx, d, true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if !backup.ValidID(actor) {
		return a.deny(ctx, "session"), nil
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	if !backup.ValidID(r.Target) || !backup.ValidID(r.Key) || r.Revision == nil || *r.Revision < 0 || r.Cursor != "" || len(r.Password) != 0 {
		return a.deny(ctx, "invalid"), nil
	}
	q := a.queue
	h, ok := q.host.(backupHost)
	if !ok {
		return empty, errors.New("backup host unavailable")
	}
	key := a.s.mac("api/idempotency/"+actor, []byte(r.Key))
	if res, e := a.retryBackup(ctx, h, r, actor, key); e != nil || res.Code != "" {
		return res, e
	}
	// Resolve by UUID, never by browser-supplied domain. No host writer or
	// dispatcher mutex is held during inventory and filesystem checks.
	domain, b, bindErr := h.ManagementBackup(ctx, r.Target, *r.Revision)
	res, err := a.acceptBackup(ctx, r, d, actor, key, domain, b, bindErr)
	if errors.Is(err, errParallelRetry) {
		return a.retryBackup(ctx, h, r, actor, key)
	}
	return res, err
}

var errParallelRetry = errors.New("another caller accepted this request")

func (a *authenticator) acceptBackup(ctx context.Context, r management.Request, d [32]byte, actor string, key []byte, domain string, b Binding, bindErr error) (management.Response, error) {
	var empty management.Response
	q := a.queue
	if !q.lockForRead(ctx) {
		return empty, errors.New("dispatcher busy")
	}
	defer q.mu.Unlock()
	if q.stopping {
		return empty, errors.New("agent stopping")
	}
	tx, err := a.s.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	now := a.now().Unix()
	var generation int64
	err = tx.QueryRowContext(ctx, `SELECT generation FROM operator CROSS JOIN sessions
 WHERE id=? AND enabled=1 AND digest=? AND issued>? AND seen>?`, actor, d[:], now-int64(maxLife.Seconds()), now-int64(idleLife.Seconds())).Scan(&generation)
	if errors.Is(err, sql.ErrNoRows) || a.authority() != r.Host {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	// Another submission may have committed while this caller resolved the site.
	var duplicate bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM api_backups WHERE actor=? AND key_hash=?)", actor, key).Scan(&duplicate); err != nil {
		return empty, err
	}
	if duplicate {
		if err = tx.Rollback(); err != nil {
			return empty, err
		}
		return management.Response{}, errParallelRetry
	}
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM api_actions WHERE actor=? AND key_hash=?)", actor, a.s.mac("actions/key/"+actor, []byte(r.Key))).Scan(&duplicate); err != nil {
		return empty, err
	}
	if duplicate {
		return a.deny(ctx, "conflict"), nil
	}
	switch {
	case errors.Is(bindErr, site.ErrMissing):
		return a.deny(ctx, "not_found"), nil
	case errors.Is(bindErr, ErrRevision):
		return a.deny(ctx, "stale_revision"), nil
	case errors.Is(bindErr, backup.ErrSpace):
		return a.deny(ctx, "insufficient_storage"), nil
	case errors.Is(bindErr, Refusal("database_incomplete")):
		return a.deny(ctx, "database_incomplete"), nil
	case bindErr != nil:
		return empty, bindErr
	}
	if domain == "" || b.Environment != r.Target || !backup.ValidID(b.Server) || !backup.ValidID(b.Inventory) || b.StageID != "" {
		return empty, errors.New("invalid backup binding")
	}
	if res, e := a.captureLimit(ctx, tx, r.Target, now); e != nil || res.Code != "" {
		return res, e
	}
	input := Request{ID: uuid.NewString(), Operation: "backup", Domain: domain, ExpectedRevision: *r.Revision}
	if err = input.Validate(); err != nil {
		return empty, err
	}
	data, _ := json.Marshal(input)
	fp := a.s.fingerprint(actor, b.Environment, data)
	if _, err = tx.ExecContext(ctx, `INSERT INTO api_backups(actor,key_hash,job,generation,server,inventory,environment,domain,revision,fingerprint,accepted,state)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,'queued')`, actor, key, input.ID, generation, b.Server, b.Inventory, b.Environment, domain, *r.Revision, fp, now); err != nil {
		return empty, err
	}
	if err = a.s.insert(ctx, tx, actor, input, b, data); err != nil {
		return empty, err
	}
	if err = tx.Commit(); err != nil {
		return empty, err
	}
	q.notify()
	return management.Response{Code: "accepted", Submission: &management.Submission{JobID: input.ID, State: "queued"}}, nil
}

// Runs under the host writer. SQLite orders this transition against the
// generation change and cancellation performed by the root CLI.
func (s *store) startJob(j Job) (bool, error) {
	result, err := s.db.Exec(`UPDATE requests SET state='running',step=?,started=?
 WHERE id=? AND state='waiting' AND (actor='local-root' OR EXISTS(
 SELECT 1 FROM api_backups a JOIN operator o ON o.id=a.actor AND o.enabled=1 AND o.generation=a.generation
 WHERE requests.operation='backup' AND a.job=requests.id AND a.actor=requests.actor AND a.fingerprint=requests.fingerprint) OR EXISTS(
 SELECT 1 FROM api_actions a JOIN operator o ON o.id=a.actor AND o.enabled=1 AND o.generation=a.generation
 WHERE a.job=requests.id AND a.actor=requests.actor AND a.operation=requests.operation AND a.fingerprint=requests.fingerprint AND a.state='waiting'))`, j.Operation, j.Started, j.ID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// An offline-capable admin command can commit on a different connection.
// Withdraw a cancelled ticket promptly even if the host writer is busy.
func (s *store) watchAdmission(ctx context.Context, id string, cancel context.CancelFunc) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			var state string
			if err := s.db.QueryRowContext(ctx, "SELECT state FROM requests WHERE id=?", id).Scan(&state); err != nil {
				continue
			}
			if state == "cancelled" {
				cancel()
			}
			if state != "waiting" {
				return
			}
		}
	}
}

type yieldCheckKey struct{}

// CanYieldToRollback rechecks the waiting request after host preflight. Direct
// CLI calls use the existing root authorization and have no queue record.
func CanYieldToRollback(ctx context.Context) bool {
	check, ok := ctx.Value(yieldCheckKey{}).(func() bool)
	return ctx.Err() == nil && (!ok || check())
}

func (s *store) waitingRollback(ctx context.Context, j Job) bool {
	var allowed bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(
        SELECT 1 FROM requests r JOIN api_actions a ON r.id=a.job
        JOIN operator o ON o.id=a.actor AND o.generation=a.generation
        WHERE r.id=? AND r.actor=? AND a.actor=r.actor AND o.enabled=1
          AND a.fingerprint=r.fingerprint AND r.state='waiting' AND a.state='waiting'
          AND a.operation='rollback' AND r.operation=a.operation)`, j.ID, j.Actor).Scan(&allowed)
	return err == nil && allowed
}

// Count both admission paths, including published sets still sending.
// A host action uses the server UUID. It covers every live environment.
func captureCounts(ctx context.Context, tx *sql.Tx, target string) (int, int, sql.NullInt64, error) {
	var active, same int
	var last sql.NullInt64
	e := tx.QueryRowContext(ctx, `WITH captures AS (
 SELECT environment,0 AS whole FROM api_backups WHERE state IN `+unfinishedStates+` UNION ALL
 SELECT environment,operation='host-backup' FROM api_actions
 WHERE state IN `+unfinishedStates+` AND operation IN (`+captureOps+`))
 SELECT count(*), count(*) FILTER(WHERE whole OR environment=?1),
 (SELECT max(last) FROM (
  SELECT max(accepted) AS last FROM api_backups WHERE environment=?1
  UNION ALL SELECT max(accepted) FROM api_actions WHERE environment=?1 AND operation IN (`+captureOps+`)))
 FROM captures`, target).Scan(&active, &same, &last)
	return active, same, last, e
}

func (a *authenticator) captureLimit(ctx context.Context, tx *sql.Tx, target string, now int64) (management.Response, error) {
	var empty management.Response
	active, same, last, err := captureCounts(ctx, tx, target)
	if err != nil {
		return empty, err
	}
	if active >= 2 || same > 0 {
		return a.deny(ctx, "backup_limit"), nil
	}
	if last.Valid && last.Int64+900 > now {
		res := a.deny(ctx, "backup_limit")
		res.Retry = min(900, int(last.Int64+900-now))
		return res, nil
	}
	return empty, nil
}
