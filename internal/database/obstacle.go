// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package database

// Obstacle is something in a database that an export or a copy cannot carry to
// another place. Object names it, such as "procedure totals".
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
	// In a copy it would decide differently, because of an account that is not
	// the same there. This one is about restoring, not about an export.
	CopyNeedsAccount = "copy_needs_account"
)

// IsObstacle reports whether a code is one that an export has.
func IsObstacle(code string) bool {
	return code == OwnName || code == BuiltName || code == SameName || code == NeedsAccount
}

func (o *Obstacle) Error() string {
	if o.Code == CopyNeedsAccount {
		return "a copy cannot keep the access rule of the " + o.Object + ", because it depends on an account that the copy does not have (" + o.Code + ")"
	}
	return "an export cannot carry the " + o.Object + " (" + o.Code + ")"
}

// Copy says what a restored database is.
type Copy struct {
	// Names has the login here for each one of the original that is here too.
	Names map[string]string
	// Keep is for a server that takes the place of the original one. Its
	// accounts are the same, and somebody can have made others by hand.
	Keep bool
	// Retired ends every access when the data is there.
	Retired bool
	// Users adds the logins that a developer had added.
	Users func() error
}

// AddUsers runs Users, if there are any.
func (c Copy) AddUsers() error {
	if c.Users == nil {
		return nil
	}
	return c.Users()
}
