//go:build !linux

// SPDX-License-Identifier: AGPL-3.0-only
package agent

func clockSynced() bool { return false }
