// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestClockHealth(t *testing.T) {
	for _, tc := range []struct {
		worst time.Duration
		err   error
		warn  bool
	}{{0, nil, false}, {15 * time.Second, nil, false}, {16 * time.Second, nil, true}, {0, errors.ErrUnsupported, true}} {
		err := clockHealth(func() (time.Duration, error) { return tc.worst, tc.err })
		if errors.Is(err, ErrClockWarning) != tc.warn || !tc.warn && err != nil {
			t.Error(tc.worst, tc.err, err)
		}
	}
	// After a correction the last code can lie in the future. Name the way out.
	if !strings.Contains(ErrClockWarning.Error(), "clock_wrong") || !strings.Contains(ErrClockWarning.Error(), "keelstead operator two-factor --remove") {
		t.Fatal(ErrClockWarning)
	}
	// A wrong clock must not stop a deployment.
	for _, c := range Services() {
		if errors.Is(c.Err, ErrClockWarning) {
			t.Fatal("a warning became a requirement")
		}
	}
}
