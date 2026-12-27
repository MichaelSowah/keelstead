// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"

	"github.com/keelstead/keelstead/internal/activity"
)

// withActivity opens the file of drafts, cron runs and output for one short
// piece of work. It is separate from the inventory and needs no host lock.
func (l layout) withActivity(fn func(*activity.Store) error) error {
	s, err := activity.Open(l.activity())
	if err != nil {
		return err
	}
	return errors.Join(fn(s), s.Close())
}

// forgetActivity removes what is kept about a site that is removed for good.
// The copy of a damaged file may name any site, so it goes as well.
func (l layout) forgetActivity(site string) error {
	if err := os.Remove(l.activity() + ".damaged"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Lstat(l.activity()); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return l.withActivity(func(s *activity.Store) error { return s.Forget(site) })
}
