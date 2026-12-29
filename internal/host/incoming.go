// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/backup"
)

// Files on their way to a site wait in a folder of their own:
//
//	<parent of sites>/incoming/upload-<id>/   a ZIP that the browser is sending
//	<parent of sites>/incoming/check-<id>/    one check: its record and its archive
//
// Only root can enter it. Nothing in it belongs to a site or to a backup, and
// everything in it ends after 24 hours.
//
// The locks around files have one order. Who holds one of them never waits for
// one that comes before it:
//
//  1. incoming, for a change of what waits (openIncoming)
//  2. one upload or one check (openUpload, openCheck)
//  3. the store of files (lockTrees)
//  4. the server, which is the writer lock of the inventory (inventoryContext)
//
// Every wait ends: with the request, or after recordTime for a check. A
// deployment holds 4 for minutes. It therefore needs no other: its version names
// the files in the inventory, and that protects them.
func (l layout) incoming() string { return filepath.Join(filepath.Dir(l.sites), "incoming") }

// waitingTime is how long files wait for somebody who uses them.
const waitingTime = 24 * time.Hour

// openIncoming makes the folder if needed and locks it for a short change of
// what is in it. The agent and a terminal can both work there.
func (l layout) openIncoming(ctx context.Context) (done func(), err error) {
	dir := l.incoming()
	if err = os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	if err = private(dir, true); err != nil {
		return nil, err
	}
	for {
		f, err := tryLock(dir)
		if err != nil {
			return nil, err
		}
		if f != nil {
			return func() { f.Close() }, nil
		}
		if err = sleep(ctx, 20*time.Millisecond); err != nil {
			return nil, errors.Join(errIncomingBusy, err)
		}
	}
}

var errIncomingBusy = errors.New("another change of the waiting files goes on")

// makeWaiting makes a private folder in there.
func (l layout) makeWaiting(name string) (string, error) {
	dir := filepath.Join(l.incoming(), name)
	if err := os.Mkdir(dir, 0700); err != nil {
		return "", err
	}
	return dir, private(dir, true)
}

// roomFor refuses before anything is written. The disk keeps the same reserve
// as for backups.
func roomFor(ctx context.Context, dir string, bytes int64) error {
	free, err := backup.Room(ctx, dir)
	if err == nil && free < uint64(bytes) {
		err = &archive.Refusal{Code: archive.DiskFull, Reason: "disk", Limit: int64(free), Found: bytes}
	}
	return err
}
