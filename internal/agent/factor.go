// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"os"
	"regexp"
	"time"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/vault"
)

const (
	enrollLife = 10 * time.Minute
	// enrollTries is generous for a person and useless for a guess.
	enrollTries = 10
	// The first wrong codes cost only the ordinary delay of a wrong password.
	freeCodes = 4
	firstWait = 15 * time.Minute
	longWait  = time.Hour
	// UpgradeCommand is what a server on an older inventory has to run first.
	UpgradeCommand = "keelstead inventory upgrade --to=31"
)

// factor is the second factor as stored. on is false when there is none, also
// in a queue that has no table for it yet.
type factor struct {
	on, table       bool
	sealed          []byte
	step            int64
	failures, retry int64
	wrong, wrongAt  int64
	shown, shownAt  int64
}

func (s *store) factor(ctx context.Context, q retryReader) (f factor, err error) {
	v, err := s.version(ctx, q)
	if err != nil || v < factorSchemaVersion {
		return f, err
	}
	f.table = true
	err = q.QueryRowContext(ctx, `SELECT secret,step,failures,retry,wrong,wrong_at,shown,shown_at FROM second_factor`).
		Scan(&f.sealed, &f.step, &f.failures, &f.retry, &f.wrong, &f.wrongAt, &f.shown, &f.shownAt)
	if errors.Is(err, sql.ErrNoRows) {
		return f, nil
	}
	f.on = err == nil
	return f, err
}

// The key of the second factor is sealed under a key derived from the host
// key, and bound to the operator it belongs to.
func factorScope(operator string) vault.Scope {
	return vault.Scope{Site: operator, Environment: "two-factor", Name: "secret"}
}

func (s *store) sealFactor(operator string, secret []byte) ([]byte, error) {
	r, err := vault.Seal(s.mac("two-factor", nil), factorScope(operator), secret)
	if err != nil {
		return nil, err
	}
	return json.Marshal(r)
}

func (s *store) openFactor(operator string, sealed []byte) ([]byte, error) {
	var r vault.Record
	if err := json.Unmarshal(sealed, &r); err != nil {
		return nil, errors.New("invalid second factor")
	}
	secret, err := vault.Open(s.mac("two-factor", nil), factorScope(operator), r)
	if err != nil || len(secret) != factorSecret {
		return nil, errors.New("cannot open the second factor")
	}
	return secret, nil
}

// codeDelay is the wait after this many wrong codes in a row.
func codeDelay(failures int64) time.Duration {
	if failures <= freeCodes {
		return 0
	}
	return min(longWait, firstWait<<min(failures-freeCodes-1, 4))
}

// factorWait returns the seconds until the next code may be tried. A deadline
// further away than its own length comes from a clock that was set back. It
// is shortened once, as the delay of the password is.
func (a *authenticator) factorWait(ctx context.Context, f factor) (int, error) {
	now := a.now().UnixMilli()
	if limit := now + codeDelay(f.failures).Milliseconds(); f.retry > limit {
		f.retry = limit
		if _, err := a.s.db.ExecContext(ctx, "UPDATE second_factor SET retry=? WHERE retry>?", limit, limit); err != nil {
			return 0, err
		}
	}
	if f.retry <= now {
		return 0, nil
	}
	return int((f.retry - now + 999) / 1000), nil
}

// checkCode runs in the transaction that signs in or authorizes. It reports
// the verdict and writes what follows from it. A wrong password also passes
// through here with its code, and writes the row as it was: the time of the
// answer must not tell the two apart.
func (a *authenticator) checkCode(ctx context.Context, tx *sql.Tx, f factor, operator string, r management.Request, password bool, now time.Time) (codeVerdict, int64, error) {
	secret, err := a.s.openFactor(operator, f.sealed)
	if err != nil {
		return codeWrong, 0, err
	}
	defer clear(secret)
	verdict, step := judgeCode(secret, r.Code, f.step, now)
	next := f
	switch {
	case password && verdict == codeFresh:
		next.step, next.failures, next.retry = step, 0, 0
		if r.Action == "login" {
			next.shown, next.shownAt, next.wrong, next.wrongAt = f.wrong, f.wrongAt, 0, 0
		}
	case password && verdict == codeWrong:
		next.failures++
		next.retry = now.Add(codeDelay(next.failures)).UnixMilli()
		next.wrong++
		next.wrongAt = now.Unix()
	}
	res, err := tx.ExecContext(ctx, `UPDATE second_factor SET step=?,failures=?,retry=?,wrong=?,wrong_at=?,shown=?,shown_at=? WHERE step=?`,
		next.step, next.failures, next.retry, next.wrong, next.wrongAt, next.shown, next.shownAt, f.step)
	if err != nil {
		return codeWrong, 0, err
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return codeWrong, 0, errors.New("second factor changed")
	}
	return verdict, max(0, next.retry-now.UnixMilli()), nil
}

// spentCode answers a code that was right once. It is no wrong code and does
// not count as one.
func (a *authenticator) spentCode(ctx context.Context, verdict codeVerdict, last int64, now time.Time) management.Response {
	if verdict == codeAhead {
		res := a.deny(ctx, "clock_wrong")
		res.ServerTime = now.Unix()
		return res
	}
	res := a.deny(ctx, "code_used")
	res.Retry = codeWait(last, now)
	return res
}

func (f factor) warning() *management.CodeWarning {
	if f.shown == 0 {
		return nil
	}
	return &management.CodeWarning{Code: "wrong_codes", Count: f.shown, Last: time.Unix(f.shownAt, 0).UTC().Format(time.RFC3339)}
}

func (a *authenticator) upgradeRequired(ctx context.Context) management.Response {
	res := a.deny(ctx, "upgrade_required")
	res.Command = UpgradeCommand
	return res
}

// credentialRefusal is the one rule for credentials of private images, and for
// the tokens of GitHub and Composer hosts: the dashboard may save one, or look
// up or fetch something with one, only while two-factor login is on. An empty
// code allows it.
//
// Call it inside the transaction that accepts the request, so that turning
// two-factor login off cannot slip in between. Rollback, restart, limits,
// backup and CI never ask. The site must stay repairable.
//
// Every job that can write a credential is named "credential-*" or "access-*".
// dropFactor waits for those, and for no others. No terminal command writes one. Taking
// two-factor login away in the terminal, and a restore on a new server, leave
// credentials without it: they stay locked here until it is on again, and
// only the list and removing one keep working. Removing a token of GitHub or a
// Composer host then needs the password alone, and also a code while two-factor
// login is on. See management.CodeWhileOn.
func (a *authenticator) credentialRefusal(ctx context.Context, q retryReader) (management.Response, error) {
	f, err := a.s.factor(ctx, q)
	if err != nil || f.on {
		return management.Response{}, err
	}
	if !f.table {
		if err = a.queue.inventoryReady(ctx); errors.Is(err, errFactorUpgrade) {
			return a.upgradeRequired(ctx), nil
		}
		if err != nil {
			return management.Response{}, err
		}
	}
	return a.deny(ctx, "two_factor_required"), nil
}

// enrollment is a key nobody confirmed yet. It lives in memory only, for one
// session, and ends with the agent.
type enrollment struct {
	secret     []byte
	generation int64
	until      time.Time
	tries      int
}

func (a *authenticator) forgetEnrollmentLocked(d [32]byte) {
	clear(a.enrollments[d].secret)
	delete(a.enrollments, d)
}

// signedIn checks the session and its proof for a request that changes
// something. An empty code means that both are good.
func (a *authenticator) signedIn(ctx context.Context, r management.Request) (management.Response, error) {
	_, _, err := a.authenticated(ctx, digest(r.Session), true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return management.Response{}, err
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	return management.Response{}, nil
}

// liveSession checks inside the transaction that the session did not end while
// the password was hashed. It returns when the session began.
func liveSession(ctx context.Context, tx *sql.Tx, d [32]byte, now time.Time) (issued int64, err error) {
	err = tx.QueryRowContext(ctx, "SELECT issued FROM sessions WHERE digest=? AND issued>? AND seen>?", d[:], now.Add(-maxLife).Unix(), now.Add(-idleLife).Unix()).Scan(&issued)
	return
}

func (a *authenticator) twoFactor(ctx context.Context, r management.Request, id string) (management.Response, error) {
	if res, err := a.signedIn(ctx, r); err != nil || res.Code != "" {
		return res, err
	}
	if err := a.queue.moveQueue(ctx); errors.Is(err, errFactorUpgrade) {
		return a.upgradeRequired(ctx), nil
	} else if err != nil {
		return management.Response{}, err
	}
	switch r.Action {
	case "two_factor_enroll":
		return a.login(ctx, r, id)
	case "two_factor_confirm":
		return a.confirmFactor(ctx, r, id)
	}
	// Name the credentials before asking anything else of the operator. The
	// transaction checks again.
	if f, err := a.s.factor(ctx, a.s.db); err != nil {
		return management.Response{}, err
	} else if f.on {
		if res, err := a.storedCredentials(ctx); err != nil || res.Code != "" {
			return res, err
		}
	}
	return a.login(ctx, r, id)
}

var serverName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,62}$`)

// serverLabel names the server in the authenticator app.
func (a *authenticator) serverLabel(host string) string {
	if name, err := os.Hostname(); err == nil && serverName.MatchString(name) {
		return name
	}
	if name, _, err := net.SplitHostPort(host); err == nil {
		return name
	}
	return host
}

// enroll runs after the password was right. It hands out the new key once.
func (a *authenticator) enroll(ctx context.Context, tx *sql.Tx, r management.Request, generation int64, now time.Time) (management.Response, error) {
	d := digest(r.Session)
	if _, err := liveSession(ctx, tx, d, now); errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	} else if err != nil {
		return management.Response{}, err
	}
	secret := make([]byte, factorSecret)
	if _, err := rand.Read(secret); err != nil {
		return management.Response{}, err
	}
	if err := tx.Commit(); err != nil {
		return management.Response{}, err
	}
	until := now.Add(enrollLife)
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, e := range a.enrollments {
		if k == d || !now.Before(e.until) {
			a.forgetEnrollmentLocked(k)
		}
	}
	if a.enrollments == nil {
		a.enrollments = make(map[[32]byte]enrollment)
	}
	a.enrollments[d] = enrollment{secret: secret, generation: generation, until: until}
	return management.Response{Code: "two_factor_key", ServerTime: now.Unix(), Expiry: until.Unix(),
		Factor: &management.FactorKey{Key: factorKey(secret), Address: factorAddress(secret, a.serverLabel(r.Host))}}, nil
}

// confirmFactor turns two-factor login on. The key, the step of the code that
// proved it and the end of every other session are one write.
func (a *authenticator) confirmFactor(ctx context.Context, r management.Request, id string) (management.Response, error) {
	var empty management.Response
	if !validCode(r.Code) || len(r.Password) != 0 {
		return a.deny(ctx, "invalid"), nil
	}
	if f, err := a.s.factor(ctx, a.s.db); err != nil {
		return empty, err
	} else if f.on {
		return a.deny(ctx, "two_factor_on"), nil
	}
	d, now := digest(r.Session), a.now()
	a.mu.Lock()
	e, ok := a.enrollments[d]
	if !ok || !now.Before(e.until) || e.tries >= enrollTries {
		a.forgetEnrollmentLocked(d)
		a.mu.Unlock()
		return a.deny(ctx, "enrollment_expired"), nil
	}
	e.tries++
	a.enrollments[d] = e
	secret := append([]byte(nil), e.secret...)
	a.mu.Unlock()
	defer clear(secret)
	verdict, step := judgeCode(secret, r.Code, 0, now)
	if verdict != codeFresh {
		reason := "code_wrong"
		if clockOff(secret, r.Code, now) {
			reason = "clock_wrong"
		}
		res := a.deny(ctx, reason)
		res.ServerTime = now.Unix()
		return res, nil
	}
	tx, err := a.s.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	// The write comes first. It takes the lock before anything is read.
	var actor string
	err = tx.QueryRowContext(ctx, "UPDATE operator SET retry=retry WHERE enabled=1 AND generation=? RETURNING id", e.generation).Scan(&actor)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "enrollment_expired"), nil
	}
	if err != nil {
		return empty, err
	}
	if _, err = liveSession(ctx, tx, d, now); errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	} else if err != nil {
		return empty, err
	}
	sealed, err := a.s.sealFactor(actor, secret)
	if err != nil {
		return empty, err
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO second_factor(singleton,secret,step) VALUES(1,?,?) ON CONFLICT DO NOTHING", sealed, step)
	if err != nil {
		return empty, err
	}
	if n, e := res.RowsAffected(); e != nil {
		return empty, e
	} else if n != 1 {
		return a.deny(ctx, "two_factor_on"), nil
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE digest<>?", d[:]); err != nil {
		return empty, err
	}
	if err = record(ctx, tx, actor, "two_factor.on", id); err != nil {
		return empty, err
	}
	if err = tx.Commit(); err != nil {
		return empty, err
	}
	a.endOthers(d, now)
	return management.Response{Code: "two_factor_saved"}, nil
}

// endOthers forgets what the agent keeps in memory for the sessions that the
// transaction just ended, and every key that was not confirmed.
func (a *authenticator) endOthers(d [32]byte, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k := range a.enrollments {
		a.forgetEnrollmentLocked(k)
	}
	for k := range a.grants {
		if k != d {
			a.forgetGrantLocked(k, now)
		}
	}
	for k := range a.reviews {
		if k != d {
			a.dropReviewLocked(k)
		}
	}
	a.closeOtherPreviewsLocked(d)
}

type credentialHost interface {
	CredentialNames(context.Context) ([]string, error)
}

// storedCredentials refuses while credentials are stored. A host that cannot
// say so is an error: two-factor login then stays on.
func (a *authenticator) storedCredentials(ctx context.Context) (management.Response, error) {
	h, ok := a.queue.host.(credentialHost)
	if !ok {
		return management.Response{}, errors.New("credentials unavailable")
	}
	names, err := h.CredentialNames(ctx)
	if err != nil || len(names) == 0 {
		return management.Response{}, err
	}
	res := a.deny(ctx, "credentials_stored")
	res.Credentials = names
	return res, nil
}

// credentialOps matches every job that can store a credential.
const credentialOps = "(operation GLOB 'credential-*' OR operation GLOB 'access-*')"

// dropFactor turns two-factor login off after password and code were right.
// Any refusal rolls back, so the code stays good.
func (a *authenticator) dropFactor(ctx context.Context, tx *sql.Tx, r management.Request, actor, id string, now time.Time) (management.Response, error) {
	var empty management.Response
	if _, err := liveSession(ctx, tx, digest(r.Session), now); errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	} else if err != nil {
		return empty, err
	}
	// This transaction holds the queue, so no new job can be accepted. Without
	// an unfinished one the inventory cannot gain a credential either.
	var pending bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM requests WHERE "+credentialOps+" AND state IN "+unfinishedStates+")").Scan(&pending); err != nil {
		return empty, err
	}
	if pending {
		return a.deny(ctx, "change_pending"), nil
	}
	if res, err := a.storedCredentials(ctx); err != nil || res.Code != "" {
		return res, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM second_factor"); err != nil {
		return empty, err
	}
	if err := record(ctx, tx, actor, "two_factor.off", id); err != nil {
		return empty, err
	}
	return management.Response{Code: "two_factor_saved"}, tx.Commit()
}

// RemovedFactor tells what the removal deleted.
type RemovedFactor struct {
	Removed bool
	// WrongCodes came since the last sign-in. Shown were in the warning of that
	// sign-in, and nobody can say who read it. Each came with the right
	// password. Last is the time of the latest.
	WrongCodes, Shown int64
	Last              time.Time
}

// RemoveTwoFactor is the way back in without a code. Only root on the server
// gets here. It reports whether there was anything to remove, and otherwise
// changes nothing. Stored credentials stay, and stay locked.
//
// The caller must show the wrong codes. Someone who knows the password can
// lock the operator out to get two-factor login removed.
func (a *Admin) RemoveTwoFactor(ctx context.Context) (RemovedFactor, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return RemovedFactor{}, err
	}
	defer tx.Rollback()
	// Waiting requests and sign-ins in progress end with the generation.
	res, err := tx.ExecContext(ctx, "UPDATE operator SET generation=generation+1,failures=0,last_failure=0,retry=0")
	if err != nil {
		return RemovedFactor{}, err
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return RemovedFactor{}, errors.New("run keelstead operator create first")
	}
	var v int
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil || v < factorSchemaVersion {
		return RemovedFactor{}, err
	}
	// The counters go with the row, and no later sign-in can warn. Read them
	// first. The key is not needed, so a damaged one can be removed too.
	removed := RemovedFactor{Removed: true}
	var last int64
	err = tx.QueryRowContext(ctx, "SELECT max(wrong,failures),shown,max(wrong_at,shown_at) FROM second_factor").Scan(&removed.WrongCodes, &removed.Shown, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return RemovedFactor{}, nil
	}
	if err != nil {
		return RemovedFactor{}, err
	}
	if last > 0 {
		removed.Last = time.Unix(last, 0).UTC()
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM second_factor"); err != nil {
		return RemovedFactor{}, err
	}
	if err = revoke(ctx, tx); err != nil {
		return RemovedFactor{}, err
	}
	if err = record(ctx, tx, "local-root", "two_factor.remove", ""); err != nil {
		return RemovedFactor{}, err
	}
	if err = tx.Commit(); err != nil {
		return RemovedFactor{}, err
	}
	return removed, nil
}
