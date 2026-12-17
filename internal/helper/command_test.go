// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package helper

import (
	"context"
	"testing"
	"time"
)

func TestDeadlineIncludesChild(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	cmd := Command(ctx, "/bin/sh", "-c", "sleep 30 & wait")
	if _, err := cmd.CombinedOutput(); err == nil || ctx.Err() != context.DeadlineExceeded || time.Since(start) > 2*time.Second {
		t.Fatal(err, time.Since(start))
	}
}
