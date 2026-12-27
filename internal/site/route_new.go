// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

// DefaultLogDays is how long an access log is kept when nobody chose.
const DefaultLogDays = 14

// NewRouting is what a new site starts with: compression and an access log. A
// site from before v0.4.4 keeps answering as it did until someone applies a
// change.
func NewRouting() *Routing {
	return &Routing{Format: RoutingFormat, Compression: "zstd", Logs: &AccessLog{Format: "json", Days: DefaultLogDays}}
}
