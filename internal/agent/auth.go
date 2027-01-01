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
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
)

const (
	maxLife        = 12 * time.Hour
	reviewLife     = 30 * time.Minute
	challengeLife  = 5 * time.Minute
	challengeLimit = 256
	// failureLife is how long wrong passwords are remembered.
	failureLife = 5 * time.Minute
)

// goesOn selects the sessions that have not ended. Its two parameters are both the
// time now. A session ends after the time without a request that access has, and 12
// hours after the sign-in in any case.
var goesOn = fmt.Sprintf("issued>?-%d AND seen>?-(SELECT idle_minutes*60 FROM access)", int64(maxLife.Seconds()))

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
	hashing    turns
	mu         sync.Mutex
	challenges []challenge
	reviews    map[[32]byte]reviewedAction
	grants     map[[32]byte]verificationGrant
	previews   previews
	// known has the generation that the account of a session had at its last
	// request, and senders who sent a file that is still on its way.
	known   map[[32]byte]int64
	senders map[string]string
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
	// tested are the messages that each session sent to try a service, with the
	// key that the person entered. They are in memory only.
	tested map[[32]byte]*messageTest
	tests  []time.Time
	tools  toolState
	door   door
	trials trials
	// expected are the sign-ins at the public address that a code is missing for.
	expected map[string]expectedCode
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
	if r.Action == management.PanelCheck {
		res, err := a.panelCheck(ctx, r)
		if err != nil {
			res = a.deny(ctx, "unavailable")
		}
		res.ID = id
		return res
	}
	refused, err := a.enter(ctx, &r)
	if err != nil {
		res := a.deny(ctx, "unavailable")
		res.ID = id
		return res
	}
	host := r.Host
	read := management.FilesRead(r.Action) || r.Action == "credentials" || management.CatalogueRead(r.Action) || management.RoutingRead(r.Action) || r.Action == management.ProtectionRead || r.Action == management.CacheRead || r.Action == management.CloudflareRead || r.Action == management.FirewallRead || r.Action == management.PanelRead || r.Action == "rollback_preview" || r.Action == "commands" || r.Action == "folders" || management.CronRead(r.Action) || management.CIRead(r.Action) || r.Action == management.SFTPRead || management.MessageRead(r.Action) || management.StorageRead(r.Action) || r.Action == "environments" || r.Action == "environment" || r.Action == "release" || r.Action == "sources" || r.Action == "candidate" || r.Action == "ci" || r.Action == "releases" || r.Action == "recent_releases" || r.Action == "domains" || r.Action == "databases" || r.Action == "backups" || r.Action == "settings" || r.Action == "processes" || r.Action == "staging" || r.Action == "server" || r.Action == "server_history" || r.Action == "services" || r.Action == "server_backups" || r.Action == "storage" || r.Action == "audit" || r.Action == "server_settings" || r.Action == "logs" || r.Action == "job" || r.Action == "jobs" || r.Action == "activity" || r.Action == management.AccountRead || r.Action == management.TeamRead || r.Action == management.TeamResources
	if refused != "" || ((!read && r.Action != "session" && r.Action != "invalid" || r.Origin != "") && r.Origin != "https://"+host) {
		res := a.deny(ctx, "origin")
		res.ID = id
		return res
	}
	var res management.Response
	deploy := r.Action == "env-set_lookup" || r.Action == "env-set_cancel" || management.DeploymentAction(strings.TrimSuffix(r.Action, "_preview"))
	action := management.ToolAction(r.Action) || management.PanelAction(r.Action) || r.Action == management.Disk || management.StorageAction(r.Action) || management.FilesAction(r.Action) || r.Action == "export_preview" || r.Action == "export_start" || r.Action == "export_page" || r.Action == "job_cancel" || r.Action == "reauth" || r.Action == "image_lookup" || r.Action == management.UpstreamCheckAction || r.Action == management.RoutingSaveAction || management.LogAction(r.Action) || management.DirectCronAction(r.Action) || management.DirectCIAction(r.Action) || management.DirectSFTPAction(r.Action) || management.MessageAction(r.Action) || r.Action == "preview_open" || r.Action == "preview_address" || r.Action == management.WordPressLogin || deploy || management.AccountAction(r.Action) || r.Action == "register" || r.Action == "register_preview" || r.Action == "rollback" || r.Action == "rollback_preview"
	if !action && (len(r.Body) != 0 || r.Action != "backup" && (r.Key != "" || r.Action != "release" && r.Action != "routing_version" && r.Revision != nil || !read && (r.Target != "" || r.Cursor != ""))) || r.Action != "cron_runs" && r.Action != "retention" && r.Action != "audit" && r.Action != "jobs" && r.Action != "server_history" && r.Action != "logs" && r.Action != "staging" && r.Action != "settings" && r.Action != "processes" && r.Action != management.Disk && r.View != "" {
		r.Action = "invalid"
	}
	if len(r.Code) != 0 && r.Action != "login" && r.Action != "reauth" && r.Action != "two_factor_confirm" && r.Action != "two_factor_off" && !management.MessageAsksPassword(r.Action) && !management.MessageAsksCode(r.Action) && r.Action != management.FirewallChange && r.Action != management.ServiceRestart && !management.PanelAction(r.Action) && !management.AccountAsksCode(r.Action) && !management.StorageAction(r.Action) {
		r.Action = "invalid"
	}
	if r.Email != "" && r.Action != "login" {
		r.Action = "invalid"
	}
	// Nobody gets past this without an entry in the table of rights.
	ctx, res, err = a.admit(ctx, r)
	if err != nil || res.Code != "" {
		if err != nil {
			res = a.deny(ctx, "unavailable")
		}
		res.ID = id
		return res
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
		case management.MessagesRead, management.EmailTest, management.EmailSave, management.EmailRemove, management.SlackConnect, management.SlackRemove, management.SlackTest,
			management.AlertSave, management.AlertRemove, management.EventSave, management.SiteCheckRead, management.SiteCheckSave:
			res, err = a.messages(ctx, r, id)
		case management.PanelOn, management.PanelOff, management.PanelSave:
			res, err = a.panelNow(ctx, r, id)
		case management.FirewallChange:
			res, err = a.firewallNow(ctx, r, id)
		case management.FirewallSettle:
			res, err = a.firewallSettle(ctx, r, id)
		case management.ServiceRestart:
			res, err = a.restartService(ctx, r, id)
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
		case management.DestinationKey, management.DestinationSave, management.DestinationTest, management.DestinationRemove, management.SetDiskLimit, management.SaveServerDetails:
			res, err = a.storageNow(ctx, r, id)
		case management.UploadBegin, management.UploadPiece, management.UploadFinish, management.UploadCancel, management.CheckBegin, management.CheckStop, management.CommitsLookup, management.PHPInstall, management.WordPressLook, management.WordPressSearch:
			res, err = a.filesNow(ctx, r)
		case management.WordPressRead, "access", "files", "upload", "check", "credentials", "commands", "folders", "cron", "cron_runs", "catalogue", "host_catalogue", "retention", "backup_capacity", "environments", "environment", "release", "candidate", "ci", "sources", "releases", "recent_releases", "domains", "databases", "backups", "settings", "processes", "staging", "server", "server_history", "services", "server_backups", "storage", "audit", "server_settings", "logs", "job", "jobs", "activity", management.AccountRead, management.TeamRead, management.TeamResources, "routing", "routing_version", management.ProtectionRead, management.CacheRead, management.CloudflareRead, management.CIAccessRead, management.CIKeysRead, management.SFTPRead, management.FirewallRead, management.PanelRead, management.DestinationsRead, management.DiskLimitsRead:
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
		case management.FirstAccount:
			res, err = a.firstAccount(ctx, r, id)
		case management.AccountComplete, management.AccountProfile, management.AccountPassword, management.AccountNotify, management.SessionEnd, management.SessionsEnd:
			res, err = a.ownAccount(ctx, r, id)
		case management.TeamAdd, management.TeamChange, management.TeamPassword, management.TeamDisable, management.TeamEnable, management.TeamFactorOff, management.TeamRemove:
			res, err = a.teamChange(ctx, r, id)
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
	return r.Action == "login" || r.Action == "two_factor_off" || management.MessageAsksPassword(r.Action) || r.Action == management.FirewallChange || management.PanelAsksPassword(r.Action) || management.AccountAsksCode(r.Action) || management.StoragePassword(r.Action) || r.Action == "reauth" && (len(r.Code) != 0 || management.CodeWhileOn(r.Verification.Operation))
}

// signer is the account that a password is checked against. id is empty for an email
// that nobody has, which takes the same way and gets the same answers.
type signer struct {
	id                                string
	generation, failures, last, retry int64
	salt, verifier                    []byte
	// unknown is the digest of an email without an account.
	unknown []byte
	// named says that the email came with the password. Then no answer may tell
	// whether this email has an account, unless password and code are both right.
	named bool
	// outside replaces the count of the account at the public address.
	outside *outsider
}

// signer finds the account. An empty code means that there is one to check.
func (a *authenticator) signer(ctx context.Context, r management.Request) (p signer, code string, err error) {
	const row = "SELECT a.id,a.generation,a.salt,a.verifier,a.failures,a.last_failure,a.retry FROM accounts a JOIN active_accounts o ON o.id=a.id WHERE "
	scan := func(where string, args ...any) error {
		return a.s.db.QueryRowContext(ctx, row+where, args...).Scan(&p.id, &p.generation, &p.salt, &p.verifier, &p.failures, &p.last, &p.retry)
	}
	if r.Action != "login" {
		d := digest(r.Session)
		if err = scan("a.id=(SELECT account FROM sessions WHERE digest=?)", d[:]); errors.Is(err, sql.ErrNoRows) {
			return p, "session", nil
		}
		return p, "", err
	}
	var open, named bool
	if err = a.s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM access WHERE enabled=1),EXISTS(SELECT 1 FROM accounts WHERE email<>'')").Scan(&open, &named); err != nil {
		return p, "", err
	}
	if !open {
		return p, "", errors.New("management is off")
	}
	if waits, err := a.s.unclaimed(ctx); err != nil || waits {
		return p, "login", err
	}
	if r.Email == "" {
		if named {
			return p, "invalid", nil
		}
		// The one account from before there were more has no email yet.
		return p, "", scan("a.email=''")
	}
	email, err := CleanEmail(r.Email)
	if err != nil {
		return p, "invalid", nil
	}
	p.named = true
	if err = scan("a.email=?", email); !errors.Is(err, sql.ErrNoRows) {
		return p, "", err
	}
	p.salt, p.verifier = a.s.mac("login/salt/v1", []byte(email))[:16], make([]byte, sha256.Size)
	p.unknown = a.s.mac("login/email/v1", []byte(email))
	err = a.s.db.QueryRowContext(ctx, "SELECT failures,last_failure,retry FROM unknown_logins WHERE email=?", p.unknown).Scan(&p.failures, &p.last, &p.retry)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return p, "", err
}

// delay saves how long the next password has to wait. The rows of unknown emails
// are of no use once the count starts again.
func (p signer) delay(ctx context.Context, tx countReader, failures, last, retry int64) error {
	if p.outside != nil {
		return p.outside.delay(ctx, tx, p, failures > 0)
	}
	if p.unknown == nil {
		ok, err := changed(tx.ExecContext(ctx, `UPDATE accounts SET failures=?,last_failure=?,retry=? WHERE id=? AND generation=? AND verifier=?
 AND EXISTS(SELECT 1 FROM active_accounts o WHERE o.id=accounts.id)`, failures, last, retry, p.id, p.generation, p.verifier))
		if err == nil && !ok {
			err = errors.New("credentials changed")
		}
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM unknown_logins WHERE last_failure<=?", last-failureLife.Milliseconds()); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO unknown_logins VALUES(?,?,?,?)
 ON CONFLICT(email) DO UPDATE SET failures=excluded.failures,last_failure=excluded.last_failure,retry=excluded.retry`, p.unknown, failures, last, retry)
	return err
}

// login checks the password, and the code where one is needed, for signing in
// and for everything that asks for them again in a session.
func (a *authenticator) login(ctx context.Context, r management.Request, id string) (management.Response, error) {
	var empty management.Response
	if r.Action == "login" && !a.consumeAt(r) {
		return a.deny(ctx, "csrf"), nil
	}
	if len(r.Password) == 0 || len(r.Password) > MaxPassword || len(r.Code) != 0 && !validCode(r.Code) {
		return a.deny(ctx, "invalid"), nil
	}
	if res, err := a.queueUp(ctx, r); err != nil || res.Code != "" {
		return res, err
	}
	defer a.hashing.Unlock()
	who, refused, err := a.signer(ctx, r)
	if err != nil {
		return empty, err
	}
	if refused != "" {
		return a.deny(ctx, refused), nil
	}
	if wait, err := a.outside(ctx, r, &who); err != nil || wait > 0 {
		return a.throttled(ctx, wait), err
	}
	defer clear(who.verifier)
	actor, generation, failures, last, retry := who.id, who.generation, who.failures, who.last, who.retry
	f, err := a.s.factor(ctx, a.s.db, actor)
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
	// Not "throttled": the page has to say why this wait is so long.
	codeThrottled := func(wait int) (management.Response, error) {
		res := a.deny(ctx, "code_throttled")
		res.Retry = wait
		return res, nil
	}
	codeWait := 0
	if coded {
		if len(r.Code) == 0 && !who.named {
			return a.deny(ctx, "code_required"), nil
		}
		if codeWait, err = a.factorWait(ctx, actor, f); err != nil {
			return empty, err
		}
		if codeWait > 0 && !who.named {
			return codeThrottled(codeWait)
		}
	}
	stamp := a.now().UnixMilli()
	if retry > stamp+30000 {
		// Persist the shortened deadline exactly once across restarts.
		retry = stamp + 30000
		if err = who.delay(ctx, a.s.db, failures, stamp, retry); err != nil {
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
	got, err := a.hash(ctx, who.salt, r.Password)
	if err != nil {
		return empty, err
	}
	defer clear(got)
	if !a.serves(r.Host) {
		return a.deny(ctx, "origin"), nil
	}
	now := a.now()
	correct := hmac.Equal(got, who.verifier) && who.unknown == nil
	tx, err := a.s.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	// Take the write lock before reading the second factor. Two requests with
	// the same code then follow each other, and the second one sees the first.
	if err = who.delay(ctx, tx, failures, last, retry); err != nil {
		return empty, err
	}
	before := f.on
	if f, err = a.s.factor(ctx, tx, actor); err != nil {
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
	switch {
	case coded && who.named && (len(r.Code) == 0 || codeWait > 0):
		// Nothing of this is saved, so a code does not get used up by the wait.
		if correct && len(r.Code) > 0 {
			verdict, e := a.peekCode(f, actor, r, now)
			if e != nil {
				return empty, e
			}
			if verdict == codeFresh {
				return codeThrottled(codeWait)
			}
		}
		if correct {
			correct, denial = false, "two_factor_denied"
			if len(r.Code) == 0 {
				denial = "code_required" // The page asks for it next.
			}
		}
	case coded:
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
	// The right password does not start the count again. An email without an account
	// never gets the right one, so that would tell the two apart.
	if !correct {
		if now.UnixMilli()-last >= failureLife.Milliseconds() {
			failures = 0
		}
		failures = min(failures+1, 6)
		last = now.UnixMilli()
		retry = last + min(int64(30), int64(1)<<(failures-1))*1000
	}
	if err = who.delay(ctx, tx, failures, last, retry); err != nil {
		return empty, err
	}
	if !correct {
		if who.outside != nil {
			// The public address counts in its own way.
			wait, err := who.outside.left(ctx, tx)
			if err != nil {
				return empty, err
			}
			last, retry = 0, wait*1000
		}
		// A wrong password and a wrong code give the same answer. Only the
		// longer wait after several codes differs, and the operator needs it.
		if err = denialAt(ctx, tx, denial, now); err != nil {
			return empty, err
		}
		if who.named {
			blocked = 0
		}
		if err = tx.Commit(); err != nil {
			return empty, err
		}
		if who.outside != nil && denial == "code_required" {
			a.expectCode(who)
		}
		return management.Response{Code: reason, Retry: int(max(retry-last, blocked) / 1000)}, nil
	}
	switch r.Action {
	case "reauth":
		return a.authorize(ctx, tx, r, generation, coded, actor, id, now)
	case management.AccountProfile, management.AccountPassword, management.TeamAdd, management.TeamChange, management.TeamPassword,
		management.TeamDisable, management.TeamEnable, management.TeamFactorOff, management.TeamRemove, management.FirewallChange,
		management.PanelOn, management.PanelSave:
		return a.confirmed(ctx, tx, r, now)
	case "two_factor_enroll":
		return a.enroll(ctx, tx, r, generation, now)
	case "two_factor_off":
		return a.dropFactor(ctx, tx, r, actor, id, now)
	case management.DestinationSave, management.DestinationRemove:
		return management.Response{Code: passed}, tx.Commit()
	}
	if management.MessageAsksPassword(r.Action) {
		return management.Response{Code: proven}, tx.Commit()
	}
	if f.on {
		// What checkCode just moved from wrong to shown.
		f.shown, f.shownAt = f.wrong, f.wrongAt
	}
	if who.outside != nil {
		if err = a.takeBack(ctx, tx, who); err != nil {
			return empty, err
		}
	}
	res, err := a.openSession(ctx, tx, r, actor, id, now, f.warning())
	if err == nil && who.outside != nil && res.Code == "login_ok" {
		a.codeCame(who)
		res.Known = a.newBrowser(who)
	}
	return res, err
}

// openSession signs somebody in after everything was right, and ends the
// transaction.
func (a *authenticator) openSession(ctx context.Context, tx *sql.Tx, r management.Request, actor, id string, now time.Time, warning *management.CodeWarning) (management.Response, error) {
	var empty management.Response
	value := token()
	d := digest(value)
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE NOT("+goesOn+")", now.Unix(), now.Unix()); err != nil {
		return empty, err
	}
	if r.Session != "" {
		old := digest(r.Session)
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE digest=?", old[:]); err != nil {
			return empty, err
		}
	}
	var expiry int64
	if err := tx.QueryRowContext(ctx, "INSERT INTO sessions VALUES(?,?,?,?,?,?,?) RETURNING seen+(SELECT idle_minutes*60 FROM access)",
		d[:], actor, now.Unix(), now.Unix(), shownBrowser(r.Browser), shownAddress(r.Address), a.panelOf(r.Host)).Scan(&expiry); err != nil {
		return empty, err
	}
	if err := record(ctx, tx, actor, "session.login", id); err != nil {
		return empty, err
	}
	return management.Response{Code: "login_ok", Token: value, Proof: a.proof("session", value), Expiry: expiry, Warning: warning}, tx.Commit()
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
	if anonymous {
		a.s.denied.addAt("anonymous", a.now())
		res := a.issueAt(r.Host)
		// The page has to show the fields before anyone signs in, and may not say
		// whose they are.
		if res.Setup, err = a.s.unclaimed(ctx); err != nil || res.Setup {
			return res, err
		}
		err = a.s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM second_factor f JOIN active_accounts o ON o.id=f.account),
 EXISTS(SELECT 1 FROM accounts WHERE email<>'')`).Scan(&res.TwoFactor, &res.EmailLogin)
		return res, err
	}
	f, err := a.s.factor(ctx, a.s.db, actor)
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
		a.endSessionLocked(d, a.now())
		a.mu.Unlock()
		return management.Response{Code: "logout_ok"}, tx.Commit()
	}
	me := management.Person{ID: actor}
	if err = a.s.db.QueryRowContext(ctx, "SELECT generation,name,email,timezone,role,all_sites FROM accounts WHERE id=?", actor).Scan(&me.Access, &me.Name, &me.Email, &me.TimeZone, &me.Role, &me.AllSites); err != nil {
		return empty, err
	}
	me.Rights = Rights(me.Role, me.AllSites)
	return management.Response{Code: "authenticated", Proof: proof, Expiry: expiry, TwoFactor: f.on, Warning: f.warning(), Person: &me, Previews: a.previewsLead(ctx, r.Host)}, nil
}

// endSessionLocked forgets what the agent keeps in memory for one session.
func (a *authenticator) endSessionLocked(d [32]byte, now time.Time) {
	a.forgetGrantLocked(d, now)
	a.dropReviewLocked(d)
	a.closePreviewsLocked(d)
	a.forgetEnrollmentLocked(d)
	a.forgetTestLocked(d)
	delete(a.known, d)
}

// authenticated returns the account of a session and when the session ends. In a
// request that a person made, it is also the check that the account did not
// change since the request began.
func (a *authenticator) authenticated(ctx context.Context, d [32]byte, touch bool) (string, int64, error) {
	var issued, seen, idle int64
	var actor string
	var generation int64
	now := a.now().Unix()
	err := a.s.db.QueryRowContext(ctx, `SELECT s.issued,s.seen,(SELECT idle_minutes*60 FROM access),o.id,o.generation FROM sessions s JOIN active_accounts o ON o.id=s.account
 WHERE s.digest=? AND `+goesOn, d[:], now, now).Scan(&issued, &seen, &idle, &actor, &generation)
	if err != nil {
		return "", 0, err
	}
	if v, ok := visiting(ctx); ok && (v.id != actor || v.generation != generation) {
		return "", 0, sql.ErrNoRows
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

	return actor, min(seen+idle, issued+int64(maxLife.Seconds())), nil
}
