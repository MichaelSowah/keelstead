// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !linux

package tree

import (
	"os"

	"golang.org/x/sys/unix"
)

// Flush asks the system to write everything. Only tests run here.
func Flush(*os.File) error { return unix.Sync() }
