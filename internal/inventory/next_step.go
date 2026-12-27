// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"fmt"
)

// nextStep is the upgrade that an inventory of this version takes first. It
// is one step away also when a feature needs more than one.
func nextStep(version int) string {
	return fmt.Sprintf("keelstead inventory upgrade --to=%d", min(version+1, NewestVersion))
}

// NextStep is the command that brings this inventory one step further.
func (s *Store) NextStep() (string, error) {
	v, err := s.schemaVersion()
	return nextStep(v), err
}

// tooOld adds what to do to the reason why an inventory is too old.
func tooOld(version int, reason error) error {
	return fmt.Errorf("%w; run %s first", reason, nextStep(version))
}

// TooOld is tooOld for the version of this inventory.
func (s *Store) TooOld(reason error) error {
	v, err := s.schemaVersion()
	if err != nil {
		return errors.Join(reason, err)
	}
	return tooOld(v, reason)
}
