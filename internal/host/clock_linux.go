// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"syscall"
	"time"
)

// kernelClockError is the most the clock can be wrong, as the kernel counts
// it. Modes stays zero, so this only reads.
func kernelClockError() (time.Duration, error) {
	var t syscall.Timex
	if _, err := syscall.Adjtimex(&t); err != nil {
		return 0, err
	}
	return time.Duration(t.Maxerror) * time.Microsecond, nil
}
