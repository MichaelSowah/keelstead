// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package testutil provides shared test fixtures and prerequisites.
package testutil

import (
	"os"
	"runtime"
	"testing"
)

// RequireInspector keeps Linux's no-atime path walk intact. Even a private
// fixture under /tmp has root-owned ancestors opened with O_NOATIME.
func RequireInspector(t testing.TB) {
	t.Helper()
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		t.Skip("Linux file inspection requires root (O_NOATIME)")
	}
}
