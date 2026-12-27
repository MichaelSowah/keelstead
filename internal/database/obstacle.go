// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package database

// Obstacle is a rule or a right in a database that would not mean the same in a
// copy. Object names it, such as "policy tenant on public.orders".
type Obstacle struct{ Object string }

func (o *Obstacle) Error() string {
	return "a copy cannot keep the same access: " + o.Object
}

// Copy says what a restored database is.
type Copy struct {
	// Names has the login here for each one of the original that is here too.
	// It is empty for one that is left out on purpose.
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
