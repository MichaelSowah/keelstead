// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"fmt"
	"time"
)

const (
	adminLimit = 2 * time.Minute
	dataLimit  = 6 * time.Hour
)

// TimeoutError can be reported to the operator without exposing SQL,
// credentials, paths or helper output.
type TimeoutError struct {
	operation string
	limit     time.Duration
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("PostgreSQL %s timed out (limit %s)", e.operation, e.limit.Round(time.Millisecond))
}
func (e *TimeoutError) Unwrap() error { return context.DeadlineExceeded }

// Each data phase gets a fresh ceiling, never an extension of the caller's
// deadline. Capture the effective budget before starting the helper.
func timed(parent context.Context, operation string, limit time.Duration, run func(context.Context) error) error {
	if deadline, ok := parent.Deadline(); ok {
		limit = max(0, min(limit, time.Until(deadline)))
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	err := ctx.Err()
	if err == nil {
		err = run(ctx)
	}
	if err != nil {
		switch ctx.Err() {
		case context.DeadlineExceeded:
			return &TimeoutError{operation, limit}
		case context.Canceled:
			return context.Canceled
		}
	}
	return err
}
