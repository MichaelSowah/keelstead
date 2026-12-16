// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"testing"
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
