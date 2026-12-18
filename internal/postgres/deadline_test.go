// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestDatabaseLimits(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		ceiling, parent, want time.Duration
	}{
		{"bulk", dataLimit, 8 * time.Hour, 6 * time.Hour},
		{"caller", dataLimit, 5 * time.Second, 5 * time.Second},
		{"admin", adminLimit, 6 * time.Hour, 2 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), tc.parent)
				defer cancel()
				start := time.Now()
				e := timed(ctx, "restore", tc.ceiling, func(ctx context.Context) error {
					<-ctx.Done()
					return errors.New("helper stopped")
				})
				var timeout *TimeoutError
				if !errors.As(e, &timeout) || !errors.Is(e, context.DeadlineExceeded) || time.Since(start) != tc.want || !strings.Contains(e.Error(), "restore timed out (limit "+tc.want.String()+")") {
					t.Fatal(e, time.Since(start))
				}
			})
		})
	}
}

func TestCommandFailureIsNotTimeout(t *testing.T) {
	bad := errors.New("unreadable dump")
	run := func(context.Context) error { return bad }
	if e := timed(t.Context(), "validation", dataLimit, run); e != bad {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if e := timed(ctx, "validation", dataLimit, run); e != context.Canceled {
		t.Fatal(e)
	}
}
