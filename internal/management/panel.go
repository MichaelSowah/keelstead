// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

const (
	// VisitorHeader carries the address that connected to the public address of
	// the dashboard. Caddy sets it and replaces what a visitor sends.
	VisitorHeader = "X-Keelstead-Address"
	// PanelHeader marks every answer of the API at that address.
	PanelHeader = "X-Keelstead-Panel"
)
