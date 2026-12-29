// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

// DefaultLogDays is how long an access log is kept when nobody chose.
const DefaultLogDays = 14

// NewRouting is what a new site starts with: compression and an access log. A
// site from before v0.4.4 keeps answering as it did until someone applies a
// change.
//
// The error log came with format 2, so a server that cannot store it yet leaves
// it out.
func NewRouting(errorLog bool) *Routing {
	if errorLog {
		r := NewRouting(false)
		r.Format, r.Errors = 2, &ErrorLog{Days: DefaultLogDays}
		return r
	}
	return &Routing{Format: 1, Compression: "zstd", Logs: &AccessLog{Format: "json", Days: DefaultLogDays}}
}
