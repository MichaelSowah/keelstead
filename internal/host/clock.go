// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"fmt"
	"time"
)

var ErrClockWarning = errors.New("the server clock is not synchronised, so codes for two-factor login can be refused; check timedatectl status. If right codes still answer clock_wrong after the clock was corrected, run keelstead operator two-factor --remove")

// unsynchronised is where Linux gives up on a clock that nothing corrects.
// timedatectl draws the line at the same place.
const unsynchronised = 16 * time.Second

// clockHealth asks the kernel, so it works with any time service and without
// D-Bus. Sites work with a wrong clock, so it warns and never blocks.
func clockHealth(clockError func() (time.Duration, error)) error {
	worst, err := clockError()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrClockWarning, err)
	}
	if worst >= unsynchronised {
		return ErrClockWarning
	}
	return nil
}
