// SPDX-License-Identifier: AGPL-3.0-only

//go:build !linux

package engine

import "context"

func (d *Docker) drainLaravel(context.Context, string) error { return errSchedulerInspection }
