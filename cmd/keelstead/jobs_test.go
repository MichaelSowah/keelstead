// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
)

func TestJobCLIRejectsSensitiveOrMalformedInput(t *testing.T) {
	const id = "15acf38e-052a-4535-9a16-ea3f5b97522f"
	for _, tc := range []struct{ args, data string }{
		{"job submit", `{"ID":"` + id + `","Operation":"backup","RestoreKey":"private-value"}`},
		{"job submit", `{"ID":"` + id + `","Operation":"backup"}{}`},
		{"job submit", strings.Repeat(" ", agent.MaxInput) + `{"ID":"` + id + `","Operation":"backup"}`},
		{"job submit private-value", ""},
		{"job journal private-value", ""},
		{"job status private-value", ""},
		{"job ack private-value --after-host-restore", ""},
		{"job ack " + id + " --force", ""},
		{"job cancel " + id + " --after-host-restore", ""},
		{"agent resume private-value", ""},
	} {
		var out, errs bytes.Buffer
		rc := jobCommand(strings.Fields(tc.args), strings.NewReader(tc.data), &out, &errs, "/missing")
		if rc != 2 || out.Len() != 0 || strings.Contains(errs.String(), "private-value") {
			t.Fatal(tc.args, rc, out.String(), errs.String())
		}
	}
}
