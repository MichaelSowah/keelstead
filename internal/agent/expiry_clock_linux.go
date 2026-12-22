// SPDX-License-Identifier: AGPL-3.0-only
package agent

import "golang.org/x/sys/unix"

func clockSynced() bool {
	var t unix.Timex
	status, e := unix.Adjtimex(&t)
	return e == nil && status == 0
}
