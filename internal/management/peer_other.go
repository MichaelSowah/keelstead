//go:build !linux

// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import "net"

func peer(*net.UnixConn, uint32) bool { return false }
func isolated() error                 { return net.ErrClosed }
