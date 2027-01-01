// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/management"
)

func TestBackupUsage(t *testing.T) {
	const id = "11111111-2222-4333-8444-555555555555"
	for _, args := range [][]string{
		{"site", "backup"},
		{"site", "backup", "", "--offsite"},
		{"site", "backup", "site.test", "--unknown"},
		{"backup", "create", "--offsite", "--offsite"},
		{"backup", "schedule", "--offsite"},
		{"backup", "schedule", "site.test", "--offsite", "--daily=01:30"},
		{"backup", "schedule", "--daily=*:05"},
		{"backup", "schedule", "--hourly=60"},
		{"backup", "schedule", "--weekly=02:00"},
		{"backup", "schedule", "--weekly=Someday@02:00"},
		{"backup", "schedule", "--daily=01:30", "--keep=0"},
		{"backup", "schedule", "--daily=01:30", "--keep=seven"},
		{"backup", "schedule", "--keep=7", "--daily=01:30"},
		{"backup", "schedule", "", "--daily=01:30"},
		{"backup", "verify", "../", "--stdin"},
		{"backup", "push", "not-an-id"},
		{"backup", "restore", "invalid", "--archive=/root/archive.tar", "--check"},
		{"backup", "restore", id, "--check"},
		{"backup", "restore", id, "--archive=/root/archive.tar"},
		{"backup", "restore", id, "--archive=/root/archive.tar", "--confirm=bad"},
		{"backup", "restore", id, "--archive=/root/archive.tar", "--check", "--confirm=bad"},
		{"backup", "run", "not-an-id", "host", "--offsite"},
		{"backup", "unschedule", "host"},
	} {
		if got := run(args, io.Discard, io.Discard); got != 2 {
			t.Errorf("%v returned %d", args, got)
		}
	}
}

func TestBackupHistory(t *testing.T) {
	log := []host.Attempt{
		{ID: "4", Kind: "scheduled", Scope: "host", State: "partial", Reason: "storage", Blame: "shop.example.com storage/app", Skipped: []string{"shop.example.com"}},
		{ID: "3", Kind: "verify", Scope: "b", Archive: "b", State: "complete"},
		{ID: "2", Kind: "promotion", Scope: "a", Archive: "b", State: "complete"},
	}
	var out strings.Builder
	showHistory(&out, log, func(id string) ([]host.KeptWarning, int) {
		if id != "b" {
			t.Fatal(id)
		}
		return []host.KeptWarning{{Site: "a.test", KeptFolder: backup.KeptFolder{Path: "storage", Count: 4, Named: []backup.Named{{Path: "x", Reason: backup.NamedLink}}}}}, 0
	})
	const at = "0001-01-01T00:00:00Z "
	want := at + `scheduled host partial  shop.example.com attempt=4 reason=storage largest="shop.example.com storage/app"
` + at + `verify b complete b  attempt=3
` + at + `promotion a complete b  attempt=2
Warning: 4 entries in the kept folder storage of a.test are not saved:
  "x" not saved: a link
  and 3 more
`
	if out.String() != want {
		t.Fatal(out.String())
	}
}

func TestScheduleArgs(t *testing.T) {
	for _, c := range []struct{ args, domain, calendar, keep string }{
		{"--daily=01:30", "", "01:30", "as before"},
		{"site.test --hourly=05 --keep=7", "site.test", "*:05", "7"},
		{"--weekly=sunday@02:00 --keep=manual", "", "Sun 02:00", "0"},
		{"--weekly=Mon@02:00 --keep=90", "", "Mon 02:00", "90"},
	} {
		domain, calendar, keep, ok := scheduleArgs(strings.Fields(c.args))
		got := "as before"
		if keep != nil {
			got = strconv.Itoa(*keep)
		}
		if !ok || domain != c.domain || calendar != c.calendar || got != c.keep {
			t.Error(c, domain, calendar, got, ok)
		}
	}
}

func TestShowSchedule(t *testing.T) {
	var out strings.Builder
	showSchedule(&out, "id", management.ScheduleSettings{Frequency: management.Weekly, Weekday: "Sunday", Time: "02:00", Retention: 30}, true)
	for _, want := range []string{"Schedule: id\nWeekly: Sun 02:00 UTC\n", "Keep: 30 days", "newest two", "setting of the destination", "missed"} {
		if !strings.Contains(out.String(), want) {
			t.Error("missing", want, "in", out.String())
		}
	}
}

func TestOffsiteArg(t *testing.T) {
	for _, c := range []struct {
		args, rest string
		offsite    bool
		name       string
	}{
		{"create --offsite", "create", true, ""},
		{"create --offsite=Hetzner", "create", true, "Hetzner"},
		{"create --offsite=", "create --offsite=", false, ""},
		{"create", "create", false, ""},
		{"--offsite", "--offsite", false, ""},
	} {
		rest, offsite, name := offsiteArg(strings.Fields(c.args))
		if strings.Join(rest, " ") != c.rest || offsite != c.offsite || name != c.name {
			t.Error(c.args, rest, offsite, name)
		}
	}
}
