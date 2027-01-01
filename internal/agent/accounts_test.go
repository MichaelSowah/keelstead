// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
)

func TestAccountInput(t *testing.T) {
	good := Account{Name: " Ama Mensah ", Email: " Ama@Example.COM", Role: RoleUser, TimeZone: "Africa/Accra", Sites: []string{"b0000000-0000-4000-8000-000000000000", "a0000000-0000-4000-8000-000000000000", "b0000000-0000-4000-8000-000000000000"}}
	got, err := good.clean()
	must(t, err)
	if got.Name != "Ama Mensah" || got.Email != "ama@example.com" || len(got.Sites) != 2 || got.Sites[0][0] != 'a' {
		t.Fatalf("%+v", got)
	}
	// An administrator always has all sites, and then there is no list.
	good.Role = RoleAdministrator
	if got, err = good.clean(); err != nil || !got.AllSites || len(got.Sites) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	for name, edit := range map[string]func(*Account){
		"no email": func(c *Account) { c.Email = "" }, "no at": func(c *Account) { c.Email = "ama" }, "name in email": func(c *Account) { c.Email = "Ama <ama@example.com>" },
		"two lines": func(c *Account) { c.Email = "ama@example.com\nx" }, "long email": func(c *Account) { c.Email = strings.Repeat("a", 250) + "@example.com" },
		"no name": func(c *Account) { c.Name = " " }, "long name": func(c *Account) { c.Name = strings.Repeat("é", 81) }, "control": func(c *Account) { c.Name = "a\x1b[2J" },
		"role": func(c *Account) { c.Role = "owner" }, "no role": func(c *Account) { c.Role = "" },
		"zone": func(c *Account) { c.TimeZone = "Mars/Base" }, "local zone": func(c *Account) { c.TimeZone = "Local" }, "path": func(c *Account) { c.TimeZone = "../etc" },
		"site": func(c *Account) { c.Role, c.Sites = RoleUser, []string{"one.test"} },
	} {
		c := good
		edit(&c)
		if _, err := c.clean(); err == nil {
			t.Error(name)
		}
	}
}

// Until the first account has an email, nobody could tell two apart.
func TestSecondAccountNeedsNamedFirst(t *testing.T) {
	l := newAuth(t)
	first := person(t, l.s)
	second := Account{Name: "Second", Email: "second@example.com", Role: RoleViewer, AllSites: true}
	if _, err := l.s.addAccount(t.Context(), first, second, []byte(testPassword), testHash); !errors.Is(err, errUnnamed) {
		t.Fatal(err)
	}
	assertCount(t, l.s.db, 1, "accounts")
	must(t, l.s.changeAccount(t.Context(), first, Account{ID: first.id, Name: "First", Email: firstEmail, Role: RoleAdministrator, Enabled: true}))
	// A name and an email end no session and no job.
	assertCount(t, l.s.db, 1, "accounts WHERE generation=?", first.generation)
	_, err := l.s.addAccount(t.Context(), first, second, []byte(testPassword), testHash)
	must(t, err)
	second.Email = strings.ToUpper(second.Email)
	if _, err = l.s.addAccount(t.Context(), first, second, []byte(testPassword), testHash); !errors.Is(err, errEmailTaken) {
		t.Fatal(err)
	}
	if _, err = l.s.addAccount(t.Context(), first, Account{Name: "x", Email: "x@example.com", Role: RoleUser}, []byte("short"), testHash); err == nil {
		t.Fatal("short password")
	}
}

func TestOnlyAdministratorsChangeAccounts(t *testing.T) {
	l := newTeam(t)
	target := l.join(RoleViewer)
	before := l.accountRows()
	for _, by := range []visitor{l.join(RoleManager), l.join(RoleUser), {id: uuid.NewString(), generation: 1}, {id: l.first.id, generation: l.first.generation + 1}} {
		for name, change := range l.changes(by, target.id) {
			if err := change(); !errors.Is(err, errNotAllowed) {
				t.Errorf("%s by %q: %v", name, by.role, err)
			}
		}
	}
	after := l.accountRows()
	for id, row := range before {
		if after[id] != row {
			t.Error("changed ", row, " to ", after[id])
		}
	}
}

// changes has everything that one person can do to the account of another.
func (l *teamLab) changes(by visitor, id string) map[string]func() error {
	ctx, c := l.t.Context(), Account{ID: id, Name: "Changed", Email: l.email(id), Role: RoleUser, AllSites: true, Enabled: true}
	disabled := c
	disabled.Enabled = false
	return map[string]func() error{
		"add": func() error {
			_, err := l.s.addAccount(ctx, by, Account{Name: "New", Email: uuid.NewString() + "@example.com", Role: RoleViewer}, []byte(testPassword), testHash)
			return err
		},
		"role":     func() error { return l.s.changeAccount(ctx, by, c) },
		"disable":  func() error { return l.s.changeAccount(ctx, by, disabled) },
		"password": func() error { return l.s.setPassword(ctx, by, id, []byte(testPassword+"!"), testHash) },
		"remove":   func() error { return l.s.removeAccount(ctx, by, id) },
	}
}

func (l *teamLab) accountRows() map[string]string {
	l.t.Helper()
	rows, err := l.s.db.Query("SELECT id,name||email||role||all_sites||enabled||generation||hex(verifier) FROM accounts")
	must(l.t, err)
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, all string
		must(l.t, rows.Scan(&id, &all))
		out[id] = all
	}
	return out
}

func TestLastAdministratorStays(t *testing.T) {
	l := newTeam(t)
	l.join(RoleManager)
	gone := l.join(RoleAdministrator)
	c := Account{ID: gone.id, Name: "Away", Email: l.email(gone.id), Role: RoleAdministrator}
	must(t, l.s.changeAccount(t.Context(), l.first, c)) // Disabled, so it does not count.
	for name, change := range l.changes(l.first, l.first.id) {
		if name == "add" || name == "password" {
			continue
		}
		if err := change(); !errors.Is(err, ErrLastAdministrator) {
			t.Errorf("%s: %v", name, err)
		}
	}
	assertCount(t, l.s.db, 1, "accounts WHERE id=? AND enabled=1 AND role='administrator' AND generation=?", l.first.id, l.first.generation)
	c.Enabled = true
	must(t, l.s.changeAccount(t.Context(), l.first, c))
	must(t, l.s.removeAccount(t.Context(), l.first, l.first.id))
	assertCount(t, l.s.db, 1, "active_accounts WHERE role='administrator'")
}

// Two administrators end each other at the same moment, over two connections as
// the agent and the terminal have them. One always stays.
func TestAdministratorsEndEachOther(t *testing.T) {
	for round := range 24 {
		l := newTeam(t)
		second := l.join(RoleAdministrator)
		var path string
		must(t, l.s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path))
		db, err := queueDB(path, false)
		must(t, err)
		other := &teamLab{authLab: &authLab{t: t, authenticator: &authenticator{s: &store{db: db, key: l.s.key}}}}
		names := []string{"role", "disable", "remove"}
		a, b := l.changes(l.first, second.id)[names[round%3]], other.changes(second, l.first.id)[names[round/3%3]]
		var start, done sync.WaitGroup
		results := make([]error, 2)
		start.Add(1)
		for i, change := range []func() error{a, b} {
			done.Go(func() { start.Wait(); results[i] = change() })
		}
		start.Done()
		done.Wait()
		must(t, db.Close())
		won := 0
		for _, err := range results {
			if err == nil {
				won++
			} else if !errors.Is(err, errNotAllowed) {
				t.Fatal(err)
			}
		}
		if won != 1 {
			t.Fatal("both or none: ", results)
		}
		assertCount(t, l.s.db, 1, "active_accounts WHERE role='administrator'")
	}
}

// queueFor adds a job of an account on a site, as if it was just accepted.
func (l *teamLab) queueFor(v visitor, op, environment string) string {
	l.t.Helper()
	b := Binding{Server: uuid.NewString(), Inventory: uuid.NewString(), Environment: environment}
	return syntheticFor(l.t, l.s, op, request(op), b, v.id, v.generation).Job
}

// A change of one person stops the waiting jobs of that person, and nothing else.
func TestChangeStopsOnlyOwnJobs(t *testing.T) {
	for _, name := range []string{"role", "disable", "password", "remove", "revoke", "reset", "sites", "name"} {
		t.Run(name, func(t *testing.T) {
			l := newTeam(t)
			v, other := l.join(RoleManager, l.own), l.join(RoleManager)
			session, kept := l.signIn(v.id), l.signIn(other.id)
			mine, running := l.queueFor(v, "restart", l.own), l.queueFor(v, "stop", l.foreign)
			theirs, admins := l.queueFor(other, "restart", l.ownCopy), l.queueFor(l.first, "start", l.foreignCopy)
			local := submit(t, l.queue, request("backup")).ID
			_, err := l.s.db.Exec("UPDATE requests SET state='running' WHERE id=?", running)
			must(t, err)
			switch name {
			case "revoke":
				must(t, l.admin.Revoke(t.Context(), l.email(v.id)))
			case "reset":
				must(t, l.admin.reset(t.Context(), l.email(v.id), []byte(testPassword), testHash))
			case "sites":
				must(t, l.s.changeAccount(t.Context(), l.first, Account{ID: v.id, Name: "Somebody", Email: l.email(v.id), Role: RoleManager, Sites: []string{l.foreign}, Enabled: true}))
			case "name":
				must(t, l.s.changeAccount(t.Context(), l.first, Account{ID: v.id, Name: "New Name", Email: "new@example.com", Role: RoleManager, Sites: []string{l.own}, Enabled: true}))
			default:
				must(t, l.changes(l.first, v.id)[name]())
			}
			want := Cancelled
			if name == "name" {
				want = "queued"
			}
			state(t, l.queue, mine, want)
			state(t, l.queue, running, "running")
			for _, id := range []string{theirs, admins, local} {
				state(t, l.queue, id, "queued")
			}
			assertCount(t, l.s.db, 2, "api_actions WHERE state='queued' AND job IN (?,?)", theirs, admins)
			// Only a new password, a disabled account and the end of it sign somebody out.
			open := name == "role" || name == "sites" || name == "name"
			if got := l.admitted(session, "environments", "") == ""; got != open {
				t.Fatal("session goes on: ", got)
			}
			if l.admitted(kept, "environments", "") != "" {
				t.Fatal("signed out another person")
			}
		})
	}
}

// A job asks for its account again when it starts, even if nothing stopped it
// before.
func TestWaitingJobAsksAgain(t *testing.T) {
	for _, name := range []string{"unchanged", "role", "disable", "remove", "closed"} {
		l := newTeam(t)
		v := l.join(RoleManager)
		id := l.queueFor(v, "restart", l.own)
		_, err := l.s.db.Exec("UPDATE requests SET state='waiting' WHERE id=?; DROP TRIGGER account_withdraw", id)
		must(t, err)
		switch name {
		case "closed":
			_, err = l.s.db.Exec("UPDATE access SET enabled=0")
			must(t, err)
		case "role", "disable", "remove":
			must(t, l.changes(l.first, v.id)[name]())
		}
		ok, err := l.s.startJob(Job{ID: id, Operation: "restart", Started: now()})
		must(t, err)
		if ok != (name == "unchanged") {
			t.Errorf("%s: started %t", name, ok)
		}
	}
}

// A backup that already runs may still send what it made when somebody gets
// another role. Root in the terminal stops also that.
func TestRunningJobFinishes(t *testing.T) {
	for _, name := range []string{"role", "remove", "disable", "password", "revoke", "close"} {
		l := newTeam(t)
		v := l.join(RoleManager)
		h := &scopeLab{authLab: l.authLab, actor: v.id, generation: v.generation, server: serverBinding(uuid.NewString(), uuid.NewString())}
		h.first = h.server
		h.first.Environment = l.own
		running, later := h.add("site-backup-offsite", h.first), h.add("site-push", h.first)
		h.claim(running, true)
		switch name {
		case "revoke":
			must(t, l.admin.Revoke(t.Context(), l.email(v.id)))
		case "close":
			must(t, l.admin.Control(t.Context(), "api.disable"))
		default:
			must(t, l.changes(l.first, v.id)[name]())
		}
		ok, err := l.s.published(t.Context(), running.Job)
		must(t, err)
		if !ok {
			t.Fatal("lost the backup")
		}
		ok, err = l.s.claimTransfer(t.Context(), running.Job)
		must(t, err)
		if want := name != "revoke" && name != "close"; ok != want {
			t.Errorf("%s: went on %t", name, ok)
		}
		state(t, l.queue, later.Job, Cancelled)
	}
}

func TestRemovedAccount(t *testing.T) {
	l := newTeam(t)
	v := l.join(RoleManager, l.own)
	email := l.email(v.id)
	must(t, l.changes(l.first, v.id)["role"]())
	must(t, l.s.removeAccount(t.Context(), l.first, v.id))
	for _, table := range []string{"accounts WHERE id=?", "sessions WHERE account=?", "account_sites WHERE account=?", "second_factor WHERE account=?"} {
		assertCount(t, l.s.db, 0, table, v.id)
	}
	// The name stays for the audit trail, and the email is free again.
	assertCount(t, l.s.db, 1, "former_accounts WHERE id=? AND name='Changed'", v.id)
	_, err := l.s.addAccount(t.Context(), l.first, Account{Name: "Next", Email: email, Role: RoleViewer}, []byte(testPassword), testHash)
	must(t, err)
	assertCount(t, l.s.db, 0, "accounts WHERE id=?", v.id)
	for _, want := range []string{"account.add manager", "account.edit success", "account.role manager_to_user", "account.sites success", "account.remove user"} {
		event, outcome, _ := strings.Cut(want, " ")
		assertCount(t, l.s.db, 1, "audit WHERE actor=? AND event=? AND target=? AND outcome=?", l.first.id, event, v.id, outcome)
	}
	if err := l.s.removeAccount(t.Context(), l.first, v.id); !errors.Is(err, errNoAccount) {
		t.Fatal(err)
	}
}

// The day a staging copy ends goes to the administrator who removes the person. A
// copy must not stay longer than somebody chose.
func TestRemovalHandsOverEndDates(t *testing.T) {
	for _, after := range []string{"", "first again", "another role", "tampered"} {
		l := newTeam(t)
		second, third := l.join(RoleAdministrator), l.join(RoleAdministrator)
		v := l.join(RoleManager)
		h := &scopeLab{authLab: l.authLab, actor: v.id, generation: v.generation, server: serverBinding(uuid.NewString(), uuid.NewString())}
		h.first, h.stage = h.server, h.server
		h.first.Environment, h.stage.Environment = l.own, l.ownCopy
		h.stage.Source = &UploadSource{Version: 1, Production: l.own, ProductionRevision: 2, Baseline: uuid.NewString()}
		facts := h.facts()
		a := h.policy(facts, "stage-expire-14", Success)
		due := a.Accepted + 14*86400
		want, deadline, claims := a.Job, due, 1
		must(t, l.s.removeAccount(t.Context(), second, v.id))
		switch after {
		case "first again": // From one to the next, more than once.
			must(t, l.s.removeAccount(t.Context(), l.first, second.id))
			must(t, l.s.removeAccount(t.Context(), third, l.first.id))
		case "another role": // Then somebody has to choose the day again.
			must(t, l.changes(l.first, second.id)["role"]())
			want, deadline, claims = "renew", 0, 0
		case "tampered":
			_, err := l.s.db.Exec("UPDATE expiry_owners SET account=?,generation=?", third.id, third.generation)
			must(t, err)
			if _, _, err = readExpiry(t, l.s, facts); err == nil {
				t.Fatal("accepted an owner that the agent did not write")
			}
			continue
		}
		got, day, err := readExpiry(t, l.s, facts)
		must(t, err)
		if got != want || day != deadline {
			t.Fatalf("%q: %s on %d, want %s on %d", after, got, day, want, deadline)
		}
		list, err := l.queue.deadlines(t.Context(), due)
		must(t, err)
		if len(list) != claims {
			t.Fatalf("%q: %d copies due", after, len(list))
		}
		if claims == 0 {
			continue
		}
		// And the copy really ends on that day.
		p := management.DeploymentPlan{Action: timedRetire, Domain: a.Domain, Revision: 2, Plan: testDigest}
		b := Binding{Environment: facts.stage, Server: facts.server, Inventory: facts.inventory, Pair: &Pair{Version: 1, Production: facts.parent, Stage: facts.stage, Baseline: facts.baseline, ProductionRevision: 4, StageRevision: p.Revision}}
		must(t, l.queue.claimExpiry(t.Context(), a.Job, p, b, due))
		owner := second.id
		if after != "" {
			owner = third.id
		}
		assertCount(t, l.s.db, 1, "requests WHERE operation=? AND actor=? AND state='queued'", timedRetire, owner)
	}
}

func (l *teamLab) try(email, password, code string) management.Response {
	l.t.Helper()
	c := l.check(req("session"), "challenge")
	r := req("login")
	r.Challenge, r.Proof, r.Email, r.Password, r.Code = c.Challenge, c.Proof, email, []byte(password), []byte(code)
	return l.handle(l.t.Context(), r)
}

func TestLoginWithEmail(t *testing.T) {
	l := newTeam(t)
	v := l.join(RoleManager, l.own)
	if c := l.check(req("session"), "challenge"); !c.EmailLogin || c.TwoFactor || c.Person != nil {
		t.Fatalf("%+v", c)
	}
	got := l.try(" "+strings.ToUpper(l.email(v.id)), testPassword, "")
	if got.Code != "login_ok" {
		t.Fatal(got.Code)
	}
	r := req("session")
	r.Session = got.Token
	me := l.check(r, "authenticated").Person
	if me == nil || me.Name != "Somebody" || me.Email != l.email(v.id) || me.Role != RoleManager || me.AllSites || !slices.Contains(me.Rights, rightConfigure) || slices.Contains(me.Rights, rightServer) || slices.Contains(me.Rights, rightAdd) {
		t.Fatalf("%+v", me)
	}
	// Now that emails exist, a login has to name one.
	if got = l.try("", testPassword, ""); got.Code != "invalid" {
		t.Fatal(got.Code)
	}
	if got = l.try("not an email", testPassword, ""); got.Code != "invalid" {
		t.Fatal(got.Code)
	}
	must(t, l.changes(l.first, v.id)["disable"]())
	if got = l.try(l.email(v.id), testPassword, ""); got.Code != "login" {
		t.Fatal("disabled: ", got.Code)
	}
}

// The account of an earlier release signs in as before until it has an email.
func TestLoginBeforeEmail(t *testing.T) {
	l := &teamLab{authLab: newAuth(t)}
	c := l.check(req("session"), "challenge")
	if c.EmailLogin {
		t.Fatal("asks for an email that nobody has")
	}
	got := l.try("", testPassword, "")
	if got.Code != "login_ok" {
		t.Fatal(got.Code)
	}
	r := req("session")
	r.Session = got.Token
	if me := l.check(r, "authenticated").Person; me.Email != "" || me.Role != RoleAdministrator || !me.AllSites || len(me.Rights) != 13 {
		t.Fatalf("%+v", me)
	}
}

// Nobody can find out which emails have an account: the same answers, the same
// waits and the same work.
func TestUnknownEmailLooksTheSame(t *testing.T) {
	l := newTeam(t)
	known, disabled, factor := l.join(RoleUser), l.join(RoleUser), l.join(RoleUser)
	must(t, l.changes(l.first, disabled.id)["disable"]())
	sealed, err := l.s.sealFactor(factor.id, bytes.Repeat([]byte{5}, 20))
	must(t, err)
	_, err = l.s.db.Exec("INSERT INTO second_factor(account,secret,step) VALUES(?,?,1)", factor.id, sealed)
	must(t, err)
	hashes := 0
	l.hash = func(ctx context.Context, salt, pw []byte) ([]byte, error) { hashes++; return testHash(ctx, salt, pw) }
	answers := map[string]string{}
	for name, email := range map[string]string{"known": l.email(known.id), "disabled": l.email(disabled.id), "two-factor": l.email(factor.id), "unknown": "nobody@example.com"} {
		l.at = l.at.Add(time.Hour)
		hashes = 0
		var out strings.Builder
		for i := range 10 {
			code := ""
			if i%2 == 1 {
				code = "123456"
			}
			r := l.try(email, "a wrong long password", code)
			fmt.Fprintf(&out, "%s %d %v %d; ", r.Code, r.Retry, r.Warning, hashes)
			if i%3 == 2 {
				l.at = l.at.Add(40 * time.Second)
			}
		}
		answers[name] = out.String()
	}
	for name, got := range answers {
		if got != answers["unknown"] {
			t.Errorf("%s:\n%s\nunknown:\n%s", name, got, answers["unknown"])
		}
	}
	if !strings.Contains(answers["unknown"], "throttled") {
		t.Fatal(answers["unknown"])
	}
	// The right password without a code says no more.
	l.at = l.at.Add(time.Hour)
	if got := l.try(l.email(factor.id), testPassword, ""); got.Code != "login" || got.Warning != nil {
		t.Fatal(got)
	}
	// Nothing of an unknown email is kept that somebody could read.
	l.at = l.at.Add(time.Hour)
	l.try("nobody@example.com", "a wrong long password", "")
	l.try("somebody@example.com", "a wrong long password", "")
	assertCount(t, l.s.db, 2, "unknown_logins")
	var found bool
	must(t, l.s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM unknown_logins WHERE instr(email,CAST('nobody' AS BLOB)))").Scan(&found))
	if found {
		t.Fatal("kept the email")
	}
	l.at = l.at.Add(2 * failureLife)
	l.try("other@example.com", "a wrong long password", "")
	assertCount(t, l.s.db, 1, "unknown_logins")
}

// The wait after wrong passwords belongs to one account.
func TestWaitsPerAccount(t *testing.T) {
	l := newTeam(t)
	a, b := l.join(RoleUser), l.join(RoleUser)
	for range 3 {
		l.try(l.email(a.id), "a wrong long password", "")
		l.at = l.at.Add(5 * time.Second)
	}
	l.try(l.email(a.id), "a wrong long password", "")
	if got := l.try(l.email(a.id), testPassword, ""); got.Code != "throttled" || got.Retry < 1 {
		t.Fatal(got)
	}
	if got := l.try(l.email(b.id), testPassword, ""); got.Code != "login_ok" {
		t.Fatal(got)
	}
	l.at = l.at.Add(time.Minute)
	if got := l.try(l.email(a.id), testPassword, ""); got.Code != "login_ok" {
		t.Fatal(got)
	}
	// The sign-in does not start the count again, as it would not for an email that
	// nobody has.
	if got := l.try(l.email(a.id), "a wrong long password", ""); got.Code != "login" || got.Retry != 16 {
		t.Fatal(got)
	}
}

// Each person has their own second factor, and the key of one is of no use to
// another.
func TestTwoFactorPerAccount(t *testing.T) {
	l := newTeam(t)
	a, b := l.join(RoleUser), l.join(RoleViewer)
	f := &factorLab{authLab: l.authLab}
	l.at = time.Unix(l.at.Unix()/codePeriod*codePeriod+10, 0)
	session := l.signIn(a.id)
	f.enroll(session)
	f.confirm(session, f.code(0), "two_factor_saved")
	l.at = l.at.Add(2 * codePeriod * time.Second)
	if got := l.try(l.email(b.id), testPassword, ""); got.Code != "login_ok" {
		t.Fatal(got)
	}
	if got := l.try(l.email(a.id), testPassword, ""); got.Code != "login" {
		t.Fatal(got)
	}
	l.at = l.at.Add(time.Minute)
	if got := l.try(l.email(a.id), testPassword, string(f.code(0))); got.Code != "login_ok" {
		t.Fatal(got)
	}
	_, err := l.s.db.Exec("INSERT INTO second_factor SELECT ?,secret,step,failures,retry,wrong,wrong_at,shown,shown_at FROM second_factor", b.id)
	must(t, err)
	l.at = l.at.Add(time.Minute)
	if got := l.try(l.email(b.id), testPassword, string(f.code(0))); got.Code != "unavailable" {
		t.Fatal("took the key of another account: ", got.Code)
	}
	// Root takes it off one account only.
	if got, err := l.admin.RemoveTwoFactor(t.Context(), l.email(a.id)); err != nil || !got.Removed {
		t.Fatal(got, err)
	}
	assertCount(t, l.s.db, 1, "second_factor WHERE account=?", b.id)
	assertCount(t, l.s.db, 1, "sessions WHERE account=?", b.id)
	assertCount(t, l.s.db, 0, "sessions WHERE account=?", a.id)
}

// The commands for root need an email as soon as there is more than one account.
func TestTerminalNamesAccount(t *testing.T) {
	l := newTeam(t)
	ctx := t.Context()
	// One account: as in the releases before.
	must(t, l.admin.Revoke(ctx, ""))
	must(t, l.admin.reset(ctx, "", []byte(testPassword), testHash))
	l.first = l.account(l.first.id)
	v := l.join(RoleUser, l.own)
	session := l.signIn(v.id)
	for name, act := range map[string]func(string) error{
		"revoke": func(email string) error { return l.admin.Revoke(ctx, email) },
		"reset":  func(email string) error { return l.admin.reset(ctx, email, []byte(testPassword), testHash) },
		"factor": func(email string) error { _, err := l.admin.RemoveTwoFactor(ctx, email); return err },
	} {
		for _, email := range []string{"", "nobody@example.com", "wrong"} {
			if act(email) == nil {
				t.Errorf("%s %q", name, email)
			}
		}
		must(t, act(strings.ToUpper(firstEmail)))
	}
	if l.admitted(session, "environments", "") != "" {
		t.Fatal("signed out another person")
	}
	people, err := l.admin.Accounts(ctx)
	must(t, err)
	if len(people) != 2 || !slices.ContainsFunc(people, func(c Account) bool {
		return c.ID == v.id && c.Role == RoleUser && !c.AllSites && len(c.Sites) == 1 && c.Enabled
	}) {
		t.Fatalf("%+v", people)
	}
	// Closing the dashboard is for everybody.
	must(t, l.admin.Control(ctx, "api.disable"))
	assertCount(t, l.s.db, 0, "sessions")
	assertCount(t, l.s.db, 2, "accounts WHERE enabled=1")
	assertCount(t, l.s.db, 0, "active_accounts")
	if l.admin.password(ctx, false, []byte(testPassword), testHash) == nil {
		t.Fatal("a second first account")
	}
}

// Strangers at the public address can keep the helper busy. A new password from the
// terminal tries again for a while.
func TestTerminalWaitsForTheHelper(t *testing.T) {
	tries := 0
	hash := untilFree(func(context.Context, []byte, []byte) ([]byte, error) {
		if tries++; tries < 4 {
			return nil, errBusy
		}
		return []byte("done"), nil
	}, time.Minute)
	if got, err := hash(t.Context(), nil, nil); err != nil || string(got) != "done" {
		t.Fatal(err, tries)
	}
	tries = -1 << 30
	hash = untilFree(hash, 0)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := hash(ctx, nil, nil); !errors.Is(err, errBusy) {
		t.Fatal(err)
	}
	// Without a helper there is nothing to wait for.
	tries = 0
	_, err := untilFree(func(context.Context, []byte, []byte) ([]byte, error) { tries++; return nil, errHash }, time.Minute)(t.Context(), nil, nil)
	if err != errHash || tries != 1 {
		t.Fatal(err, tries)
	}
}
