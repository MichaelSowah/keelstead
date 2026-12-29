//go:build !linux

// SPDX-License-Identifier: AGPL-3.0-only
package host

import "os"

type uploadWatch int

func maxWatches() int { return 0 }

func watchUploads() (uploadWatch, error) { return -1, errUpload }
func (uploadWatch) add(*os.File) error   { return errUpload }
func (uploadWatch) unchanged() bool      { return false }
func (uploadWatch) close()               {}
