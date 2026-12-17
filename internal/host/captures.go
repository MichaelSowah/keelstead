// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"syscall"

	"github.com/keelstead/keelstead/internal/backup"
)

var captureName = regexp.MustCompile(`^\.capture-[0-9]{1,10}$`)
var captureScratch = regexp.MustCompile(`^(\.init-|postgres-|upload-)[0-9]{1,10}$|^inventory\.db(-journal|-wal|-shm)?$`)

// Run under the host writer, which also excludes captures from older builds.
// Each live capture additionally locks its own directory until publication.
func (l layout) cleanCaptures() error {
	root := l.backups()
	if err := private(root, true); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !captureName.MatchString(entry.Name()) {
			continue
		}
		if err := removeCapture(filepath.Join(root, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func removeCapture(path string) error {
	if private(path, true) != nil {
		return nil
	}
	guard, err := lock(path)
	if errors.Is(err, syscall.EWOULDBLOCK) || os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer guard.Close()
	files, err := guard.ReadDir(-1)
	if err != nil {
		return err
	}
	// Only remove a flat set of recognized private files. VACUUM INTO can
	// create inventory.db with the process umask inside the private directory.
	for _, entry := range files {
		name := entry.Name()
		if name != backup.Archive && name != "receipt.json" && !captureScratch.MatchString(name) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		stat := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || int(stat.Uid) != os.Geteuid() || stat.Nlink != 1 {
			return nil
		}
	}
	for _, entry := range files {
		if err := os.Remove(filepath.Join(path, entry.Name())); err != nil {
			return err
		}
	}
	return os.Remove(path)
}
