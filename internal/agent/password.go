// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"time"

	"golang.org/x/crypto/argon2"
)

const passwordSocket = "/run/keelstead-password.sock"

var (
	errHash = errors.New("password helper unavailable or busy, check keelstead-password.socket")
	errBusy = fmt.Errorf("%w. If strangers keep it busy, run keelstead api public --off first", errHash)
)

// systemd accepts only one connection at a time, even across a CLI reset
// and a daemon login. Neither credentials nor verifiers enter argv or logs.
func isolatedHash(ctx context.Context, salt, password []byte) ([]byte, error) {
	st, err := os.Lstat(passwordSocket)
	if err != nil || st.Mode() != os.ModeSocket|0600 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return nil, errHash
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", passwordSocket)
	if err != nil {
		return nil, errBusy
	}
	defer c.Close()
	until, _ := ctx.Deadline()
	if c.SetDeadline(until) != nil {
		return nil, errBusy
	}
	if _, err = c.Write(salt); err != nil {
		return nil, errBusy
	}
	if _, err = c.Write(password); err != nil || c.(*net.UnixConn).CloseWrite() != nil {
		return nil, errBusy
	}
	out, err := io.ReadAll(io.LimitReader(c, 33))
	if err != nil || len(out) != 32 {
		return nil, errBusy
	}
	return out, nil
}

// PasswordHelper runs once in the unprivileged, socket-activated unit.
func PasswordHelper(in io.Reader, out io.Writer) error {
	if os.Geteuid() == 0 || os.Getenv("INVOCATION_ID") == "" {
		return errHash
	}
	data, err := io.ReadAll(io.LimitReader(in, 16+MaxPassword+1))
	defer clear(data)
	if err != nil || len(data) < 17 || len(data) > 16+MaxPassword {
		return errHash
	}
	digest := argon2.IDKey(data[16:], data[:16], 3, 64*1024, 4, 32)
	defer clear(digest)
	_, err = out.Write(digest)
	return err
}
