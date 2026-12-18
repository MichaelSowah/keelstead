// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package helper bounds process trees used by host operations.
package helper

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

// Command runs a fixed helper in its own process group. A wrapper such as
// runuser can otherwise leave a child writing to a dump or holding a pipe.
func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
