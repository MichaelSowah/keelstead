// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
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
