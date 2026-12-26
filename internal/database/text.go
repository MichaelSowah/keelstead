// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package database

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
)

// ErrUnreadable means that a copy is damaged or not complete.
var ErrUnreadable = errors.New("unreadable copy of a database")

// ends keeps the beginning and the end of what goes through it.
type ends struct{ first, last []byte }

const endSize = 256

func (e *ends) Write(p []byte) (int, error) {
	if n := endSize - len(e.first); n > 0 {
		e.first = append(e.first, p[:min(n, len(p))]...)
	}
	e.last = append(e.last, p[max(0, len(p)-endSize):]...)
	e.last = e.last[max(0, len(e.last)-endSize):]
	return len(p), nil
}

// Reader stops when its context ends.
type Reader struct {
	Ctx context.Context
	io.Reader
}

func (r Reader) Read(p []byte) (int, error) {
	if err := r.Ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

// ReadText reads a packed SQL file to its end, which also proves its checksum,
// and gives the beginning and the end of the text. Only a tool that finished
// writes its last line.
func ReadText(ctx context.Context, f io.Reader) (first, last string, err error) {
	var e ends
	z, err := gzip.NewReader(f)
	if err == nil {
		_, err = io.Copy(&e, Reader{ctx, z})
	}
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	if err != nil {
		return "", "", ErrUnreadable
	}
	return string(e.first), string(e.last), nil
}
