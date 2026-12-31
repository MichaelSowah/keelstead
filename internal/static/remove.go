// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package static

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
)

const (
	draft = ".publish-" // In the folder of a site: a copy that is not complete.
	away  = ".removed-" // In the root: files that no version has any more.
)

var digestName = regexp.MustCompile("^[0-9a-f]{64}$")

// Leftover reports an entry in the folder of a site that a stop left there: a
// copy that is not complete, or files that no version of the site has, because
// the stop came before its record or after the record of their removal. Recorded
// are the files of its versions without those that were removed.
func Leftover(name string, recorded []string) bool {
	return strings.HasPrefix(name, draft) || digestName.MatchString(name) && !slices.Contains(recorded, name)
}

// TakeAway moves the leftovers of a site out of its folder. Each goes with one
// rename, so a version is never there by half, and the same files can always be
// published again. The caller holds the lock of the server since before it read
// what is recorded, because files that are just being published look the same.
func TakeAway(root, id string, recorded []string) error {
	if parsed, err := uuid.Parse(id); err != nil || parsed.String() != id {
		return errors.New("invalid static release identity")
	}
	parent := filepath.Join(root, id)
	entries, err := os.ReadDir(parent)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	moved := false
	for _, e := range entries {
		if !Leftover(e.Name(), recorded) {
			continue
		}
		moved = true
		err = errors.Join(err, os.Rename(filepath.Join(parent, e.Name()), filepath.Join(root, away+uuid.NewString())))
	}
	if moved {
		// Before anything is deleted: after a power failure the old name could
		// otherwise come back with a part of the files.
		err = errors.Join(err, syncPath(root), syncPath(parent))
	}
	return err
}

// DeleteAway deletes what TakeAway moved. It needs no lock and can be repeated.
func DeleteAway(root string, stop func() error) error {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), away) {
			continue
		}
		if s := stop(); s != nil {
			return errors.Join(err, s)
		}
		err = errors.Join(err, os.RemoveAll(filepath.Join(root, e.Name())))
	}
	return err
}
