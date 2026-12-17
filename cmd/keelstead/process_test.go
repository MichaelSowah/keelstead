// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"github.com/keelstead/keelstead/internal/host"
	"io"
	"strings"
	"testing"
)

func TestInvalidWorker(t *testing.T) {
	for _, args := range []string{"", "--upgrade", "--group=mail --status", "--scale=2", "--group=mail --disable", "--group=mail --force --check", "--enable --replicas=2 -- task", "--enable", "--enable private-input", "--disable -- private-input", "--enable --drain-timeout=0 -- private-input", "--enable --drain-timeout=61 -- private-input", "--status --disable", "--status -- private-input"} {
		var errs bytes.Buffer
		if got := processCommand("worker", strings.Fields("app.test "+args), io.Discard, &errs, host.SiteManager{}); got != 2 || strings.Contains(errs.String(), "private-input") {
			t.Fatal(args)
		}
	}
}
