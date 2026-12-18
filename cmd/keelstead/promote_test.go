// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/host"
)

func TestPromotionUsage(t *testing.T) {
	args := []string{"stage.test", "live.test", "--baseline=" + uuid.NewString(), "--stage-revision=1"}
	confirm := "--confirm=" + strings.Repeat("a", 64)
	for _, invalid := range [][]string{
		{}, {"--check", confirm}, {"--check", "--schema=expand"}, {"--confirm=short"}, {"--check", "--commands-stdin"},
		{confirm, "--schema=contract"}, {confirm, "--schema=expand"}, {confirm, "--schema=unchanged", "--commands-stdin"},
		{confirm, "--schema=expand", "--commands-stdin"}, {"--check", "--stage-revision=0"},
	} {
		var errs bytes.Buffer
		if got := promoteCommand(append(args, invalid...), strings.NewReader("invalid-sensitive-input"), io.Discard, &errs, host.SiteManager{}); got != 2 || strings.Contains(errs.String(), "invalid-sensitive-input") {
			t.Fatalf("invalid request %q returned %d", invalid, got)
		}
	}
	for _, invalid := range [][]string{{}, {"live.test", "--review=job", "--outcome=applied"}, {"live.test", "--review=job", "--outcome=invalid", "--history-reviewed"}, {"live.test", "--compare=other.test", "--history-reviewed"}} {
		if got := migrationsCommand(invalid, io.Discard, io.Discard, host.SiteManager{}); got != 2 {
			t.Fatal(invalid, got)
		}
	}
}
