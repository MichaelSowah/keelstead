// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/management"
)

const (
	testPassword = "fixture long password"
	authority    = "ks-test.localhost:9443"
)

func testHash(_ context.Context, salt, pw []byte) ([]byte, error) {
	h := sha256.New()
	h.Write(salt)
	h.Write(pw)
	return h.Sum(nil), nil
}

type authLab struct {
	*authenticator
	t     *testing.T
	admin *Admin
	at    time.Time
}

func newAuth(t *testing.T) *authLab {
	q := testQueue(t, &fake{})
	l := &authLab{t: t, at: time.Now(), admin: &Admin{q.store.db}}
	l.authenticator = &authenticator{queue: q, s: q.store, hash: testHash, now: func() time.Time { return l.at }, authority: func() string { return authority }}
	must(t, l.admin.password(t.Context(), false, []byte(testPassword), testHash))
	must(t, l.admin.Control(t.Context(), "api.enable"))
	return l
}
func req(action string) management.Request {
	return management.Request{Action: action, Host: authority, Origin: "https://" + authority}
}
func (l *authLab) check(r management.Request, code string) management.Response {
	l.t.Helper()
	res := l.answer(r)
	if res.Code != code || res.ID == "" {
		l.t.Fatalf("want %s got %s", code, res.Code)
	}
	return res
}

// answer ends the request with its answer, as the server does. What goes on
// afterwards must not need it any more.
func (l *authLab) answer(r management.Request) management.Response {
	ctx, cancel := context.WithCancel(l.t.Context())
	defer cancel()
	return l.handle(ctx, r)
}
func (l *authLab) credentials() management.Request {
	c := l.check(req("session"), "challenge")
	r := req("login")
	r.Challenge = c.Challenge
	r.Proof = c.Proof
	r.Password = []byte(testPassword)
	return r
}

func TestLoginCSRFAndExpiry(t *testing.T) {
	l := newAuth(t)
	r := l.credentials()
	for _, origin := range []string{"", "null", "https://ks-test.localhost:8443", "https://other.test"} {
		b := r
		b.Origin = origin
		l.check(b, "origin")
		b.Action = "session"
		if origin != "" {
			l.check(b, "origin")
		}
	}
	b := r
	b.Host = "other.test"
	l.check(b, "origin")
	b = r
	b.Challenge = token()
	l.check(b, "csrf")
	b = r
	b.Proof = ""
	l.check(b, "csrf")
	l.at = l.at.Add(challengeLife)
	l.check(r, "csrf")
	for range 500 {
		l.issue()
	}
	if len(l.challenges) != challengeLimit {
		t.Fatal(len(l.challenges))
	}
	r = l.credentials()
	s := l.check(r, "login_ok")
	if s.Proof == r.Proof || len(s.Token) != 43 {
		t.Fatal("rotation")
	}
	l.check(r, "csrf")
	session := req("session")
	session.Session = s.Token
	var saved []byte
	must(t, l.s.db.QueryRow("SELECT digest FROM sessions").Scan(&saved))
	d := digest(s.Token)
	if !bytes.Equal(saved, d[:]) {
		t.Fatal("token storage")
	}
	var before, after int
	// The refusals from above are written once a second. Without this, a slow
	// machine counts them too.
	must(t, l.s.denied.stop())
	l.s.denied.start(l.s.db)
	must(t, l.s.db.QueryRow("SELECT total_changes()").Scan(&before))
	for range 100 {
		l.check(session, "authenticated")
	}
	must(t, l.s.db.QueryRow("SELECT total_changes()").Scan(&after))
	if before != after {
		t.Fatal("polling wrote to queue")
	}
	l.at = l.at.Add(time.Minute)
	l.check(session, "authenticated")
	l.check(session, "authenticated")
	must(t, l.s.db.QueryRow("SELECT total_changes()").Scan(&after))
	if before+1 != after {
		t.Fatal("unbounded session writes")
	}
	logout := session
	logout.Action = "logout"
	logout.Proof = r.Proof
	l.check(logout, "csrf")
	logout.Proof = s.Proof
	l.check(logout, "logout_ok")
	l.check(logout, "session")
	l.check(session, "challenge")
	session.Session = l.check(l.credentials(), "login_ok").Token
	l.at = l.at.Add(idleLife)
	l.check(session, "challenge")
	session.Session = l.check(l.credentials(), "login_ok").Token
	for i := 1; i < 36; i++ {
		l.at = l.at.Add(20 * time.Minute)
		l.check(session, "authenticated")
	}
	l.at = l.at.Add(20 * time.Minute)
	l.check(session, "challenge")
	var export bytes.Buffer
	must(t, l.admin.Export(t.Context(), &export))
	for _, secret := range []string{testPassword, s.Token, s.Proof, r.Challenge, r.Proof, authority} {
		if strings.Contains(export.String(), secret) {
			t.Fatal("sensitive audit output")
		}
	}
}

func TestGlobalDelayResetAndRecovery(t *testing.T) {
	l := newAuth(t)
	read := req("session")
	read.Session = l.check(l.credentials(), "login_ok").Token
	hashes := 0
	l.hash = func(ctx context.Context, s, p []byte) ([]byte, error) { hashes++; return testHash(ctx, s, p) }
	for i, delay := range []int{1, 2, 4, 8, 16, 30, 30} {
		r := l.credentials()
		r.Password = []byte("incorrect")
		if l.check(r, "login").Retry != delay {
			t.Fatal(delay)
		}
		l.at = l.at.Add(time.Second / 2)
		for range 3 {
			l.check(l.credentials(), "throttled")
		}
		if hashes != i+1 {
			t.Fatal("early hash")
		}
		l.at = l.at.Add(time.Duration(delay)*time.Second - time.Second/2)
	}
	l.at = l.at.Add(6 * time.Minute)
	r := l.credentials()
	r.Password = []byte("incorrect")
	if l.check(r, "login").Retry != 1 {
		t.Fatal("no decay")
	}
	must(t, l.admin.password(t.Context(), true, []byte(testPassword), testHash))
	l.check(read, "challenge")
	read.Session = l.check(l.credentials(), "login_ok").Token
	must(t, l.admin.Revoke(t.Context(), ""))
	l.check(read, "challenge")
	read.Session = l.check(l.credentials(), "login_ok").Token
	must(t, l.admin.Control(t.Context(), "api.disable"))
	l.check(read, "challenge")
}

func TestHashIsolationAndRevocationRace(t *testing.T) {
	l := newAuth(t)
	l.hash = func(ctx context.Context, s, p []byte) ([]byte, error) {
		l.check(l.credentials(), "busy")
		must(t, l.admin.Revoke(ctx, ""))
		return testHash(ctx, s, p)
	}
	l.check(l.credentials(), "unavailable")
	l.hash = func(context.Context, []byte, []byte) ([]byte, error) { return nil, errors.New("helper exit") }
	l.check(l.credentials(), "unavailable")
	l.hash = testHash
	r := l.credentials()
	_, e := l.s.db.Exec("CREATE TRIGGER full BEFORE INSERT ON audit BEGIN SELECT RAISE(ABORT,'full'); END;")
	must(t, e)
	l.check(r, "unavailable")
	var count int
	must(t, l.s.db.QueryRow("SELECT count(*) FROM sessions").Scan(&count))
	if count != 0 {
		t.Fatal("unrecorded session")
	}
}
