// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build standin33

package inventory

import "context"

// This file stands in for schema 33 of v0.4.5 until both releases are joined.
// It only sets the version number, so that schema 34 can be built and tested.
// No server may ever get it. TestStandInStaysBehind refuses a release version
// while this file exists.
const NewestVersion = CISchemaVersion

const standInVersion = 33

func init() {
	additiveSchemas[standInVersion] = "PRAGMA user_version=33;"
	layoutHashes[standInVersion] = schema32Hash
}

// UpgradeStandIn takes the place of the upgrade that v0.4.5 brings.
func (s *Store) UpgradeStandIn(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, standInVersion, archive, nil)
}
