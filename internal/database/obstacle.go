// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package database

// Obstacle is something in a database that an export cannot carry to another
// server. Object names it, such as "procedure totals".
type Obstacle struct{ Code, Object string }

// The kinds of obstacles. The dashboard has the words for them.
const (
	// It names its own database, in a way that cannot be left out safely.
	OwnName = "export_own_name"
	// It runs a text with the name of a database or table from elsewhere.
	BuiltName = "export_built_name"
	// Without the name of the database, it would mean something else.
	SameName = "export_same_name"
	// It depends on an account of this server.
	NeedsAccount = "export_needs_account"
)

// IsObstacle reports whether a code is one of these kinds.
func IsObstacle(code string) bool {
	return code == OwnName || code == BuiltName || code == SameName || code == NeedsAccount
}

func (o *Obstacle) Error() string {
	return "an export cannot carry the " + o.Object + " (" + o.Code + ")"
}
