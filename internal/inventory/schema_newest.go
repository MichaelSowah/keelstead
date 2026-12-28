// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !standin33

package inventory

// NewestVersion is the last schema this build can read or write. Schema 34
// needs 33, which comes from v0.4.5. When both are joined, delete this file and
// schema33_standin.go, and set CISchemaVersion here for every build.
const NewestVersion = RoutingSchemaVersion
