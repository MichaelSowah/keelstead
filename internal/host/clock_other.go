// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !linux

package host

import (
	"errors"
	"time"
)

func kernelClockError() (time.Duration, error) { return 0, errors.ErrUnsupported }
