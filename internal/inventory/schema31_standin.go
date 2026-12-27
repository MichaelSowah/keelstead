// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build standin31

package inventory

import "context"

// This file stands in for schema 31 of v0.4.3 until both releases are joined.
// It only sets the version number, so that schema 32 can be built and tested.
// No server may ever get it. TestStandInStaysBehind refuses a release version
// while this file exists.
const NewestVersion = RoutingSchemaVersion

const standInVersion = 31

func init() {
	additiveSchemas[standInVersion] = "PRAGMA user_version=31;"
	layoutHashes[standInVersion] = schema30Hash
}

// UpgradeStandIn takes the place of the upgrade that v0.4.3 brings.
func (s *Store) UpgradeStandIn(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, standInVersion, archive, nil)
}
