// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
)

const (
	idleLife       = 30 * time.Minute
	maxLife        = 12 * time.Hour
	challengeLife  = 5 * time.Minute
	challengeLimit = 256
)

type challenge struct {
	digest [32]byte
	until  time.Time
}
type authenticator struct {
	s          *store
	queue      *Queue
	authority  func() string
	now        func() time.Time
	hash       hasher
	hashing    sync.Mutex
	mu         sync.Mutex
	challenges []challenge
	reviews    map[[32]byte]reviewedAction
	grants     map[[32]byte]verificationGrant
	previews   previews
	// logReads admits one log read at a time across all sessions.
	logReads       sync.Mutex
	watchingDrafts bool
	// lookups counts the registry lookups in progress.
	lookups atomic.Int32
}

// Management answers the API, and hands out the parts of prepared files.
func (q *Queue) Management(authority func() string) (management.Handler, management.PartHandler) {
	a := &authenticator{queue: q, s: q.store, authority: authority, now: time.Now, hash: isolatedHash}
	return a.handle, a.exportPart
}
func token() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func digest(s string) [32]byte { return sha256.Sum256([]byte(s)) }
func (a *authenticator) proof(kind, value string) string {
	return base64.RawURLEncoding.EncodeToString(a.s.mac("csrf/"+kind, []byte(value)))
}

func (a *authenticator) issue() management.Response {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	for len(a.challenges) > 0 && (len(a.challenges) >= challengeLimit || !a.challenges[0].until.After(now)) {
		a.challenges = a.challenges[1:]
	}
	id := token()
	c := challenge{digest(id), now.Add(challengeLife)}
	a.challenges = append(a.challenges, c)
	return management.Response{Code: "challenge", Challenge: id, Proof: a.proof("challenge", id), Expiry: c.until.Unix()}
}
func (a *authenticator) consume(id, proof string) bool {
	if !hmac.Equal([]byte(proof), []byte(a.proof("challenge", id))) {
		return false
	}
	d := digest(id)
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, c := range a.challenges {
		if c.digest == d {
			a.challenges = append(a.challenges[:i], a.challenges[i+1:]...)
			return c.until.After(a.now())
		}
	}
	return false
}

func (a *authenticator) deny(ctx context.Context, reason string) management.Response {
	a.s.denied.addAt(reason, a.now())
	return management.Response{Code: reason}
}

func (a *authenticator) handle(ctx context.Context, r management.Request) management.Response {
	id := uuid.NewString()
	if r.Action == "preview_check" {
		res, err := a.previewVisit(ctx, r)
		if err != nil {
			res = a.deny(ctx, "unavailable")
		}
		res.ID = id
		return res
	}
	host := a.authority()
	read := management.CatalogueRead(r.Action) || r.Action == "rollback_preview" || r.Action == "environments" || r.Action == "environment" || r.Action == "release" || r.Action == "sources" || r.Action == "candidate" || r.Action == "ci" || r.Action == "releases" || r.Action == "recent_releases" || r.Action == "domains" || r.Action == "databases" || r.Action == "backups" || r.Action == "settings" || r.Action == "processes" || r.Action == "staging" || r.Action == "server" || r.Action == "server_history" || r.Action == "services" || r.Action == "server_backups" || r.Action == "storage" || r.Action == "audit" || r.Action == "server_settings" || r.Action == "logs" || r.Action == "job" || r.Action == "jobs" || r.Action == "activity"
	if host == "" || r.Host != host || ((!read && r.Action != "session" && r.Action != "invalid" || r.Origin != "") && r.Origin != "https://"+host) {
		res := a.deny(ctx, "origin")
		res.ID = id
		return res
	}
	var res management.Response
	var err error
	deploy := r.Action == "env-set_lookup" || r.Action == "env-set_cancel" || management.DeploymentAction(strings.TrimSuffix(r.Action, "_preview"))
	action := r.Action == "database_done" || r.Action == "database_stop" || r.Action == "export_preview" || r.Action == "export_start" || r.Action == "export_page" || r.Action == "job_cancel" || r.Action == "reauth" || r.Action == "image_lookup" || r.Action == "preview_open" || r.Action == "preview_address" || deploy || r.Action == "register" || r.Action == "register_preview" || r.Action == "rollback" || r.Action == "rollback_preview"
	if !action && (len(r.Body) != 0 || r.Action != "backup" && (r.Key != "" || r.Action != "release" && r.Revision != nil || !read && (r.Target != "" || r.Cursor != ""))) || r.Action != "retention" && r.Action != "jobs" && r.Action != "server_history" && r.Action != "logs" && r.Action != "staging" && r.Action != "settings" && r.Action != "processes" && r.View != "" {
		r.Action = "invalid"
	}
	if deploy {
		res, err = a.handleDeployment(ctx, r)
	} else {
		switch r.Action {
		case "invalid_post":
			_, _, err = a.authenticated(ctx, digest(r.Session), false)
			if errors.Is(err, sql.ErrNoRows) {
				err = nil
				res = a.deny(ctx, "session")
			} else if err == nil {
				res = a.deny(ctx, "invalid")
			}
		case "register", "register_preview", "rollback", "rollback_preview":
			res, err = a.handleAction(ctx, r)
		case "database_done", "database_stop":
			res, err = a.closeExport(ctx, r)
		case "export_preview", "export_start", "export_page":
			res, err = a.dashboardExport(ctx, r)
		case "image_lookup":
			res, err = a.lookupImage(ctx, r)
		case "preview_open", "preview_address":
			res, err = a.previewRequest(ctx, r, id)
		case "job_cancel":
			res, err = a.cancelJob(ctx, r)
		case "backup":
			res, err = a.submitBackup(ctx, r)
		case "catalogue", "host_catalogue", "retention", "backup_capacity", "environments", "environment", "release", "candidate", "ci", "sources", "releases", "recent_releases", "domains", "databases", "backups", "settings", "processes", "staging", "server", "server_history", "services", "server_backups", "storage", "audit", "server_settings", "logs", "job", "jobs", "activity":
			res, err = a.read(ctx, r)
		case "session":
			res, err = a.session(ctx, r, false, id)
		case "reauth":
			res, err = a.reauth(ctx, r, id)
		case "login":
			res, err = a.login(ctx, r, id)
		case "logout":
			res, err = a.session(ctx, r, true, id)
		default:
			res = a.deny(ctx, "invalid")
		}
	}
	if err != nil {
		res = a.deny(ctx, "unavailable")
	}
	res.ID = id
	return res
}

func (a *authenticator) login(ctx context.Context, r management.Request, id string) (management.Response, error) {
	var empty management.Response
	if r.Action != "reauth" && !a.consume(r.Challenge, r.Proof) {
		return a.deny(ctx, "csrf"), nil
	}
	if len(r.Password) == 0 || len(r.Password) > MaxPassword {
		return a.deny(ctx, "invalid"), nil
	}
	if !a.hashing.TryLock() {
		res := a.deny(ctx, "busy")
		res.Retry = 1
		return res, nil
	}
	defer a.hashing.Unlock()
	var actor string
	var generation, failures, last, retry int64
	var salt, verifier []byte
	err := a.s.db.QueryRowContext(ctx, `SELECT id,generation,salt,verifier,failures,last_failure,retry FROM operator WHERE enabled=1`).Scan(&actor, &generation, &salt, &verifier, &failures, &last, &retry)
	if err != nil {
		return empty, err
	}
	defer clear(verifier)
	stamp := a.now().UnixMilli()
	if retry > stamp+30000 {
		// Persist the shortened deadline exactly once across restarts.
		retry = stamp + 30000
		if _, err = a.s.db.ExecContext(ctx, "UPDATE operator SET retry=?,last_failure=? WHERE generation=? AND retry>?", retry, stamp, generation, retry); err != nil {
			return empty, err
		}
	}
	if wait := retry - stamp; wait > 0 {
		reason := "throttled"
		if r.Action == "reauth" {
			reason = "reauth_throttled"
		}
		res := a.deny(ctx, reason)
		res.Code = "throttled"
		res.Retry = int(min(30, (wait+999)/1000))
		return res, nil
	}
	// Hold neither a transaction nor the host writer while deriving the key.
	got, err := a.hash(ctx, salt, r.Password)
	if err != nil {
		return empty, err
	}
	defer clear(got)
	if a.authority() != r.Host {
		return a.deny(ctx, "origin"), nil
	}
	now := a.now()
	correct := hmac.Equal(got, verifier)
	if correct {
		failures, last, retry = 0, 0, 0
	} else {
		if now.UnixMilli()-last >= int64((5*time.Minute)/time.Millisecond) {
			failures = 0
		}
		failures = min(failures+1, 6)
		last = now.UnixMilli()
		retry = last + min(int64(30), int64(1)<<(failures-1))*1000
	}
	tx, err := a.s.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE operator SET failures=?,last_failure=?,retry=? WHERE enabled=1 AND generation=?", failures, last, retry, generation)
	if err != nil {
		return empty, err
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return empty, errors.New("credentials changed")
	}
	if !correct {
		code := "login"
		if r.Action == "reauth" {
			code = "reauth_denied"
		}
		if err = denialAt(ctx, tx, code, now); err != nil {
			return empty, err
		}
		return management.Response{Code: code, Retry: int((retry - last) / 1000)}, tx.Commit()
	}
	if r.Action == "reauth" {
		return a.authorize(ctx, tx, r, generation, actor, id, now)
	}
	value := token()
	d := digest(value)
	if _, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE issued<=? OR seen<=?", now.Add(-maxLife).Unix(), now.Add(-idleLife).Unix()); err != nil {
		return empty, err
	}
	if r.Session != "" {
		old := digest(r.Session)
		if _, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE digest=?", old[:]); err != nil {
			return empty, err
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO sessions VALUES(?,?,?)", d[:], now.Unix(), now.Unix()); err != nil {
		return empty, err
	}
	if err = record(ctx, tx, actor, "session.login", id); err != nil {
		return empty, err
	}
	return management.Response{Code: "login_ok", Token: value, Proof: a.proof("session", value), Expiry: now.Add(idleLife).Unix()}, tx.Commit()
}

func (a *authenticator) session(ctx context.Context, r management.Request, logout bool, id string) (management.Response, error) {
	var empty management.Response
	d := digest(r.Session)
	actor, expiry, err := a.authenticated(ctx, d, !logout)
	if errors.Is(err, sql.ErrNoRows) {
		if logout {
			return a.deny(ctx, "session"), nil
		}
		a.s.denied.addAt("anonymous", a.now())
		return a.issue(), nil
	}
	if err != nil {
		return empty, err
	}
	proof := a.proof("session", r.Session)
	if logout {
		if !hmac.Equal([]byte(proof), []byte(r.Proof)) {
			return a.deny(ctx, "csrf"), nil
		}
		tx, err := a.s.db.BeginTx(ctx, nil)
		if err != nil {
			return empty, err
		}
		defer tx.Rollback()
		res, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE digest=?", d[:])
		if err != nil {
			return empty, err
		}
		if n, e := res.RowsAffected(); e != nil || n != 1 {
			return empty, errors.New("session changed")
		}
		if err = record(ctx, tx, actor, "session.logout", id); err != nil {
			return empty, err
		}
		a.mu.Lock()
		a.forgetGrantLocked(d, a.now())
		delete(a.reviews, d)
		a.closePreviewsLocked(d)
		a.mu.Unlock()
		if err = tx.Commit(); err != nil {
			return empty, err
		}
		a.queue.endSession(d)
		return management.Response{Code: "logout_ok"}, nil
	}
	return management.Response{Code: "authenticated", Proof: proof, Expiry: expiry}, nil
}

// session finds a session that has not ended, without prolonging it.
func (s *store) session(ctx context.Context, d [32]byte, now int64) (issued, seen int64, actor string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT issued,seen,id FROM sessions CROSS JOIN operator WHERE digest=? AND enabled=1 AND issued>? AND seen>?`, d[:], now-int64(maxLife.Seconds()), now-int64(idleLife.Seconds())).Scan(&issued, &seen, &actor)
	return
}

func (a *authenticator) authenticated(ctx context.Context, d [32]byte, touch bool) (string, int64, error) {
	now := a.now().Unix()
	issued, seen, actor, err := a.s.session(ctx, d, now)
	if err != nil {
		return "", 0, err
	}
	if touch && now-seen >= 60 {
		// Concurrent reads coalesce. Never upsert a session after revocation.
		err = a.s.db.QueryRowContext(ctx, "UPDATE sessions SET seen=? WHERE digest=? AND seen<=? RETURNING seen", now, d[:], now-60).Scan(&seen)
		if errors.Is(err, sql.ErrNoRows) {
			err = a.s.db.QueryRowContext(ctx, "SELECT seen FROM sessions WHERE digest=?", d[:]).Scan(&seen)
		}
		if err != nil {
			return "", 0, err
		}
	}

	return actor, min(seen+int64(idleLife.Seconds()), issued+int64(maxLife.Seconds())), nil
}
