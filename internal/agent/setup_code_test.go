// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/management"
)

// idleLife is the time without a request that a new server starts with.
const idleLife = 30 * time.Minute

// newSetup is a server that waits for its first account.
func newSetup(t *testing.T) *factorLab {
	q := testQueue(t, &fake{})
	l := &authLab{t: t, at: time.Now(), admin: &Admin{q.store.db}}
	l.authenticator = &authenticator{queue: q, s: q.store, hash: testHash, now: func() time.Time { return l.at }, authority: func() string { return authority }}
	must(t, l.admin.Control(t.Context(), "api.enable"))
	return &factorLab{authLab: l}
}

func (l *factorLab) setupCode() string {
	l.t.Helper()
	code, err := l.admin.setupCode(l.t.Context(), l.at)
	must(l.t, err)
	return code
}

// claim is the form of the first page.
func (l *factorLab) claim(code string, edit ...func(*management.AccountInput)) management.Request {
	l.t.Helper()
	c := l.check(req("session"), "challenge")
	in := management.AccountInput{SetupCode: strings.ReplaceAll(code, "-", ""), Name: "Ama Mensah", Email: "ama@example.com"}
	for _, e := range edit {
		e(&in)
	}
	r := req(management.FirstAccount)
	r.Challenge, r.Proof, r.Password = c.Challenge, c.Proof, []byte(testPassword)
	r.Body, _ = json.Marshal(in)
	return r
}

func TestFirstAccount(t *testing.T) {
	l := newSetup(t)
	code := l.setupCode()
	if !regexp.MustCompile(`^([A-HJ-NP-Z2-9]{4}-){2}[A-HJ-NP-Z2-9]{4}$`).MatchString(code) {
		t.Fatal(code)
	}
	if c := l.check(req("session"), "challenge"); !c.Setup || c.EmailLogin || c.TwoFactor {
		t.Fatalf("%+v", c)
	}
	for field, edit := range map[string]func(*management.AccountInput){
		"name":  func(in *management.AccountInput) { in.Name = "" },
		"email": func(in *management.AccountInput) { in.Email = "ama" },
	} {
		if got := l.check(l.claim(code, edit), "invalid"); got.Field != field {
			t.Fatalf("%s: %+v", field, got)
		}
	}
	short := l.claim(code)
	short.Password = []byte("too short")
	if got := l.check(short, "invalid"); got.Field != "newPassword" {
		t.Fatalf("%+v", got)
	}
	r := l.claim(code)
	r.Browser = "Firefox on macOS"
	token := l.check(r, "login_ok").Token
	s := req("session")
	s.Session = token
	if got := l.check(s, "authenticated"); got.Person.Role != RoleAdministrator || !got.Person.AllSites || got.Person.Email != "ama@example.com" || got.Person.ID == "" {
		t.Fatalf("%+v", got.Person)
	}
	assertCount(t, l.s.db, 1, "sessions WHERE browser='Firefox on macOS'")
	assertCount(t, l.s.db, 1, "audit WHERE event='account.first' AND actor=target")
	// The code is used up, and the page is gone.
	if c := l.check(req("session"), "challenge"); c.Setup || !c.EmailLogin {
		t.Fatalf("%+v", c)
	}
	l.check(l.claim(code), "setup_invalid")
	if _, err := l.admin.SetupCode(t.Context()); err == nil {
		t.Fatal("made a code beside an account")
	}
}

// Nothing else answers before the first account.
func TestNothingBeforeFirstAccount(t *testing.T) {
	l := newSetup(t)
	l.setupCode()
	l.hash = func(context.Context, []byte, []byte) ([]byte, error) {
		t.Fatal("worked on a password")
		return nil, nil
	}
	for action := range rules {
		if action == "session" || action == management.FirstAccount || action == "preview_check" || action == management.PanelCheck {
			continue
		}
		name, _, _ := strings.Cut(action, ":")
		if got := l.handle(t.Context(), req(name)); got.Code != "session" && got.Code != "invalid" && got.Code != "csrf" {
			t.Errorf("%s: %s", name, got.Code)
		}
	}
	for _, email := range []string{"", "ama@example.com"} {
		r := l.credentials()
		r.Email = email
		l.check(r, "login")
	}
	// A closed dashboard has no page for the first account either.
	code := l.setupCode()
	r := l.claim(code)
	must(t, l.admin.Control(t.Context(), "api.disable"))
	l.check(r, "setup_invalid")
	assertCount(t, l.s.db, 0, "setup_code")
}

func TestSetupCodeEnds(t *testing.T) {
	l := newSetup(t)
	first := l.setupCode()
	second := l.setupCode()
	l.check(l.claim(first), "setup_invalid") // Replaced.
	l.at = l.at.Add(setupLife)
	l.check(l.claim(second), "setup_expired")
	third := l.setupCode()
	for range setupTries {
		l.check(l.claim("AAAA-BBBB-CCCC"), "setup_invalid")
	}
	l.check(l.claim(third), "setup_expired")
	l.check(l.claim(""), "setup_expired")
	l.check(l.claim(l.setupCode()), "login_ok")
	assertCount(t, l.s.db, 0, "setup_code")
}

// The agent starts again between the code and the page, and between two tries.
func TestSetupCodeSurvivesRestart(t *testing.T) {
	l := newSetup(t)
	code := l.setupCode()
	l.restart()
	for range setupTries - 1 {
		l.check(l.claim("AAAA-BBBB-CCCC"), "setup_invalid")
	}
	l.restart()
	assertCount(t, l.s.db, 1, "setup_code WHERE wrong=?", setupTries-1)
	l.check(l.claim(code), "login_ok")
	l.restart()
	l.check(l.claim(code), "setup_invalid")
	assertCount(t, l.s.db, 1, "accounts")
}

// Two people send the same code at the same moment. Exactly one gets the account.
func TestSetupCodeWorksOnce(t *testing.T) {
	l := newSetup(t)
	code := l.setupCode()
	var all []management.Request
	for range 8 {
		all = append(all, l.claim(code))
	}
	got := make([]string, len(all))
	var group sync.WaitGroup
	for i, r := range all {
		group.Go(func() { got[i] = l.handle(context.Background(), r).Code })
	}
	group.Wait()
	if n := strings.Count(strings.Join(got, " "), "login_ok"); n != 1 {
		t.Fatal(got)
	}
	assertCount(t, l.s.db, 1, "accounts")

	// The account appears while the password of the second person is worked on.
	l = newSetup(t)
	code = l.setupCode()
	l.hash = func(ctx context.Context, s, p []byte) ([]byte, error) {
		_, err := addAccount(ctx, l.s.db, visitor{id: localActor}, Account{Name: "Root", Email: "root@example.com", Role: RoleAdministrator, AllSites: true}, []byte(testPassword), testHash)
		must(t, err)
		return testHash(ctx, s, p)
	}
	l.check(l.claim(code), "setup_invalid")
	assertCount(t, l.s.db, 1, "accounts")
	assertCount(t, l.s.db, 0, "sessions")
	assertCount(t, l.s.db, 0, "setup_code")
}
