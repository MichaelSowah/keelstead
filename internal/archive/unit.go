// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"syscall"
)

const (
	socket = "/run/keelstead-archive.sock"
	// Unit starts a helper for each connection.
	Unit = "keelstead-archive.socket"
	// HelperCommand makes them available.
	HelperCommand = "systemctl enable --now " + Unit
)

// ErrHelper says what to do when no helper answers.
var ErrHelper = errors.New("the archive helper is not running, run " + HelperCommand)

// Connect starts a helper. Only root can listen at this address.
func Connect(ctx context.Context) (io.ReadWriteCloser, error) {
	st, err := os.Lstat(socket)
	if err != nil || st.Mode() != os.ModeSocket|0600 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return nil, ErrHelper
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, ErrHelper
	}
	return c, nil
}

// Serve runs once in the unit, never as root and never from a terminal.
func Serve(in io.Reader, out io.Writer) error {
	if os.Geteuid() == 0 || os.Getenv("INVOCATION_ID") == "" {
		return errors.New("only systemd starts the archive helper")
	}
	return Helper(watch(in, func() { os.Exit(1) }), out, os.TempDir())
}

// watch passes on what the agent sends and notices when the agent goes away.
// Without this a helper that is busy with a long archive would keep its place.
func watch(in io.Reader, gone func()) io.Reader {
	r, w := io.Pipe()
	go func() {
		_, err := io.Copy(w, in)
		w.CloseWithError(errors.Join(io.ErrUnexpectedEOF, err))
		gone()
	}()
	return r
}
