// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package database holds what the two database servers have in common.
package database

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// ErrDumpCleanup means that a stopped dump may still be running in the
// database server.
var ErrDumpCleanup = errors.New("could not confirm interrupted database dump cleanup")

// Access is who a database let in before it was closed.
type Access struct {
	Exists, Open bool
	// Limit is its own limit of connections. Without one it is -1.
	Limit int
}

const (
	AdminLimit = 2 * time.Minute
	DataLimit  = 6 * time.Hour
)

// TimeoutError can be reported to the operator without exposing SQL,
// credentials, paths or helper output.
type TimeoutError struct {
	server, operation string
	limit             time.Duration
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("%s %s timed out (limit %s)", e.server, e.operation, e.limit.Round(time.Millisecond))
}
func (e *TimeoutError) Unwrap() error { return context.DeadlineExceeded }

// Timed gives each data phase a fresh ceiling, never an extension of the
// caller's deadline. It captures the effective budget before the helper starts.
func Timed(parent context.Context, server, operation string, limit time.Duration, run func(context.Context) error) error {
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
			return &TimeoutError{server, operation, limit}
		case context.Canceled:
			return context.Canceled
		}
	}
	return err
}

// Sink keeps the error of the backup's space guard. The dump tool would only
// report a broken pipe.
type Sink struct {
	To  io.Writer
	Err error
}

func (s *Sink) Write(p []byte) (int, error) {
	n, err := s.To.Write(p)
	s.Err = err
	return n, err
}
