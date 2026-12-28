// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !linux

package sshkeys

import "errors"

// exchange exists only on Linux, where Keelstead runs.
var exchange = func(a, b string) error { return errors.ErrUnsupported }
