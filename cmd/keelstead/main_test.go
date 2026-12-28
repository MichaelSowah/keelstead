// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/host"
)

func TestCLI(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{nil, 0, "keelstead init"},
		{[]string{"version"}, 0, version},
		{[]string{"network", "protect"}, 0, "keelstead_apps"},
		{[]string{"network", "protect", "--private-input"}, 2, "keelstead network protect"},
		{[]string{"site", "memory", "example.test", "private-input"}, 2, "keelstead site memory"},
		{[]string{"site", "uploads", "example.test", "private-input"}, 2, "keelstead site uploads"},
		{[]string{"site", "run", "example.test", "--migration", "--backup-confirmed", "--", "private-input"}, 2, "--migration-id"},
		{[]string{"site", "run", "example.test", "--history-reviewed", "--", "private-input"}, 2, "--migration-id"},
		{[]string{"init", "--help"}, 0, "--recipient"},
		{[]string{"init", "--unknown=private-input"}, 2, "keelstead init"},
		{[]string{"private-input"}, 2, "keelstead doctor"},
		{[]string{"doctor", "private-input"}, 2, "keelstead doctor"},
	} {
		var buf bytes.Buffer
		if code := run(tc.args, &buf, &buf); code != tc.code || !strings.Contains(buf.String(), tc.want) || strings.Contains(buf.String(), "private-input") {
			t.Fatalf("unexpected CLI output for %v", tc.args)
		}
	}
	if host.Supported() != nil {
		var buf bytes.Buffer
		if run([]string{"doctor"}, &buf, &buf) != 1 || !strings.Contains(buf.String(), "FAIL") {
			t.Fatal("unsupported host passed")
		}
	}
}

func TestInstallerUsage(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"install", "--help"}, 0},
		{[]string{"install", "--non-interactive"}, 2},
		{[]string{"install", "--unrecognized=private-input"}, 2},
		{[]string{"recovery", "--help"}, 0},
		{[]string{"recovery", "confirm"}, 2},
		{[]string{"recovery", "export", "private-input"}, 2},
	} {
		var buf bytes.Buffer
		if code := run(tc.args, &buf, &buf); code != tc.code || strings.Contains(buf.String(), "private-input") {
			t.Fatal("unexpected handling of install or recovery arguments")
		}
	}
}

func TestPendingDoesNotHideFailure(t *testing.T) {
	var b bytes.Buffer
	var warn bytes.Buffer
	if report(io.Discard, []host.Check{{Err: host.ErrArchiveWarning}}) != 3 {
		t.Fatal("a stopped archive helper is no warning")
	}
	if report(&warn, []host.Check{{Err: host.ErrProcessWarning}}) != 3 || !strings.Contains(warn.String(), "WARN") {
		t.Fatal(warn.String())
	}

	var reload bytes.Buffer
	if report(&reload, []host.Check{{Err: host.ErrReloadWarning}}) != 3 || !strings.Contains(reload.String(), "WARN") {
		t.Fatal(reload.String())
	}

	var clock bytes.Buffer
	if report(&clock, []host.Check{{Err: host.ErrClockWarning}}) != 3 || !strings.Contains(clock.String(), "WARN") {
		t.Fatal(clock.String())
	}

	pending := host.Check{Name: "Recovery", Err: host.ErrPending}
	failed := host.Check{Name: "Docker", Err: io.ErrUnexpectedEOF}
	for _, checks := range [][]host.Check{{pending, failed}, {failed, pending}} {
		if report(&b, checks) != 1 {
			t.Fatal("service failure was hidden")
		}
	}
	if report(&b, []host.Check{pending}) != 3 || !strings.Contains(b.String(), "WARN") {
		t.Fatal("missing pending warning")
	}
}
