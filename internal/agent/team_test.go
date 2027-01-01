// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
)

const nextPassword = "another long password"

// form is a request about an account, with the password of whoever is signed in.
func (l *teamLab) form(session, action string, in management.AccountInput, code ...[]byte) management.Request {
	l.t.Helper()
	r := l.ask(session, action, "")
	r.Body, _ = json.Marshal(in)
	r.Password = []byte(testPassword)
	for _, c := range code {
		r.Code = c
	}
	return r
}

func (l *teamLab) send(session, action string, in management.AccountInput, want string) management.Response {
	l.t.Helper()
	res := l.handle(l.t.Context(), l.form(session, action, in))
	if res.Code != want {
		l.t.Fatalf("%s: %s %s, want %s", action, res.Code, res.Field, want)
	}
	return res
}

// entry is what the form of an account holds.
func (l *teamLab) entry(id string) management.AccountInput {
	l.t.Helper()
	all, err := l.s.accounts(l.t.Context())
	must(l.t, err)
	c := all[slices.IndexFunc(all, func(c Account) bool { return c.ID == id })]
	return management.AccountInput{ID: c.ID, Name: c.Name, Email: c.Email, TimeZone: c.TimeZone, Role: c.Role, AllSites: c.AllSites, Sites: c.Sites}
}

func (l *teamLab) newcomer() management.AccountInput {
	return management.AccountInput{Name: "Kofi Boateng", Email: uuid.NewString() + "@example.com", Role: RoleManager, Sites: []string{l.own}, NewPassword: []byte(nextPassword)}
}

func TestTeamChanges(t *testing.T) {
	l := newTeam(t)
	boss := l.signIn(l.first.id)
	in := l.newcomer()
	in.TimeZone = "Africa/Accra"
	l.send(boss, management.TeamAdd, in, "account_saved")
	if got := l.try(in.Email, nextPassword, ""); got.Code != "login_ok" {
		t.Fatal(got.Code)
	}
	var id string
	must(t, l.s.db.QueryRow("SELECT id FROM accounts WHERE email=?", in.Email).Scan(&id))

	edit := l.entry(id)
	edit.Name, edit.Role, edit.TimeZone, edit.Sites = "Kofi B.", RoleUser, "", []string{l.own, l.foreign}
	l.send(boss, management.TeamChange, edit, "account_saved")
	if got := l.entry(id); got.Name != "Kofi B." || got.Role != RoleUser || got.TimeZone != "Africa/Accra" || len(got.Sites) != 2 {
		t.Fatalf("%+v", got)
	}
	l.send(boss, management.TeamDisable, management.AccountInput{ID: id}, "account_saved")
	if got := l.try(in.Email, nextPassword, ""); got.Code != "login" {
		t.Fatal(got.Code)
	}
	l.at = l.at.Add(time.Minute)
	l.send(boss, management.TeamEnable, management.AccountInput{ID: id}, "account_saved")
	l.send(boss, management.TeamPassword, management.AccountInput{ID: id, NewPassword: []byte(testPassword)}, "account_saved")
	session := l.signIn(id)
	l.send(boss, management.TeamFactorOff, management.AccountInput{ID: id}, "two_factor_off")

	r := l.ask(boss, management.TeamRead, "")
	r.Origin, r.Proof = "", ""
	team := l.check(r, management.TeamRead).Team.Items
	if len(team) != 2 || team[slices.IndexFunc(team, func(m management.Member) bool { return m.ID == id })].Name != "Kofi B." {
		t.Fatalf("%+v", team)
	}
	l.send(boss, management.TeamRemove, management.AccountInput{ID: id}, "account_saved")
	if got := l.admitted(session, "environment", l.own); got != "session" {
		t.Fatal(got)
	}
	l.send(boss, management.TeamRemove, management.AccountInput{ID: id}, "not_found")
	for _, want := range []string{"account.add manager", "account.role manager_to_user", "account.sites success", "account.disable success", "account.enable success", "account.password success", "account.remove user"} {
		event, outcome, _ := strings.Cut(want, " ")
		assertCount(t, l.s.db, 1, "audit WHERE actor=? AND event=? AND target=? AND outcome=?", l.first.id, event, id, outcome)
	}
}

// Each refusal names the field, changes nothing, and comes before the password is
// worked on.
func TestTeamRefusals(t *testing.T) {
	l := newTeam(t)
	boss, other := l.signIn(l.first.id), l.join(RoleViewer, l.own)
	with := func(edit func(*management.AccountInput)) management.AccountInput {
		in := l.newcomer()
		edit(&in)
		return in
	}
	before := l.accountRows()
	l.hash = func(context.Context, []byte, []byte) ([]byte, error) {
		t.Fatal("worked on a password")
		return nil, nil
	}
	for name, tc := range map[string]struct {
		action, want, field string
		in                  management.AccountInput
	}{
		"no site":      {management.TeamAdd, "invalid", "sites", with(func(in *management.AccountInput) { in.Sites = nil })},
		"unknown site": {management.TeamAdd, "invalid", "sites", with(func(in *management.AccountInput) { in.Sites = []string{uuid.NewString()} })},
		"a copy":       {management.TeamAdd, "invalid", "sites", with(func(in *management.AccountInput) { in.Sites = []string{l.ownCopy} })},
		"role":         {management.TeamAdd, "invalid", "role", with(func(in *management.AccountInput) { in.Role = "owner" })},
		"name":         {management.TeamAdd, "invalid", "name", with(func(in *management.AccountInput) { in.Name = " " })},
		"email":        {management.TeamAdd, "invalid", "email", with(func(in *management.AccountInput) { in.Email = "kofi" })},
		"time zone":    {management.TeamAdd, "invalid", "timezone", with(func(in *management.AccountInput) { in.TimeZone = "Mars/Base" })},
		"password":     {management.TeamAdd, "invalid", "newPassword", with(func(in *management.AccountInput) { in.NewPassword = []byte("short") })},
		"taken":        {management.TeamAdd, "email_taken", "email", with(func(in *management.AccountInput) { in.Email = strings.ToUpper(l.email(other.id)) })},
		"no site left": {management.TeamChange, "invalid", "sites", with(func(in *management.AccountInput) { *in = l.entry(other.id); in.Sites = nil })},
		"taken too":    {management.TeamChange, "email_taken", "email", with(func(in *management.AccountInput) { *in = l.entry(other.id); in.Email = firstEmail })},
		"new password": {management.TeamPassword, "invalid", "newPassword", management.AccountInput{ID: other.id, NewPassword: []byte("short")}},
		"missing":      {management.TeamDisable, "not_found", "", management.AccountInput{ID: uuid.NewString()}},
		"no ID":        {management.TeamRemove, "invalid", "", management.AccountInput{}},
		"last role":    {management.TeamChange, "last_administrator", "", with(func(in *management.AccountInput) { *in = l.entry(l.first.id); in.Role = RoleViewer })},
		"last disable": {management.TeamDisable, "last_administrator", "", management.AccountInput{ID: l.first.id}},
		"last remove":  {management.TeamRemove, "last_administrator", "", management.AccountInput{ID: l.first.id}},
	} {
		if got := l.handle(t.Context(), l.form(boss, tc.action, tc.in)); got.Code != tc.want || got.Field != tc.field {
			t.Errorf("%s: %s %q, want %s %q", name, got.Code, got.Field, tc.want, tc.field)
		}
	}
	// No other role may do any of it, whatever the form says.
	l.hash = testHash
	for _, role := range []string{RoleViewer, RoleUser, RoleManager} {
		session := l.signIn(l.join(role).id)
		for _, action := range []string{management.TeamAdd, management.TeamChange, management.TeamPassword, management.TeamDisable, management.TeamEnable, management.TeamFactorOff, management.TeamRemove} {
			l.send(session, action, management.AccountInput{ID: other.id}, "forbidden")
		}
		for _, action := range []string{management.TeamRead, management.TeamResources} {
			r := l.ask(session, action, "")
			r.Origin = ""
			l.check(r, "forbidden")
		}
	}
	after := l.accountRows()
	for id, row := range before {
		if after[id] != row {
			t.Error("changed ", row, " to ", after[id])
		}
	}
}

// What a copy has is shown with its site, because the copy belongs to the site.
func TestTeamResourcesNameTheSite(t *testing.T) {
	l := newTeam(t)
	r := l.ask(l.signIn(l.first.id), management.TeamResources, "")
	r.Origin = ""
	got := l.check(r, "team_resources").KeptAccess.Items
	if len(got) != 1 || got[0].EnvironmentID != l.ownCopy || got[0].SiteID != l.own || got[0].CIKeys[0] != "GitHub" {
		t.Fatalf("resources = %+v", got)
	}
}

// The password and the code are judged together, and one code opens one change.
func TestTeamNeedsPasswordAndCode(t *testing.T) {
	l := newTeam(t)
	f := &factorLab{authLab: l.authLab}
	l.at = time.Unix(l.at.Unix()/codePeriod*codePeriod+10, 0)
	boss, v := l.signIn(l.first.id), l.join(RoleViewer, l.own)
	wrong := l.form(boss, management.TeamDisable, management.AccountInput{ID: v.id})
	wrong.Password = []byte("a wrong long password")
	l.check(wrong, "reauth_denied")
	l.at = l.at.Add(time.Minute)
	f.enroll(boss)
	f.confirm(boss, f.code(0), "two_factor_saved")
	l.at = l.at.Add(time.Minute)
	l.send(boss, management.TeamDisable, management.AccountInput{ID: v.id}, "code_required")
	// Both of these look the same.
	l.check(l.form(boss, management.TeamDisable, management.AccountInput{ID: v.id}, f.wrongCode()), "reauth_denied")
	l.at = l.at.Add(time.Minute)
	wrong.Code = f.code(0)
	l.check(wrong, "reauth_denied")
	l.at = l.at.Add(time.Minute)
	code := f.code(0)
	// A refused change leaves the code for the next one.
	l.check(l.form(boss, management.TeamDisable, management.AccountInput{ID: l.first.id}, code), "last_administrator")
	assertCount(t, l.s.db, 1, "accounts WHERE id=? AND enabled=1", v.id)
	l.check(l.form(boss, management.TeamDisable, management.AccountInput{ID: v.id}, code), "account_saved")
	l.check(l.form(boss, management.TeamEnable, management.AccountInput{ID: v.id}, code), "code_used")
	assertCount(t, l.s.db, 1, "accounts WHERE id=? AND enabled=0", v.id)

	// An administrator takes the second factor off somebody who lost the phone.
	l.at = l.at.Add(time.Minute)
	l.check(l.form(boss, management.TeamEnable, management.AccountInput{ID: v.id}, f.code(0)), "account_saved")
	_, err := l.s.db.Exec("INSERT INTO second_factor SELECT ?,secret,step,failures,retry,wrong,wrong_at,shown,shown_at FROM second_factor", v.id)
	must(t, err)
	l.at = l.at.Add(time.Minute)
	l.check(l.form(boss, management.TeamFactorOff, management.AccountInput{ID: v.id}, f.code(0)), "account_saved")
	assertCount(t, l.s.db, 0, "second_factor WHERE account=?", v.id)
	assertCount(t, l.s.db, 1, "second_factor WHERE account=?", l.first.id)
	l.signIn(v.id)
}

// Your own email and password need your present password and no code, also while
// two-factor login is on.
func TestOwnAccountNeedsNoCode(t *testing.T) {
	l := newTeam(t)
	f := &factorLab{authLab: l.authLab}
	l.at = time.Unix(l.at.Unix()/codePeriod*codePeriod+10, 0)
	boss := l.signIn(l.first.id)
	f.enroll(boss)
	f.confirm(boss, f.code(0), "two_factor_saved")
	l.at = l.at.Add(time.Minute)
	email := management.AccountInput{Name: "First", Email: "other@example.com", TimeZone: "UTC"}
	wrong := l.form(boss, management.AccountProfile, email)
	wrong.Password = []byte("a wrong long password")
	l.check(wrong, "reauth_denied")
	l.at = l.at.Add(time.Minute)
	l.check(l.form(boss, management.AccountProfile, email), "account_saved")
	assertCount(t, l.s.db, 1, "accounts WHERE id=? AND email='other@example.com'", l.first.id)
	l.check(l.form(boss, management.AccountPassword, management.AccountInput{NewPassword: []byte("another long password")}), "account_saved")
	assertCount(t, l.s.db, 1, "second_factor WHERE account=?", l.first.id)
}

// The administrator loses the role while the password is worked on.
func TestTeamChangeAfterOwnRoleEnded(t *testing.T) {
	l := newTeam(t)
	second := l.join(RoleAdministrator)
	session, v := l.signIn(second.id), l.join(RoleViewer, l.own)
	for n, end := range []func() error{
		func() error { return l.changes(l.first, second.id)["role"]() },
		func() error { return l.s.removeAccount(t.Context(), l.first, second.id) },
	} {
		if n == 1 {
			in := l.entry(second.id)
			in.Role, in.AllSites = RoleAdministrator, true
			l.send(l.signIn(l.first.id), management.TeamChange, in, "account_saved")
			session = l.signIn(second.id)
		}
		l.hash = func(ctx context.Context, s, p []byte) ([]byte, error) {
			l.hash = testHash
			must(t, end())
			return testHash(ctx, s, p)
		}
		if got := l.handle(t.Context(), l.form(session, management.TeamRemove, management.AccountInput{ID: v.id})); got.Code == "account_saved" {
			t.Fatal("removed an account without the role")
		}
		assertCount(t, l.s.db, 1, "accounts WHERE id=?", v.id)
	}
}

// Two administrators remove each other at the same moment. One of them stays.
func TestAdministratorsRemoveEachOther(t *testing.T) {
	l := newTeam(t)
	second := l.join(RoleAdministrator)
	a, b := l.signIn(l.first.id), l.signIn(second.id)
	one, two := l.form(a, management.TeamRemove, management.AccountInput{ID: second.id}), l.form(b, management.TeamRemove, management.AccountInput{ID: l.first.id})
	l.hash = func(ctx context.Context, s, p []byte) ([]byte, error) { // The second request begins and ends inside the first.
		l.hash = testHash
		l.hashing.Unlock()
		defer l.hashing.Lock()
		l.check(two, "account_saved")
		return testHash(ctx, s, p)
	}
	if got := l.handle(t.Context(), one); got.Code == "account_saved" {
		t.Fatal("both are gone")
	}
	assertCount(t, l.s.db, 1, "accounts WHERE id=? AND role='administrator' AND enabled=1", second.id)
	assertCount(t, l.s.db, 1, "accounts")
}

// An open page, an upload, a log that is followed and a waiting job: each next
// request is judged by the role and the sites of that moment.
func TestRightsChangeMidway(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*teamLab, *management.AccountInput)
		want map[string]string
		job  string
	}{
		{"role", func(_ *teamLab, in *management.AccountInput) { in.Role = RoleViewer },
			map[string]string{"settings": "forbidden", "logs": "forbidden", "upload_piece": "forbidden", "environment": ""}, "cancelled"},
		{"sites", func(l *teamLab, in *management.AccountInput) { in.Sites = []string{l.foreign} },
			map[string]string{"settings": "not_found", "logs": "not_found", "environment": "not_found"}, "cancelled"},
		{"name", func(_ *teamLab, in *management.AccountInput) { in.Name = "Another Name" },
			map[string]string{"settings": "", "logs": "", "upload_piece": "", "environment": ""}, "queued"},
		{"remove", nil,
			map[string]string{"settings": "session", "logs": "session", "upload_piece": "session", "environment": "session"}, "cancelled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newTeam(t)
			boss, v := l.signIn(l.first.id), l.join(RoleManager, l.own)
			session, upload, job := l.signIn(v.id), uuid.NewString(), l.queueFor(v, "restart", l.own)
			_, err := l.s.db.Exec("INSERT INTO audit(actor,event,target,outcome) VALUES(?,'files.upload',?,'success')", v.id, upload)
			must(t, err)
			ask := func(want map[string]string) {
				t.Helper()
				for action, code := range want {
					target := l.own
					if action == "upload_piece" {
						target = upload
					}
					if got := l.admitted(session, action, target); got != code {
						t.Errorf("%s: %q, want %q", action, got, code)
					}
				}
			}
			ask(map[string]string{"settings": "", "logs": "", "upload_piece": "", "environment": ""})
			s := req("session")
			s.Session = session
			before := l.check(s, "authenticated").Person
			if tc.edit == nil {
				l.send(boss, management.TeamRemove, management.AccountInput{ID: v.id}, "account_saved")
			} else {
				in := l.entry(v.id)
				tc.edit(l, &in)
				l.send(boss, management.TeamChange, in, "account_saved")
				after := l.check(s, "authenticated").Person
				if changed := after.Access != before.Access; changed != (tc.name != "name") {
					t.Errorf("access went from %d to %d", before.Access, after.Access)
				}
			}
			ask(tc.want)
			var state string
			must(t, l.s.db.QueryRow("SELECT state FROM requests WHERE id=?", job).Scan(&state))
			if state != tc.job {
				t.Errorf("the job is %s, want %s", state, tc.job)
			}
		})
	}
}

// The account from an older release has neither name nor email. It signs in as
// before, gives both, and then signs in with the email.
func TestCompleteAccount(t *testing.T) {
	a := newAuth(t)
	l := &teamLab{authLab: a, host: &teamHost{readHost: &readHost{fake: &fake{}}, owners: map[string]string{}}}
	l.queue.host = l.host
	session := l.check(l.credentials(), "login_ok").Token
	if got := l.send(session, management.AccountComplete, management.AccountInput{Name: "Ama", Email: "ama"}, "invalid"); got.Field != "email" {
		t.Fatal(got.Field)
	}
	boss := l.send(session, management.TeamAdd, management.AccountInput{Name: "Kofi", Email: "kofi@example.com", Role: RoleViewer, AllSites: true, NewPassword: []byte(nextPassword)}, "account_incomplete")
	if boss.Field != "" {
		t.Fatal(boss.Field)
	}
	l.send(session, management.AccountComplete, management.AccountInput{Name: "Ama", Email: "Ama@Example.com"}, "account_saved")
	l.send(session, management.AccountComplete, management.AccountInput{Name: "Ama", Email: "other@example.com"}, "conflict")
	if got := l.try("ama@example.com", testPassword, ""); got.Code != "login_ok" {
		t.Fatal(got.Code)
	}
}

func TestOwnAccount(t *testing.T) {
	l := newTeam(t)
	v, other := l.join(RoleViewer, l.own), l.join(RoleViewer, l.own)
	session, second := l.signIn(v.id), l.signIn(v.id)
	job := l.queueFor(v, "restart", l.own)
	in := l.entry(v.id)
	in.ID, in.Name, in.TimeZone = other.id, "Another Name", "Africa/Accra" // The ID of somebody else counts for nothing.
	r := l.form(session, management.AccountProfile, in)
	r.Password = nil
	l.check(r, "account_saved")
	assertCount(t, l.s.db, 1, "accounts WHERE id=? AND name='Another Name' AND timezone='Africa/Accra'", v.id)
	assertCount(t, l.s.db, 0, "accounts WHERE id=? AND name='Another Name'", other.id)
	// Another email needs the password.
	in.Email = "next@example.com"
	r = l.form(session, management.AccountProfile, in)
	r.Password = nil
	l.check(r, "reauth_required")
	r.Password = []byte("a wrong long password")
	l.check(r, "reauth_denied")
	l.at = l.at.Add(time.Minute)
	in.Email = l.email(other.id)
	// Only somebody who knows the password hears that an email has an account.
	r = l.form(session, management.AccountProfile, in)
	r.Password = []byte("a wrong long password")
	l.check(r, "reauth_denied")
	l.at = l.at.Add(time.Minute)
	l.send(session, management.AccountProfile, in, "email_taken")
	in.Email = "next@example.com"
	l.send(session, management.AccountProfile, in, "account_saved")
	// So does another password. It ends the other sessions and keeps the job.
	r = l.form(session, management.AccountPassword, management.AccountInput{NewPassword: []byte(nextPassword)})
	r.Password = []byte("a wrong long password")
	l.check(r, "reauth_denied")
	l.at = l.at.Add(time.Minute)
	if got := l.send(session, management.AccountPassword, management.AccountInput{NewPassword: []byte("short")}, "invalid"); got.Field != "newPassword" {
		t.Fatal(got.Field)
	}
	l.send(session, management.AccountPassword, management.AccountInput{NewPassword: []byte(nextPassword)}, "account_saved")
	if got := l.admitted(second, "environment", l.own); got != "session" {
		t.Fatal(got)
	}
	if got := l.admitted(session, "environment", l.own); got != "" {
		t.Fatal(got)
	}
	assertCount(t, l.s.db, 1, "requests WHERE id=? AND state='queued'", job)
	if got := l.try("next@example.com", nextPassword, ""); got.Code != "login_ok" {
		t.Fatal(got.Code)
	}
	// Somebody can never change the own role or sites this way.
	assertCount(t, l.s.db, 1, "accounts WHERE id=? AND role='viewer' AND all_sites=0 AND notify=1", v.id)
	l.send(session, management.AccountNotify, management.AccountInput{}, "account_saved")
	assertCount(t, l.s.db, 1, "accounts WHERE id=? AND notify=0", v.id)
	l.send(session, management.AccountNotify, management.AccountInput{Notify: true}, "account_saved")
	assertCount(t, l.s.db, 1, "accounts WHERE id=? AND notify=1", v.id)
}

func TestOwnSessions(t *testing.T) {
	l := newTeam(t)
	l.host.mail = true
	v := l.join(RoleViewer, l.own)
	in := func(browser, address string) string {
		r := l.credentials()
		r.Email, r.Browser = l.email(v.id), browser
		token := l.check(r, "login_ok").Token
		d := digest(token)
		_, err := l.s.db.Exec("UPDATE sessions SET address=? WHERE digest=?", shownAddress(address), d[:])
		must(t, err)
		return token
	}
	stranger := l.signIn(l.first.id)
	here := in("Firefox on macOS", "::ffff:192.0.2.7")
	l.at = l.at.Add(time.Minute)
	phone, third := in("Safari on iPhone", "not an address"), in(strings.Repeat("x", 80), "")
	read := func(session string) *management.OwnAccount {
		t.Helper()
		r := l.ask(session, management.AccountRead, "")
		r.Origin, r.Proof = "", ""
		return l.check(r, management.AccountRead).Account
	}
	got := read(here)
	if !got.Notify || !got.EmailReady || !slices.Equal(got.Sites, []string{l.own}) || len(got.Sessions) != 3 {
		t.Fatalf("%+v", got)
	}
	var current, other management.OwnSession
	for _, s := range got.Sessions {
		switch {
		case s.Current:
			current = s
		case s.Browser != "":
			other = s
		}
	}
	if current.Browser != "Firefox on macOS" || current.Address != "192.0.2.7" || other.Browser != "Safari on iPhone" || other.Address != "" {
		t.Fatalf("%+v", got.Sessions)
	}
	// The name of a session of somebody else ends nothing.
	l.send(here, management.SessionEnd, management.AccountInput{ID: read(stranger).Sessions[0].ID}, "not_found")
	l.send(here, management.SessionEnd, management.AccountInput{ID: other.ID}, "account_saved")
	if got := l.admitted(phone, "environment", l.own); got != "session" {
		t.Fatal(got)
	}
	l.send(here, management.SessionsEnd, management.AccountInput{}, "account_saved")
	if got := l.admitted(third, "environment", l.own); got != "session" {
		t.Fatal(got)
	}
	if got := read(here); len(got.Sessions) != 1 {
		t.Fatalf("%+v", got.Sessions)
	}
	l.send(here, management.SessionEnd, management.AccountInput{ID: current.ID}, "logout_ok")
	if got := l.admitted(here, "environment", l.own); got != "session" {
		t.Fatal(got)
	}
	l.admitted(stranger, "environment", l.own)
}

// The idle time is a setting of the server. Twelve hours after the sign-in every
// session ends.
func TestIdleTime(t *testing.T) {
	for _, minutes := range []int{15, 30, 60} {
		l := newTeam(t)
		_, err := l.s.db.Exec("UPDATE access SET idle_minutes=?", minutes)
		must(t, err)
		session, begun := l.signIn(l.first.id), l.at
		s := req("session")
		s.Session = session
		idle := time.Duration(minutes) * time.Minute
		if got := l.check(s, "authenticated").Expiry; got != begun.Add(idle).Unix() {
			t.Fatal(minutes, got-begun.Unix())
		}
		for l.at.Sub(begun) < maxLife-idle {
			l.at = l.at.Add(idle - time.Minute)
			r := l.ask(session, management.AccountRead, "")
			r.Origin = ""
			l.check(r, management.AccountRead)
		}
		if got := l.check(s, "authenticated").Expiry; got > begun.Add(maxLife).Unix() {
			t.Fatal("no hard end")
		}
		l.at = begun.Add(maxLife)
		l.check(s, "challenge")
		session = l.signIn(l.first.id)
		l.at = l.at.Add(idle)
		if got := l.admitted(session, "jobs", ""); got != "session" {
			t.Fatal(minutes, got)
		}
	}
	l := newTeam(t)
	if _, err := l.s.db.Exec("UPDATE access SET idle_minutes=45"); err == nil {
		t.Fatal("took a time that the page does not offer")
	}
}

func TestAuditNamesAndFilter(t *testing.T) {
	l := newTeam(t)
	v, gone := l.join(RoleManager, l.own), l.join(RoleManager)
	for _, e := range []struct{ actor, target string }{{v.id, l.own}, {gone.id, l.own}, {gone.id, l.foreign}, {CIActor, l.own}, {localActor, l.foreign}} {
		_, err := l.s.db.Exec("INSERT INTO audit(actor,event,target,outcome) VALUES(?,'env-set.accepted',?,'success')", e.actor, e.target)
		must(t, err)
	}
	boss, mine := l.signIn(l.first.id), l.signIn(v.id)
	l.send(boss, management.TeamRemove, management.AccountInput{ID: gone.id}, "account_saved")
	read := func(session, view string) *management.AuditList {
		t.Helper()
		r := l.ask(session, "audit", "")
		r.Origin, r.Proof, r.View = "", "", view
		return l.check(r, "audit").Audit
	}
	restarts := func(list *management.AuditList) (out []string) {
		for _, e := range list.Items {
			if e.Event == "env-set.accepted" {
				who := e.Actor
				if e.Person != nil {
					who = e.Person.Name
					if e.Person.Removed {
						who += " (removed)"
					}
				}
				out = append(out, who)
			}
		}
		slices.Sort(out)
		return out
	}
	for view, want := range map[string][]string{
		"":                       {"Somebody", "Somebody (removed)", "Somebody (removed)", "ci", "server"},
		gone.id + "/":            {"Somebody (removed)", "Somebody (removed)"},
		gone.id + "/" + l.own:    {"Somebody (removed)"},
		"ci/":                    {"ci"},
		"terminal/" + l.own:      nil,
		"/" + l.foreign:          {"Somebody (removed)", "server"},
		uuid.NewString() + "/":   nil,
		"anonymous/" + l.foreign: nil,
	} {
		if got := restarts(read(boss, view)); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", view, got, want)
		}
	}
	// Somebody with one site sees only that one, whatever the filter says.
	if got := restarts(read(mine, "/"+l.foreign)); got != nil {
		t.Fatal(got)
	}
	if got := restarts(read(mine, "")); len(got) != 3 {
		t.Fatal(got)
	}
	for _, bad := range []string{"x/", "/x", l.own, "root' OR 1=1/"} {
		r := l.ask(boss, "audit", "")
		r.Origin, r.Proof, r.View = "", "", bad
		l.check(r, "invalid")
	}
	list := read(boss, "")
	if n := slices.IndexFunc(list.Items, func(e management.AuditEvent) bool { return e.Event == "account.remove" }); n < 0 ||
		list.Items[n].About == nil || list.Items[n].About.Name != "Somebody" || !list.Items[n].About.Removed || list.Items[n].Person.Name != "First" {
		t.Fatalf("%+v", list.Items)
	}
	if !slices.ContainsFunc(list.People, func(p management.PersonRef) bool { return p.ID == gone.id && p.Removed }) || slices.ContainsFunc(list.People, func(p management.PersonRef) bool { return p.ID == CIActor }) {
		t.Fatalf("%+v", list.People)
	}
	text := l.downloadAudit(boss)
	if !strings.Contains(text, `"actorName":"Somebody (removed)"`) || !strings.Contains(text, `"person":"Somebody (removed)"`) {
		t.Fatal(text)
	}
	if text = l.downloadAudit(mine); strings.Contains(text, l.foreign) || strings.Contains(text, "account.") || !strings.Contains(text, `"actorName":"Somebody"`) {
		t.Fatal(text)
	}
}

// Jobs and deployments carry the name, also after the person is gone.
func TestNamesInJobsAndReleases(t *testing.T) {
	l := newTeam(t)
	v := l.join(RoleManager, l.own)
	job := l.queueFor(v, "restart", l.own)
	local := submit(t, l.queue, request("backup")).ID
	releases := []management.Release{{Request: job}, {Request: local, Source: "operator"}, {Source: "operator"}, {Request: uuid.NewString()}}
	name := func() {
		t.Helper()
		must(t, l.s.nameReleases(t.Context(), pointers(releases, func(r *management.Release) *management.Release { return r })))
	}
	if name(); releases[0].Person == nil || releases[0].Person.Name != "Somebody" || releases[1].Person != nil || releases[1].Source != "terminal" || releases[2].Person != nil || releases[3].Person != nil {
		t.Fatalf("%+v", releases)
	}
	must(t, l.s.removeAccount(t.Context(), l.first, v.id))
	if name(); !releases[0].Person.Removed {
		t.Fatalf("%+v", releases[0].Person)
	}
	r := l.ask(l.signIn(l.first.id), "jobs", "")
	r.View = "all"
	r.Origin, r.Proof = "", ""
	for _, j := range l.check(r, "jobs").Jobs.Items {
		if j.ID == job && (j.Person == nil || !j.Person.Removed) || j.ID == local && j.Person != nil {
			t.Fatalf("%+v", j)
		}
	}
}
