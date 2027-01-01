// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
)

func TestOperatorTerminalOnly(t *testing.T) {
	f, e := os.Open(os.DevNull)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	var out bytes.Buffer
	for _, args := range [][]string{{"operator", "create"}, {"operator", "reset"}, {"operator", "create", "extra"}, {"operator", "setup"}, {"operator"}, {"operator", "two-factor"}, {"operator", "two-factor", "--remove", "extra"}, {"operator", "two-factor", "--off"}, {"audit", "two-factor", "--remove"}, {"audit", "export", "extra"}} {
		if operatorCommand(args, f, &out, &out) != 2 {
			t.Fatal(args)
		}
	}
}

func TestPromptBeforeLock(t *testing.T) {
	for _, action := range []string{"create", "reset"} {
		reads := 0
		locked := false
		status := operatorWith([]string{"operator", action}, io.Discard, io.Discard, prompts{terminal: true, hidden: func() ([]byte, error) {
			reads++
			return []byte("a synthetic test password"), nil
		}}, func() (*agent.Admin, func(), error) {
			locked = true
			if reads != 2 {
				t.Fatal("acquired agent lock before both prompts")
			}
			return nil, nil, context.Canceled
		})
		if !locked || status == 0 {
			t.Fatal(action)
		}
	}
}
func TestSecretServiceCoreLimits(t *testing.T) {
	for _, name := range []string{"keelstead-agent", "keelstead-api", "keelstead-password@"} {
		data, e := os.ReadFile("../../packaging/systemd/" + name + ".service")
		if e != nil || !strings.Contains(string(data), "\nLimitCORE=0\n") {
			t.Fatal(name, e)
		}
	}
}

// Removal works in a script and asks for no password.
func TestRemoveTwoFactorAsksNothing(t *testing.T) {
	asked, acquired := false, false
	var errs bytes.Buffer
	status := operatorWith([]string{"operator", "two-factor", "--remove"}, io.Discard, &errs, prompts{hidden: func() ([]byte, error) {
		asked = true
		return nil, nil
	}}, func() (*agent.Admin, func(), error) {
		acquired = true
		return nil, nil, context.Canceled
	})
	if asked || !acquired || status == 0 || strings.Contains(errs.String(), "password") {
		t.Fatal(asked, acquired, status, errs.String())
	}
}

func TestRemovalReport(t *testing.T) {
	last := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	report := func(r agent.RemovedFactor) string {
		var out bytes.Buffer
		reportRemoval(&out, r)
		return out.String()
	}
	for _, tc := range []struct {
		wrong, shown int64
		want         []string
	}{
		{5, 0, []string{"5 wrong codes", "2027-01-02 03:04:05 UTC", "knew the password", "keelstead operator reset"}},
		{0, 1, []string{"1 wrong code ", "2027-01-02 03:04:05 UTC", "knew the password", "keelstead operator reset"}},
		{2, 3, []string{"5 wrong codes", "keelstead operator reset"}},
	} {
		got := report(agent.RemovedFactor{Removed: true, WrongCodes: tc.wrong, Shown: tc.shown, Last: last})
		for _, want := range append(tc.want, "Two-factor login is off") {
			if !strings.Contains(got, want) {
				t.Errorf("%d %d: no %q in %s", tc.wrong, tc.shown, want, got)
			}
		}
		// The reset comes first, before anyone reads that they can sign in.
		if strings.Index(got, "operator reset") > strings.Index(got, "Sign in with") {
			t.Error("reset named too late: ", got)
		}
	}
	if got := report(agent.RemovedFactor{Removed: true}); strings.Contains(got, "wrong") || strings.Contains(got, "reset") {
		t.Error("false alarm: ", got)
	}
	if got := report(agent.RemovedFactor{}); !strings.Contains(got, "already off") {
		t.Error(got)
	}
}

// The code comes only while there is no account, and needs no terminal.
func TestSetupCodeCommand(t *testing.T) {
	path := t.TempDir() + "/queue.db"
	q, err := agent.Open(path, make([]byte, 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	run := func() (int, string, string) {
		var out, errs bytes.Buffer
		status := operatorWith([]string{"operator", "setup-code"}, &out, &errs, prompts{}, func() (*agent.Admin, func(), error) {
			a, err := agent.OpenAdmin(path)
			return a, func() { a.Close() }, err
		})
		return status, out.String(), errs.String()
	}
	status, first, _ := run()
	if status != 0 || !regexp.MustCompile(`^Setup code [A-Z2-9]{4}-[A-Z2-9]{4}-[A-Z2-9]{4} \(valid for 30 minutes`).MatchString(first) {
		t.Fatal(status, first)
	}
	if _, next, _ := run(); next == first {
		t.Fatal("the same code again")
	}
	db, err := sql.Open("sqlite", path)
	if err == nil {
		_, err = db.Exec("INSERT INTO accounts(id,role,all_sites,salt,verifier) VALUES('fixture','administrator',1,zeroblob(16),zeroblob(32))")
	}
	if err = errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	if status, out, errs := run(); status == 0 || out != "" || !strings.Contains(errs, "there is an account already") {
		t.Fatal(status, out, errs)
	}
}

// An email comes last and only where a command is about one person.
func TestOperatorAction(t *testing.T) {
	for _, tc := range []struct {
		args, action, email string
		ok                  bool
	}{
		{"operator list", "operator list", "", true},
		{"operator create", "operator create", "", true},
		{"operator create a@example.com", "operator create", "a@example.com", true},
		{"operator reset a@example.com", "operator reset", "a@example.com", true},
		{"operator revoke a@example.com", "operator revoke", "a@example.com", true},
		{"operator two-factor --remove a@example.com", removeTwoFactor, "a@example.com", true},
		{"operator setup-code", "operator setup-code", "", true},
		{"operator setup-code a@example.com", "", "", false},
		{"audit export", "audit export", "", true},
		{"operator list a@example.com", "", "", false},
		{"audit export a@example.com", "", "", false},
		{"operator reset a@example.com b@example.com", "", "", false},
		{"operator reset Ama", "", "", false},
		{"operator a@example.com", "", "", false},
		{"operator a@example.com reset", "", "", false},
		{"a@example.com", "", "", false},
	} {
		action, email, ok := operatorAction(strings.Fields(tc.args))
		if ok != tc.ok || ok && (action != tc.action || email != tc.email) {
			t.Errorf("%s: %q %q %t", tc.args, action, email, ok)
		}
	}
}

// answers types one line after the other.
func answers(lines ...string) prompts {
	return prompts{terminal: true, hidden: func() ([]byte, error) { return []byte("a synthetic test password"), nil },
		line: func() (string, error) {
			if len(lines) == 0 {
				return "", io.EOF
			}
			line := lines[0]
			lines = lines[1:]
			return line + "\n", nil
		}}
}

func TestAskPerson(t *testing.T) {
	for _, tc := range []struct {
		lines []string
		role  string
		all   bool
		says  string
	}{
		{[]string{" Ama Mensah ", "Administrator"}, agent.RoleAdministrator, true, ""},
		{[]string{"Ama Mensah", "manager", "YES"}, agent.RoleManager, true, ""},
		{[]string{"Ama Mensah", "viewer", "no"}, agent.RoleViewer, false, "chooses some in the dashboard"},
		{[]string{"Ama Mensah", "user", ""}, agent.RoleUser, false, "chooses some in the dashboard"},
	} {
		var errs bytes.Buffer
		p, err := askPerson(&errs, answers(tc.lines...), "a@example.com")
		if err != nil || p.Name != "Ama Mensah" || p.Email != "a@example.com" || p.Role != tc.role || p.AllSites != tc.all || !strings.Contains(errs.String(), tc.says) {
			t.Errorf("%q: %+v %v %s", tc.lines, p, err, errs.String())
		}
	}
	for _, lines := range [][]string{nil, {"Ama"}, {"Ama", "viewer"}} {
		if _, err := askPerson(io.Discard, answers(lines...), "a@example.com"); !errors.Is(err, io.EOF) {
			t.Error("went on after the end of the input: ", lines, err)
		}
	}
}

// Everything is asked before the agent is stopped from changing accounts.
func TestPersonBeforeLock(t *testing.T) {
	for _, args := range [][]string{{"operator", "create", "a@example.com"}, {"operator", "reset", "a@example.com"}} {
		ask, left := answers("Ama", "viewer", "yes"), 2
		hidden := ask.hidden
		ask.hidden = func() ([]byte, error) { left--; return hidden() }
		locked := false
		status := operatorWith(args, io.Discard, io.Discard, ask, func() (*agent.Admin, func(), error) {
			if locked = true; left != 0 {
				t.Error("took the lock before the passwords")
			}
			return nil, nil, context.Canceled
		})
		if !locked || status == 0 {
			t.Error(args)
		}
	}
	// A wrong email asks nothing and takes no lock.
	if status := operatorWith([]string{"operator", "create", "a@"}, io.Discard, io.Discard, prompts{terminal: true}, nil); status == 0 {
		t.Error("took a wrong email")
	}
	// Both passwords have to be the same.
	n := 0
	differ := prompts{terminal: true, hidden: func() ([]byte, error) { n++; return slices.Repeat([]byte{byte('a' + n)}, 20), nil }}
	if status := operatorWith([]string{"operator", "reset", "a@example.com"}, io.Discard, io.Discard, differ, nil); status == 0 {
		t.Error("took two different passwords")
	}
}

func TestListPeople(t *testing.T) {
	var out bytes.Buffer
	if listPeople(&out, nil) != 0 || !strings.Contains(out.String(), "keelstead operator setup-code") {
		t.Fatal(out.String())
	}
	out.Reset()
	listPeople(&out, []agent.Account{
		{Role: agent.RoleAdministrator, AllSites: true, Enabled: true},
		{Name: "Ama Mensah", Email: "a@example.com", Role: agent.RoleUser, Sites: []string{"one", "two"}, TwoFactor: true},
	})
	var got [][]string
	for line := range strings.Lines(out.String()) {
		got = append(got, strings.Fields(line))
	}
	want := [][]string{{"EMAIL", "NAME", "ROLE", "SITES", "STATUS", "TWO-FACTOR"}, {"-", "-", "administrator", "all", "active", "off"}, {"a@example.com", "Ama", "Mensah", "user", "2", "disabled", "on"}}
	if !slices.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Fatal(out.String())
	}
}
