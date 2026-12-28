// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"os"
	"syscall"
	"time"
)

// killSelf ends a test process as a crash does. The signal can arrive a
// moment after the call, and the test must not go on until then.
func killSelf() error {
	if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
		return err
	}
	time.Sleep(time.Minute)
	return nil
}
