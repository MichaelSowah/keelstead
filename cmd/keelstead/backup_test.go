// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/host"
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
