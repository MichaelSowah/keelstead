// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"io"
	"strings"

	"github.com/keelstead/keelstead/internal/agent"
	"os"
	"testing"
	"time"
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
		status := operatorWith([]string{"operator", action}, io.Discard, io.Discard, true, func() ([]byte, error) {
			reads++
			return []byte("a synthetic test password"), nil
		}, func() (*agent.Admin, func(), error) {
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
	status := operatorWith([]string{"operator", "two-factor", "--remove"}, io.Discard, &errs, false, func() ([]byte, error) {
		asked = true
		return nil, nil
	}, func() (*agent.Admin, func(), error) {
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
