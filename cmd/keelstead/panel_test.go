// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"
)

// The terminal only turns the public address off. Turning it on needs the checks
// and the password of the dashboard.
func TestPublicAddressUsage(t *testing.T) {
	for _, args := range []string{"api public", "api public --on", "api public off", "api public --off now", "api public --off --off", "api enable --off"} {
		var out, errs bytes.Buffer
		if code := run(strings.Fields(args), &out, &errs); code != 2 || !strings.Contains(errs.String(), "keelstead api public --off") || out.Len() != 0 {
			t.Error(args, code, out.String(), errs.String())
		}
	}
}
