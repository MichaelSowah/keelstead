// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !standin31

package inventory

// NewestVersion is the last schema this build can read or write. Schema 32
// needs 31, which comes from v0.4.3. When both are joined, delete this file and
// schema31_standin.go, and set RoutingSchemaVersion here for every build.
const NewestVersion = DatabasesSchemaVersion
