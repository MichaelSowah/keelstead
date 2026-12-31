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
	// enrollments holds the keys for two-factor login nobody confirmed yet.
	enrollments map[[32]byte]enrollment
	// logReads admits one log read at a time across all sessions.
	logReads sync.Mutex
	// export is the one export of logs in progress.
	exportsMu      sync.Mutex
	export         *logExport
	watchingDrafts bool
	// lookups counts the registry lookups in progress.
	lookups atomic.Int32
	// checks are the times of the last checks of an upstream.
	checks []time.Time
}

func (q *Queue) Management(authority func() string) management.Handler {
	a := &authenticator{queue: q, s: q.store, authority: authority, now: time.Now, hash: isolatedHash}
	return a.handle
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
	read := management.FilesRead(r.Action) || r.Action == "credentials" || management.CatalogueRead(r.Action) || management.RoutingRead(r.Action) || r.Action == management.ProtectionRead || r.Action == management.CacheRead || r.Action == management.CloudflareRead || r.Action == "rollback_preview" || r.Action == "commands" || r.Action == "folders" || management.CronRead(r.Action) || management.CIRead(r.Action) || r.Action == management.SFTPRead || r.Action == "environments" || r.Action == "environment" || r.Action == "release" || r.Action == "sources" || r.Action == "candidate" || r.Action == "ci" || r.Action == "releases" || r.Action == "recent_releases" || r.Action == "domains" || r.Action == "databases" || r.Action == "backups" || r.Action == "settings" || r.Action == "processes" || r.Action == "staging" || r.Action == "server" || r.Action == "server_history" || r.Action == "services" || r.Action == "server_backups" || r.Action == "storage" || r.Action == "audit" || r.Action == "server_settings" || r.Action == "logs" || r.Action == "job" || r.Action == "jobs" || r.Action == "activity"
	if host == "" || r.Host != host || ((!read && r.Action != "session" && r.Action != "invalid" || r.Origin != "") && r.Origin != "https://"+host) {
		res := a.deny(ctx, "origin")
		res.ID = id
		return res
	}
	var res management.Response
	var err error
	deploy := r.Action == "env-set_lookup" || r.Action == "env-set_cancel" || management.DeploymentAction(strings.TrimSuffix(r.Action, "_preview"))
	action := r.Action == management.Disk || management.FilesAction(r.Action) || r.Action == "export_preview" || r.Action == "export_start" || r.Action == "export_page" || r.Action == "job_cancel" || r.Action == "reauth" || r.Action == "image_lookup" || r.Action == management.UpstreamCheckAction || r.Action == management.RoutingSaveAction || management.LogAction(r.Action) || management.DirectCronAction(r.Action) || management.DirectCIAction(r.Action) || management.DirectSFTPAction(r.Action) || r.Action == "preview_open" || r.Action == "preview_address" || r.Action == management.WordPressLogin || deploy || r.Action == "register" || r.Action == "register_preview" || r.Action == "rollback" || r.Action == "rollback_preview"
	if !action && (len(r.Body) != 0 || r.Action != "backup" && (r.Key != "" || r.Action != "release" && r.Action != "routing_version" && r.Revision != nil || !read && (r.Target != "" || r.Cursor != ""))) || r.Action != "cron_runs" && r.Action != "retention" && r.Action != "jobs" && r.Action != "server_history" && r.Action != "logs" && r.Action != "staging" && r.Action != "settings" && r.Action != "processes" && r.Action != management.Disk && r.View != "" {
		r.Action = "invalid"
	}
	if len(r.Code) != 0 && r.Action != "login" && r.Action != "reauth" && r.Action != "two_factor_confirm" && r.Action != "two_factor_off" {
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
		case "export_preview", "export_start", "export_page":
			res, err = a.dashboardExport(ctx, r)
		case "image_lookup":
			res, err = a.lookupImage(ctx, r)
		case management.UpstreamCheckAction:
			res, err = a.checkUpstream(ctx, r)
		case management.RoutingSaveAction:
			res, err = a.saveRouting(ctx, r)
		case management.LogSearch, management.LogExport, management.LogExportPage, management.LogExportStop:
			res, err = a.siteLogs(ctx, r)
		case management.CronRunNow, management.CronStop, management.CachePurge:
			res, err = a.cronNow(ctx, r)
		case management.CIAddKey, management.CIDiscardKey, management.CIStopKey, management.CISetAddress, management.CICommandsOff:
			res, err = a.ciNow(ctx, r)
		case management.EditSFTP, management.StopSFTP, management.RemoveSFTP:
			res, err = a.sftpNow(ctx, r)
		case "preview_open", "preview_address":
			res, err = a.previewRequest(ctx, r, id)
		case management.WordPressLogin:
			res, err = a.wordpressLogin(ctx, r, id)
		case "job_cancel":
			res, err = a.cancelJob(ctx, r)
		case "backup":
			res, err = a.submitBackup(ctx, r)
		case management.Disk:
			res, err = a.diskNow(ctx, r)
		case management.UploadBegin, management.UploadPiece, management.UploadFinish, management.UploadCancel, management.CheckBegin, management.CheckStop, management.CommitsLookup, management.PHPInstall, management.WordPressLook, management.WordPressSearch:
			res, err = a.filesNow(ctx, r)
		case management.WordPressRead, "access", "files", "upload", "check", "credentials", "commands", "folders", "cron", "cron_runs", "catalogue", "host_catalogue", "retention", "backup_capacity", "environments", "environment", "release", "candidate", "ci", "sources", "releases", "recent_releases", "domains", "databases", "backups", "settings", "processes", "staging", "server", "server_history", "services", "server_backups", "storage", "audit", "server_settings", "logs", "job", "jobs", "activity", "routing", "routing_version", management.ProtectionRead, management.CacheRead, management.CloudflareRead, management.CIAccessRead, management.CIKeysRead, management.SFTPRead:
			res, err = a.read(ctx, r)
		case "session":
			res, err = a.session(ctx, r, false, id)
		case "reauth":
			res, err = a.reauth(ctx, r, id)
		case "login":
			res, err = a.login(ctx, r, id)
		case "two_factor_enroll", "two_factor_confirm", "two_factor_off":
			res, err = a.twoFactor(ctx, r, id)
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

// asksCode says whether this request needs a code while two-factor login is
// on. Confirming an action asks for one only if the action does.
func asksCode(r management.Request) bool {
	return r.Action == "login" || r.Action == "two_factor_off" || r.Action == "reauth" && (len(r.Code) != 0 || management.CodeWhileOn(r.Verification.Operation))
}

// login checks the password, and the code where one is needed, for signing in
// and for everything that asks for them again in a session.
func (a *authenticator) login(ctx context.Context, r management.Request, id string) (management.Response, error) {
	var empty management.Response
	if r.Action == "login" && !a.consume(r.Challenge, r.Proof) {
		return a.deny(ctx, "csrf"), nil
	}
	if len(r.Password) == 0 || len(r.Password) > MaxPassword || len(r.Code) != 0 && !validCode(r.Code) {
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
	f, err := a.s.factor(ctx, a.s.db)
	if err != nil {
		return empty, err
	}
	switch {
	case f.on && r.Action == "two_factor_enroll":
		return a.deny(ctx, "two_factor_on"), nil
	case !f.on && r.Action == "two_factor_off":
		return a.deny(ctx, "two_factor_off"), nil
	}
	// A code that arrives while two-factor login is off is ignored.
	coded := f.on && asksCode(r)
	if coded {
		if len(r.Code) == 0 {
			return a.deny(ctx, "code_required"), nil
		}
		wait, e := a.factorWait(ctx, f)
		if e != nil {
			return empty, e
		}
		if wait > 0 {
			// Not "throttled": the page has to say why this wait is so long.
			res := a.deny(ctx, "code_throttled")
			res.Retry = wait
			return res, nil
		}
	}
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
		if r.Action != "login" {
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
	tx, err := a.s.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	// Take the write lock before reading the second factor. Two requests with
	// the same code then follow each other, and the second one sees the first.
	changed, err := tx.ExecContext(ctx, "UPDATE operator SET retry=retry WHERE enabled=1 AND generation=?", generation)
	if err != nil {
		return empty, err
	}
	if n, e := changed.RowsAffected(); e != nil || n != 1 {
		return empty, errors.New("credentials changed")
	}
	before := f.on
	if f, err = a.s.factor(ctx, tx); err != nil {
		return empty, err
	}
	if f.on != before {
		return empty, errors.New("second factor changed")
	}
	reason, blocked := "login", int64(0)
	if r.Action != "login" {
		reason = "reauth_denied"
	}
	denial := reason
	if coded {
		var verdict codeVerdict
		if verdict, blocked, err = a.checkCode(ctx, tx, f, actor, r, correct, now); err != nil {
			return empty, err
		}
		if correct && (verdict == codeSpent || verdict == codeAhead) {
			return a.spentCode(ctx, verdict, f.step, now), nil
		}
		if correct && verdict != codeFresh {
			correct, denial = false, "two_factor_denied"
		}
	}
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
	res, err := tx.ExecContext(ctx, "UPDATE operator SET failures=?,last_failure=?,retry=? WHERE enabled=1 AND generation=?", failures, last, retry, generation)
	if err != nil {
		return empty, err
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return empty, errors.New("credentials changed")
	}
	if !correct {
		// A wrong password and a wrong code give the same answer. Only the
		// longer wait after several codes differs, and the operator needs it.
		if err = denialAt(ctx, tx, denial, now); err != nil {
			return empty, err
		}
		return management.Response{Code: reason, Retry: int(max(retry-last, blocked) / 1000)}, tx.Commit()
	}
	switch r.Action {
	case "reauth":
		return a.authorize(ctx, tx, r, generation, coded, actor, id, now)
	case "two_factor_enroll":
		return a.enroll(ctx, tx, r, generation, now)
	case "two_factor_off":
		return a.dropFactor(ctx, tx, r, actor, id, now)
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
	out := management.Response{Code: "login_ok", Token: value, Proof: a.proof("session", value), Expiry: now.Add(idleLife).Unix()}
	if f.on {
		// What checkCode just moved from wrong to shown.
		f.shown, f.shownAt = f.wrong, f.wrongAt
		out.Warning = f.warning()
	}
	return out, tx.Commit()
}

func (a *authenticator) session(ctx context.Context, r management.Request, logout bool, id string) (management.Response, error) {
	var empty management.Response
	d := digest(r.Session)
	actor, expiry, err := a.authenticated(ctx, d, !logout)
	anonymous := errors.Is(err, sql.ErrNoRows)
	if anonymous && logout {
		return a.deny(ctx, "session"), nil
	}
	if err != nil && !anonymous {
		return empty, err
	}
	f, err := a.s.factor(ctx, a.s.db)
	if err != nil {
		return empty, err
	}
	if anonymous {
		a.s.denied.addAt("anonymous", a.now())
		res := a.issue()
		// The page has to show the field for the code before anyone signs in.
		res.TwoFactor = f.on
		return res, nil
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
		a.dropReviewLocked(d)
		a.closePreviewsLocked(d)
		a.forgetEnrollmentLocked(d)
		a.mu.Unlock()
		return management.Response{Code: "logout_ok"}, tx.Commit()
	}
	return management.Response{Code: "authenticated", Proof: proof, Expiry: expiry, TwoFactor: f.on, Warning: f.warning()}, nil
}

func (a *authenticator) authenticated(ctx context.Context, d [32]byte, touch bool) (string, int64, error) {
	var issued, seen int64
	var actor string
	now := a.now().Unix()
	err := a.s.db.QueryRowContext(ctx, `SELECT issued,seen,id FROM sessions CROSS JOIN operator WHERE digest=? AND enabled=1 AND issued>? AND seen>?`, d[:], now-int64(maxLife.Seconds()), now-int64(idleLife.Seconds())).Scan(&issued, &seen, &actor)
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
