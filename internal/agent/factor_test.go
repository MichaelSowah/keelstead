// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/base32"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"modernc.org/sqlite"
)

const minute = 60

// factorHost can also review deployments, for the actions that ask again.
type factorHost struct {
	*actionFixture
	schemaHost
}

func (h *factorHost) Prior(r Request, b []byte, s string) (Job, error) {
	return h.actionFixture.Prior(r, b, s)
}
func (h *factorHost) Bind(r Request) (Binding, error) { return h.actionFixture.Bind(r) }
func (h *factorHost) Execute(c context.Context, j Job, r Request, f func() bool) Result {
	return h.actionFixture.Execute(c, j, r, f)
}
func (h *factorHost) Recover(j Job) Result       { return h.actionFixture.Recover(j) }
func (h *factorHost) CanAcknowledge(j Job) error { return h.actionFixture.CanAcknowledge(j) }
func (h *factorHost) CanAcknowledgeRestored(j Job) error {
	return h.actionFixture.CanAcknowledgeRestored(j)
}
func (h *factorHost) ReserveRollback() (RollbackTicket, error) {
	return h.actionFixture.ReserveRollback()
}

type factorLab struct {
	*authLab
	host   *schemaHost
	secret []byte
}

func newFactorLab(t *testing.T) *factorLab {
	l := &factorLab{authLab: newAuth(t), host: &schemaHost{fake: &fake{}, schema: 31}}
	l.queue.host = l.host
	// The middle of a step, so that a test can move a few seconds.
	l.at = time.Unix(l.at.Unix()/codePeriod*codePeriod+10, 0)
	return l
}

// code is what the app shows this many steps from now.
func (l *factorLab) code(steps int64) []byte { return codeAt(l.secret, codeStep(l.at)+steps) }

func (l *factorLab) inSession(action, token string) management.Request {
	r := req(action)
	r.Session, r.Proof = token, l.proof("session", token)
	return r
}

func (l *factorLab) enroll(token string) management.Response {
	l.t.Helper()
	r := l.inSession("two_factor_enroll", token)
	r.Password = []byte(testPassword)
	res := l.check(r, "two_factor_key")
	secret, err := base32.StdEncoding.DecodeString(res.Factor.Key)
	must(l.t, err)
	l.secret = secret
	return res
}

func (l *factorLab) confirm(token string, code []byte, want string) management.Response {
	l.t.Helper()
	r := l.inSession("two_factor_confirm", token)
	r.Code = code
	return l.check(r, want)
}

// turnedOn signs in, turns two-factor login on and moves past the used code.
func (l *factorLab) turnedOn() string {
	l.t.Helper()
	token := l.check(l.credentials(), "login_ok").Token
	l.enroll(token)
	l.confirm(token, l.code(0), "two_factor_saved")
	l.at = l.at.Add(2 * codePeriod * time.Second)
	return token
}

func (l *factorLab) signIn(code []byte, want string) management.Response {
	l.t.Helper()
	r := l.credentials()
	r.Code = code
	return l.check(r, want)
}

// wrongCode is no code of any step near now.
func (l *factorLab) wrongCode() []byte {
	for n := 0; ; n++ {
		c := fmt.Appendf(nil, "%06d", n)
		if v, _ := judgeCode(l.secret, c, 0, l.at); v == codeWrong && !clockOff(l.secret, c, l.at) {
			return c
		}
	}
}

func TestTwoFactorEnroll(t *testing.T) {
	l := newFactorLab(t)
	token := l.check(l.credentials(), "login_ok").Token
	other := l.check(l.credentials(), "login_ok").Token
	l.reviewed(digest(other), uuid.NewString(), "retire", testDigest)

	r := l.inSession("two_factor_enroll", token)
	r.Password = []byte("incorrect")
	l.check(r, "reauth_denied")
	l.at = l.at.Add(time.Second)
	r.Password = []byte(testPassword)
	r.Proof = ""
	l.check(r, "csrf")
	r = l.inSession("two_factor_enroll", "unknown")
	r.Password = []byte(testPassword)
	l.check(r, "session")
	l.confirm(token, []byte("123456"), "enrollment_expired")

	res := l.enroll(token)
	if len(l.secret) != 20 || res.Factor.Key != factorKey(l.secret) || !strings.HasPrefix(res.Factor.Address, "otpauth://totp/Keelstead:") ||
		res.ServerTime != l.at.Unix() || res.Expiry != l.at.Add(enrollLife).Unix() {
		t.Fatalf("%+v", res)
	}
	first := l.secret
	l.enroll(token)
	if bytes.Equal(first, l.secret) {
		t.Fatal("reused a key")
	}
	// Nothing is active, and nothing is stored, before a code proves the key.
	assertCount(t, l.s.db, 0, "second_factor")
	if l.check(req("session"), "challenge").TwoFactor {
		t.Fatal("already on")
	}
	l.confirm(token, codeAt(first, codeStep(l.at)), "code_wrong")
	l.confirm(other, l.code(0), "enrollment_expired")
	if res = l.confirm(token, l.wrongCode(), "code_wrong"); res.ServerTime != l.at.Unix() {
		t.Fatal(res.ServerTime)
	}
	// The app is right and the server is ten minutes behind.
	if res = l.confirm(token, l.code(20), "clock_wrong"); res.ServerTime != l.at.Unix() {
		t.Fatal(res.ServerTime)
	}
	l.confirm(token, []byte("12345"), "invalid")
	l.confirm(token, l.code(0), "two_factor_saved")

	assertCount(t, l.s.db, 1, "second_factor WHERE step=?", codeStep(l.at))
	assertCount(t, l.s.db, 1, "sessions")
	assertCount(t, l.s.db, 1, "audit WHERE event='two_factor.on' AND actor=(SELECT id FROM operator)")
	if len(l.enrollments) != 0 || len(l.reviews) != 0 {
		t.Fatal("kept something of an ended session")
	}
	if !l.check(l.inSession("session", token), "authenticated").TwoFactor || !l.check(l.inSession("session", other), "challenge").TwoFactor {
		t.Fatal("not on")
	}
	r = l.inSession("two_factor_enroll", token)
	r.Password = []byte(testPassword)
	l.check(r, "two_factor_on")
	l.confirm(token, l.code(1), "two_factor_on")
	// The code that turned it on is spent.
	if res = l.signIn(l.code(0), "code_used"); res.Retry != 19 {
		t.Fatal(res.Retry)
	}
	l.signIn(l.code(1), "login_ok")

	var stored []byte
	must(t, l.s.db.QueryRow("SELECT secret FROM second_factor").Scan(&stored))
	if bytes.Contains(stored, l.secret) || bytes.Contains(stored, []byte(factorKey(l.secret))) {
		t.Fatal("the key is readable in the queue")
	}
	if _, err := l.s.openFactor("another operator", stored); err == nil {
		t.Fatal("the key is not bound to its operator")
	}
}

func TestTwoFactorEnrollmentEnds(t *testing.T) {
	l := newFactorLab(t)
	token := l.check(l.credentials(), "login_ok").Token
	l.enroll(token)
	l.at = l.at.Add(enrollLife)
	l.confirm(token, l.code(0), "enrollment_expired")
	l.enroll(token)
	for range enrollTries {
		l.confirm(token, l.wrongCode(), "code_wrong")
	}
	l.confirm(token, l.code(0), "enrollment_expired")
	l.enroll(token)
	l.check(l.inSession("logout", token), "logout_ok")
	if len(l.enrollments) != 0 {
		t.Fatal("kept a key after logout")
	}
	// A password reset between the two steps ends the first one.
	token = l.check(l.credentials(), "login_ok").Token
	l.enroll(token)
	must(t, l.admin.password(t.Context(), true, []byte(testPassword), testHash))
	l.confirm(token, l.code(0), "session")
	assertCount(t, l.s.db, 0, "second_factor")
}

// On inventory 30 everything of v0.4.2 works, and only the new controls ask
// for the upgrade. The agent need not restart after it.
func TestTwoFactorNeedsUpgrade(t *testing.T) {
	l := newFactorLab(t)
	l.host.schema = 30
	token := l.check(l.credentials(), "login_ok").Token
	for _, action := range []string{"two_factor_enroll", "two_factor_confirm", "two_factor_off"} {
		r := l.inSession(action, token)
		if action != "two_factor_confirm" {
			r.Password = []byte(testPassword)
		}
		if action != "two_factor_enroll" {
			r.Code = []byte("123456")
		}
		if res := l.check(r, "upgrade_required"); res.Command != "keelstead inventory upgrade --to=31" {
			t.Fatal(res.Command)
		}
	}
	l.host.failed = errors.New("locked")
	r := l.inSession("two_factor_enroll", token)
	r.Password = []byte(testPassword)
	l.check(r, "unavailable")
	if queueVersion(t, l.s) != 6 {
		t.Fatal("moved early")
	}
	if n, err := l.admin.RemoveTwoFactor(t.Context()); n != (RemovedFactor{}) || err != nil {
		t.Fatal(n, err)
	}
	assertCount(t, l.s.db, 1, "sessions")
	// A code while two-factor login is off is ignored.
	l.signIn([]byte("123456"), "login_ok")
	l.host.schema, l.host.failed = 31, nil
	l.turnedOn()
	if queueVersion(t, l.s) != 7 {
		t.Fatal("not moved")
	}
}

func TestSignInWithCode(t *testing.T) {
	l := newFactorLab(t)
	l.turnedOn()
	hashes := 0
	l.hash = func(ctx context.Context, s, p []byte) ([]byte, error) { hashes++; return testHash(ctx, s, p) }

	// Without a code the password is not even looked at.
	l.signIn(nil, "code_required")
	r := l.credentials()
	r.Password = []byte("incorrect")
	l.check(r, "code_required")
	for _, bad := range []string{"12345", "1234567", "abcdef", "12 456"} {
		l.signIn([]byte(bad), "invalid")
	}
	if hashes != 0 {
		t.Fatal("hashed without a code")
	}
	assertCount(t, l.s.db, 1, "second_factor WHERE failures=0 AND wrong=0")
	assertCount(t, l.s.db, 1, "operator WHERE failures=0")

	for _, steps := range []int64{-1, 0, 1} {
		l.signIn(l.code(steps), "login_ok")
		l.signIn(l.code(steps), "code_used")
	}
	// An earlier code is no good after a later one, although nobody used it.
	l.at = l.at.Add(4 * codePeriod * time.Second)
	l.signIn(l.code(1), "login_ok")
	if res := l.signIn(l.code(0), "code_used"); res.Retry != 50 {
		t.Fatal(res.Retry)
	}
	l.at = l.at.Add(50 * time.Second)
	l.signIn(l.code(0), "login_ok")
	l.at = l.at.Add(5 * codePeriod * time.Second)
	for _, steps := range []int64{-2, 2} {
		l.signIn(l.code(steps), "login")
		l.at = l.at.Add(codePeriod * time.Second)
	}
	l.signIn(l.code(0), "login_ok")
	// A used code says nothing without the password.
	r = l.credentials()
	r.Password, r.Code = []byte("incorrect"), l.code(0)
	l.check(r, "login")
	// Only these requests may carry a code.
	for _, action := range []string{"session", "logout", "backup", "server", "two_factor_enroll"} {
		r = l.inSession(action, "")
		r.Code = l.code(0)
		if res := l.handle(t.Context(), r); res.Code != "invalid" {
			t.Error(action, res.Code)
		}
	}
}

// A clock that was set back would make every code look used, for as long as
// it was ahead. Say what is wrong instead.
func TestSignInAfterClockSetBack(t *testing.T) {
	l := newFactorLab(t)
	l.turnedOn()
	l.signIn(l.code(0), "login_ok")
	l.at = l.at.Add(-2 * time.Hour)
	if res := l.signIn(l.code(0), "clock_wrong"); res.ServerTime != l.at.Unix() {
		t.Fatal(res.ServerTime)
	}
	assertCount(t, l.s.db, 1, "second_factor WHERE failures=0 AND wrong=0")
}

// Two agents would never run at once. Two authenticators on one queue are the
// strictest form of two requests at the same moment: both have checked the
// password before either looks at the code.
func TestCodeUsedOnceTogether(t *testing.T) {
	for range 20 {
		l := newFactorLab(t)
		l.turnedOn()
		var ready sync.WaitGroup
		ready.Add(2)
		hash := func(ctx context.Context, s, p []byte) ([]byte, error) {
			ready.Done()
			ready.Wait()
			return testHash(ctx, s, p)
		}
		answers := make(chan string, 2)
		for range 2 {
			a := &authenticator{queue: l.queue, s: l.s, hash: hash, now: l.now, authority: l.authority}
			c := a.issue()
			r := req("login")
			r.Challenge, r.Proof, r.Password, r.Code = c.Challenge, c.Proof, []byte(testPassword), l.code(0)
			go func() { answers <- a.handle(context.Background(), r).Code }()
		}
		got := []string{<-answers, <-answers}
		slices.Sort(got)
		if !slices.Equal(got, []string{"code_used", "login_ok"}) {
			t.Fatal(got)
		}
	}
}

// The same code cannot sign in and confirm an action either.
func TestReauthWithCode(t *testing.T) {
	l, h, r := actionLab(t)
	host := &factorHost{actionFixture: h, schemaHost: schemaHost{schema: 31}}
	l.queue.host = host
	f := &factorLab{authLab: l, host: &host.schemaHost}
	l.at = time.Unix(l.at.Unix()/codePeriod*codePeriod+10, 0)
	f.turnedOn()
	r.Session = f.signIn(f.code(0), "login_ok").Token
	r.Proof = l.proof("session", r.Session)
	r.Action, r.Key = "env-unset_preview", ""
	r.Body = []byte(`{"name":"MODE"}`)
	l.check(r, "deployment_preview")
	v := r
	v.Action, v.Target, v.Body, v.Key = "reauth", "", nil, uuid.NewString()
	v.Verification = &management.Verification{Environment: r.Target, Operation: "env-unset", Plan: testDigest}
	v.Password, v.Code = []byte(testPassword), f.code(0)
	if res := l.check(v, "code_used"); res.Retry != 20 {
		t.Fatal(res.Retry)
	}
	valid := func(code bool) bool {
		var generation int64
		must(t, l.s.db.QueryRow("SELECT generation FROM operator").Scan(&generation))
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.validGrantLocked(digest(r.Session), generation, code, v.Key, "env-unset", r.Target, testDigest)
	}
	if valid(false) {
		t.Fatal("a refused code authorized the action")
	}
	v.Code = f.wrongCode()
	l.check(v, "reauth_denied")
	l.at = l.at.Add(time.Second)
	// The password alone is enough for an action that asks for nothing more,
	// but it never stands in for a code.
	v.Code = nil
	l.check(v, "verified")
	if !valid(false) || valid(true) {
		t.Fatal("password alone")
	}
	v.Code = f.code(1)
	l.check(v, "verified")
	if !valid(false) || !valid(true) {
		t.Fatal("password and code")
	}
	f.signIn(f.code(1), "code_used")
}

// Wrong codes have a wait of their own, which only a right code ends.
func TestWrongCodeWaits(t *testing.T) {
	l := newFactorLab(t)
	l.turnedOn()
	wrong := l.wrongCode
	hashes := 0
	l.hash = func(ctx context.Context, s, p []byte) ([]byte, error) { hashes++; return testHash(ctx, s, p) }
	// The answer to a wrong password is the measure for the first four.
	plain := newFactorLab(t)
	plain.turnedOn()
	for i := range 4 {
		r := plain.credentials()
		r.Password, r.Code = []byte("incorrect"), plain.code(0)
		want := plain.check(r, "login")
		got := l.signIn(wrong(), "login")
		if got.Retry != want.Retry {
			t.Fatal("told a wrong code from a wrong password", i, got.Retry, want.Retry)
		}
		for _, x := range []*factorLab{l, plain} {
			x.at = x.at.Add(time.Duration(got.Retry) * time.Second)
		}
	}
	// Wrong passwords in between, and the ordinary decay, change nothing.
	l.at = l.at.Add(10 * time.Minute)
	r := l.credentials()
	r.Password, r.Code = []byte("incorrect"), l.code(0)
	l.check(r, "login")
	l.at = l.at.Add(10 * time.Minute)
	for _, wait := range []int{15 * minute, 30 * minute, 60 * minute, 60 * minute} {
		if got := l.signIn(wrong(), "login").Retry; got != wait {
			t.Fatal(got, wait)
		}
		before := hashes
		l.at = l.at.Add(time.Duration(wait)*time.Second - time.Second)
		// Neither the right code nor a restart helps.
		l.restart()
		for _, code := range [][]byte{l.code(0), wrong()} {
			if got := l.signIn(code, "code_throttled").Retry; got != 1 {
				t.Fatal(got)
			}
		}
		if hashes != before {
			t.Fatal("hashed during the wait")
		}
		l.at = l.at.Add(time.Second)
	}
	// Waiting for days is no right code.
	l.at = l.at.Add(48 * time.Hour)
	if got := l.signIn(wrong(), "login").Retry; got != 60*minute {
		t.Fatal(got)
	}
	l.at = l.at.Add(time.Hour)
	res := l.signIn(l.code(0), "login_ok")
	if res.Warning == nil || res.Warning.Code != "wrong_codes" || res.Warning.Count != 9 || res.Warning.Last != l.at.Add(-time.Hour).UTC().Format(time.RFC3339) {
		t.Fatalf("%+v", res.Warning)
	}
	assertCount(t, l.s.db, 1, "second_factor WHERE failures=0 AND retry=0 AND wrong=0 AND shown=9")
	if w := l.check(l.inSession("session", res.Token), "authenticated").Warning; w == nil || *w != *res.Warning {
		t.Fatalf("%+v", w)
	}
	if l.check(req("session"), "challenge").Warning != nil {
		t.Fatal("warned a stranger")
	}
	l.at = l.at.Add(time.Minute)
	if l.signIn(l.code(0), "login_ok").Warning != nil {
		t.Fatal("warned twice")
	}
	if got := l.signIn(wrong(), "login").Retry; got != 1 {
		t.Fatal("did not start again", got)
	}
}

// Someone without the password must not be able to start the long wait, or to
// raise a warning.
func TestWrongPasswordsStartNoLongWait(t *testing.T) {
	l := newFactorLab(t)
	l.turnedOn()
	for range 12 {
		r := l.credentials()
		r.Password, r.Code = []byte("incorrect"), l.wrongCode()
		if got := l.check(r, "login").Retry; got > 30 {
			t.Fatal(got)
		}
		l.at = l.at.Add(31 * time.Second)
	}
	assertCount(t, l.s.db, 1, "second_factor WHERE failures=0 AND retry=0 AND wrong=0")
	if l.signIn(l.code(0), "login_ok").Warning != nil {
		t.Fatal("warned about a wrong password")
	}
}

// restart opens the same file again, as the next agent does.
func (l *factorLab) restart() {
	l.t.Helper()
	var path string
	must(l.t, l.s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path))
	must(l.t, l.s.db.Close())
	db, err := queueDB(path, false)
	must(l.t, err)
	must(l.t, prepareQueue(db, l.s.key))
	l.s.db, l.admin.db = db, db
	l.challenges, l.reviews, l.grants, l.enrollments = nil, nil, nil, nil
}

// A clock that jumps ahead and back must not keep the operator out for longer
// than the wait itself.
func TestWrongCodeWaitAfterClockSetBack(t *testing.T) {
	l := newFactorLab(t)
	l.turnedOn()
	for range 5 {
		l.at = l.at.Add(time.Minute)
		l.signIn(l.wrongCode(), "login")
	}
	l.at = l.at.Add(-24 * time.Hour)
	if got := l.signIn(l.wrongCode(), "code_throttled").Retry; got != 15*minute {
		t.Fatal(got)
	}
	l.at = l.at.Add(5 * time.Minute)
	if got := l.signIn(l.wrongCode(), "code_throttled").Retry; got != 10*minute {
		t.Fatal(got)
	}
}

func TestTwoFactorOff(t *testing.T) {
	l := newFactorLab(t)
	token := l.check(l.credentials(), "login_ok").Token
	off := func(password string, code []byte, want string) management.Response {
		t.Helper()
		r := l.inSession("two_factor_off", token)
		r.Password, r.Code = []byte(password), code
		return l.check(r, want)
	}
	off(testPassword, []byte("123456"), "two_factor_off")
	token = l.turnedOn()
	off(testPassword, nil, "code_required")
	off("incorrect", l.code(0), "reauth_denied")
	l.at = l.at.Add(time.Second)
	off(testPassword, l.wrongCode(), "reauth_denied")
	l.at = l.at.Add(2 * time.Second)
	assertCount(t, l.s.db, 1, "second_factor WHERE failures=1")
	r := l.inSession("two_factor_off", token)
	r.Password, r.Code, r.Proof = []byte(testPassword), l.code(0), ""
	l.check(r, "csrf")

	l.host.names = []string{"ghcr.io/team", "quay.io"}
	if got := off(testPassword, l.code(0), "credentials_stored").Credentials; !slices.Equal(got, l.host.names) {
		t.Fatal(got)
	}
	l.host.names, l.host.broken = nil, errors.New("locked")
	off(testPassword, l.code(0), "unavailable")
	l.host.broken = nil
	// A credential on its way counts as stored, also when it arrives while
	// the password is being checked.
	job := request("backup")
	submit(t, l.queue, job)
	_, err := l.s.db.Exec("UPDATE requests SET operation='credential-save' WHERE id=?", job.ID)
	must(t, err)
	off(testPassword, l.code(0), "change_pending")
	_, err = l.s.db.Exec("DELETE FROM requests")
	must(t, err)
	l.hash = func(ctx context.Context, s, p []byte) ([]byte, error) {
		l.host.names = []string{"ghcr.io"}
		return testHash(ctx, s, p)
	}
	off(testPassword, l.code(0), "credentials_stored")
	l.hash, l.host.names = testHash, nil
	assertCount(t, l.s.db, 1, "second_factor")

	// None of these refusals used up the code.
	off(testPassword, l.code(0), "two_factor_saved")
	assertCount(t, l.s.db, 0, "second_factor")
	assertCount(t, l.s.db, 1, "audit WHERE event='two_factor.off'")
	if l.check(req("session"), "challenge").TwoFactor {
		t.Fatal("still on")
	}
	l.signIn(nil, "login_ok")
}

func TestRemoveTwoFactor(t *testing.T) {
	l := newFactorLab(t)
	token := l.turnedOn()
	for range 5 {
		l.at = l.at.Add(time.Minute)
		l.signIn(l.wrongCode(), "login")
	}
	// A new password changes neither the second factor nor its wait.
	must(t, l.admin.password(t.Context(), true, []byte(testPassword), testHash))
	l.signIn(l.code(0), "code_throttled")
	assertCount(t, l.s.db, 1, "second_factor WHERE failures=5 AND wrong=5")
	assertCount(t, l.s.db, 0, "sessions")
	l.at = l.at.Add(15 * time.Minute)
	if w := l.signIn(l.code(0), "login_ok").Warning; w == nil || w.Count != 5 {
		t.Fatalf("%+v", w)
	}
	_ = token

	l.host.names = []string{"ghcr.io"}
	if removed, err := l.admin.RemoveTwoFactor(t.Context()); !removed.Removed || err != nil {
		t.Fatal(removed, err)
	}
	assertCount(t, l.s.db, 0, "second_factor")
	assertCount(t, l.s.db, 0, "sessions")
	assertCount(t, l.s.db, 1, "audit WHERE event='two_factor.remove' AND actor='local-root'")
	if removed, err := l.admin.RemoveTwoFactor(t.Context()); removed != (RemovedFactor{}) || err != nil {
		t.Fatal(removed, err)
	}
	assertCount(t, l.s.db, 1, "audit WHERE event='two_factor.remove'")
	l.signIn(nil, "login_ok")

	// It also ends a sign-in that is already checking the password.
	l.at = l.at.Add(time.Minute)
	l.turnedOn()
	l.hash = func(ctx context.Context, s, p []byte) ([]byte, error) {
		_, err := l.admin.RemoveTwoFactor(ctx)
		must(t, err)
		return testHash(ctx, s, p)
	}
	l.signIn(l.code(0), "unavailable")
	assertCount(t, l.s.db, 0, "sessions")
}

// Removal deletes the counters. Whoever knows the password can force the
// operator to remove two-factor login, so removal itself must tell what the
// next sign-in no longer can.
func TestRemovalTellsOfWrongCodes(t *testing.T) {
	l := newFactorLab(t)
	remove := func(wrong, shown int64, last time.Time) {
		t.Helper()
		got, err := l.admin.RemoveTwoFactor(t.Context())
		must(t, err)
		if !got.Removed || got.WrongCodes != wrong || got.Shown != shown || !got.Last.Equal(last) {
			t.Fatalf("%+v, want %d %d %s", got, wrong, shown, last)
		}
		l.at = l.at.Add(time.Hour)
	}
	l.turnedOn()
	remove(0, 0, time.Time{})

	l.turnedOn()
	for range 5 {
		l.at = l.at.Add(time.Minute)
		l.signIn(l.wrongCode(), "login")
	}
	last := l.at
	l.signIn(l.code(0), "code_throttled")
	remove(5, 0, last)

	// A sign-in moves the count to its warning. Nobody can say who read it:
	// that sign-in may have been the attacker's, or its answer got lost.
	l.turnedOn()
	l.signIn(l.wrongCode(), "login")
	last = l.at
	l.at = l.at.Add(time.Minute)
	l.signIn(l.code(0), "login_ok")
	l.at = l.at.Add(time.Minute)
	remove(0, 1, last)

	l.turnedOn()
	l.signIn(l.wrongCode(), "login")
	l.at = l.at.Add(time.Minute)
	l.signIn(l.code(0), "login_ok")
	l.at = l.at.Add(time.Minute)
	l.signIn(l.wrongCode(), "login")
	last = l.at
	remove(1, 1, last)
}

// Turning it on while a sign-in without a code checks its password must not
// let that sign-in through.
func TestTwoFactorOnDuringSignIn(t *testing.T) {
	l := newFactorLab(t)
	token := l.check(l.credentials(), "login_ok").Token
	l.enroll(token)
	l.hash = func(ctx context.Context, s, p []byte) ([]byte, error) {
		l.confirm(token, l.code(0), "two_factor_saved")
		return testHash(ctx, s, p)
	}
	l.signIn(nil, "unavailable")
	assertCount(t, l.s.db, 1, "sessions")
}

// A second factor that cannot be opened keeps everyone out. It never counts
// as switched off.
func TestDamagedSecondFactor(t *testing.T) {
	for _, change := range []string{"UPDATE second_factor SET secret=x'00'", "UPDATE operator SET id='other'", "DROP TABLE second_factor"} {
		l := newFactorLab(t)
		l.turnedOn()
		r := l.credentials()
		r.Code = l.code(0)
		_, err := l.s.db.Exec(change)
		must(t, err)
		l.check(r, "unavailable")
		assertCount(t, l.s.db, 1, "sessions")
	}
}

// The one rule for credentials, inside the transaction that accepts.
func TestCredentialRule(t *testing.T) {
	l := newFactorLab(t)
	rule := func(want, command string) {
		t.Helper()
		tx, err := l.s.db.BeginTx(t.Context(), nil)
		must(t, err)
		defer tx.Rollback()
		res, err := l.credentialRefusal(t.Context(), tx)
		must(t, err)
		if res.Code != want || res.Command != command {
			t.Fatalf("got %q %q, want %q", res.Code, res.Command, want)
		}
	}
	l.host.schema = 30
	rule("upgrade_required", UpgradeCommand)
	l.host.schema = 31
	rule("two_factor_required", "")
	token := l.check(l.credentials(), "login_ok").Token
	l.enroll(token)
	rule("two_factor_required", "") // Not confirmed yet.
	l.confirm(token, l.code(0), "two_factor_saved")
	rule("", "")
	// It holds again after the way back in through the terminal.
	_, err := l.admin.RemoveTwoFactor(t.Context())
	must(t, err)
	rule("two_factor_required", "")
	if denialReason("two_factor_required") != "two_factor_required" {
		t.Fatal("not in the audit")
	}
	_, err = l.s.db.Exec("DROP TABLE second_factor")
	must(t, err)
	if _, err = l.credentialRefusal(t.Context(), l.s.db); err == nil {
		t.Fatal("a damaged queue allowed a credential")
	}
}

// No answer, event or refusal ever holds the key, except the one that hands
// it out.
func TestTwoFactorSecretsStayInside(t *testing.T) {
	l := newFactorLab(t)
	token := l.turnedOn()
	key := factorKey(l.secret)
	for _, r := range []management.Request{req("session"), l.inSession("session", token)} {
		if strings.Contains(fmt.Sprintf("%+v", l.handle(t.Context(), r)), key) {
			t.Fatal(r.Action)
		}
	}
	var out bytes.Buffer
	must(t, l.s.denied.flush(l.s.db))
	must(t, l.admin.Export(t.Context(), &out))
	if out.Len() == 0 || strings.Contains(out.String(), key) || strings.Contains(out.String(), string(l.code(0))) {
		t.Fatal(out.String())
	}
	events, err := l.s.auditEvents(t.Context(), auditPage)
	must(t, err)
	if !slices.ContainsFunc(events, func(e management.AuditEvent) bool { return e.Event == "two_factor.on" }) {
		t.Fatal("the audit page hides it")
	}
}

// factorSteps are the writes of two-factor login. Each is one transaction, so
// a kill at any statement in it leaves the state before, and a kill after it
// the state after.
var factorSteps = map[string]struct {
	writes        []string
	before, after string
}{
	"on":     {[]string{"UPDATE ON operator", "INSERT ON second_factor", "DELETE ON sessions", "INSERT ON audit"}, "off", "on"},
	"signin": {[]string{"UPDATE ON operator", "UPDATE ON second_factor", "INSERT ON sessions", "INSERT ON audit"}, "on", "signed in"},
	"wrong":  {[]string{"UPDATE ON operator", "UPDATE ON second_factor", "INSERT ON denials"}, "on", "wrong"},
	"off":    {[]string{"UPDATE ON operator", "UPDATE ON second_factor", "DELETE ON second_factor", "INSERT ON audit"}, "on", "off"},
	"remove": {[]string{"UPDATE ON operator", "DELETE ON second_factor", "DELETE ON sessions", "INSERT ON audit"}, "on", "off"},
}

func factorState(t *testing.T, l *factorLab) string {
	t.Helper()
	f, err := l.s.factor(t.Context(), l.s.db)
	must(t, err)
	var sessions int
	must(t, l.s.db.QueryRow("SELECT count(*) FROM sessions").Scan(&sessions))
	switch {
	case !f.on:
		return "off"
	case f.failures != 0:
		return "wrong"
	case sessions == 2:
		return "signed in"
	}
	return "on"
}

func TestTwoFactorKilled(t *testing.T) {
	const fixed = 1_800_000_010
	step, at := os.Getenv("KS_FACTOR_STEP"), os.Getenv("KS_FACTOR_AT")
	secret := bytes.Repeat([]byte{7}, factorSecret)
	key := bytes.Repeat([]byte{9}, 32)
	open := func(path string) *factorLab {
		q, err := Open(path, key, &schemaHost{fake: &fake{}, schema: 31})
		must(t, err)
		l := &factorLab{authLab: &authLab{t: t, at: time.Unix(fixed, 0), admin: &Admin{q.store.db}}, host: &schemaHost{schema: 31}, secret: secret}
		l.authenticator = &authenticator{queue: q, s: q.store, hash: testHash, now: func() time.Time { return l.at }, authority: func() string { return authority }}
		return l
	}
	kill := func() {
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		time.Sleep(time.Minute) // The signal can arrive a moment later.
	}
	run := func(l *factorLab, token string) {
		switch step {
		case "on":
			l.enrollments = map[[32]byte]enrollment{digest(token): {secret: bytes.Clone(secret), generation: 2, until: l.at.Add(time.Minute)}}
			l.confirm(token, l.code(0), "two_factor_saved")
		case "signin":
			l.signIn(l.code(1), "login_ok")
		case "wrong":
			l.signIn(l.wrongCode(), "login")
		case "off":
			r := l.inSession("two_factor_off", token)
			r.Password, r.Code = []byte(testPassword), l.code(1)
			l.check(r, "two_factor_saved")
		case "remove":
			_, err := l.admin.RemoveTwoFactor(t.Context())
			must(t, err)
		}
	}
	if step != "" {
		must(t, sqlite.RegisterScalarFunction("ks_kill", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			kill()
			return nil, nil
		}))
		l := open(os.Getenv("KS_FACTOR_PATH"))
		if at != "commit" {
			_, err := l.s.db.Exec("CREATE TEMP TRIGGER killer AFTER " + strings.Replace(at, " ON ", " ON main.", 1) + " BEGIN SELECT ks_kill(); END")
			must(t, err)
		}
		run(l, os.Getenv("KS_FACTOR_TOKEN"))
		kill()
		return
	}
	for name, s := range factorSteps {
		for _, at := range append(slices.Clone(s.writes), "commit") {
			t.Run(name+"/"+at, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "queue.db")
				l := open(path)
				l.t = t
				must(t, l.admin.password(t.Context(), false, []byte(testPassword), testHash))
				must(t, l.admin.Control(t.Context(), "api.enable"))
				token := l.check(l.credentials(), "login_ok").Token
				step = "on"
				if name != "on" {
					run(l, token)
				} else {
					l.check(l.credentials(), "login_ok") // Another session to end.
				}
				must(t, l.queue.Close())
				cmd := exec.Command(os.Args[0], "-test.run=^TestTwoFactorKilled$")
				cmd.Env = append(os.Environ(), "KS_FACTOR_STEP="+name, "KS_FACTOR_AT="+at, "KS_FACTOR_PATH="+path, "KS_FACTOR_TOKEN="+token)
				out, err := cmd.CombinedOutput()
				if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
					t.Fatal(err, string(out))
				}
				l = open(path)
				l.t = t
				defer l.queue.Close()
				want := s.before
				if at == "commit" {
					want = s.after
				}
				if got := factorState(t, l); got != want {
					t.Fatalf("got %s, want %s", got, want)
				}
				if at != "commit" {
					step = name
					run(l, token)
					if got := factorState(t, l); got != s.after {
						t.Fatalf("after another try: %s", got)
					}
				}
			})
		}
	}
}
