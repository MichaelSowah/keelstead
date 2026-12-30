// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package static

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
)

const (
	draft = ".publish-" // In the folder of a site: a copy that is not complete.
	away  = ".removed-" // In the root: files that no version has any more.
)

// Leftover reports an entry in the folder of a site that a stop left there: a
// copy that never became a version, or files whose removal is recorded.
func Leftover(name string, removed []string) bool {
	return strings.HasPrefix(name, draft) || slices.Contains(removed, name)
}

// TakeAway moves these entries of a site out of its folder. Each goes with one
// rename, so a version is never there by half, and the same files can always be
// published again. The caller holds the lock of the server, because a copy that
// is being made has the same name as one that a stop left.
func TakeAway(root, id string, removed []string) error {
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
		if !Leftover(e.Name(), removed) {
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
