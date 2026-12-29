// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sitefiles

import (
	"context"
	"errors"
	"os"
)

// Connect works on Linux only. macOS is a development target.
func Connect(context.Context, ...Place) (*Session, error) { return nil, ErrHelper }

// Serve works on Linux only.
func Serve() error { return errors.New("the file helper requires Linux") }

func syncAll(dir *os.File) error { return dir.Sync() }
