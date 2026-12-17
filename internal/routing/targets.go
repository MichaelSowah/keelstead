// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/keelstead/keelstead/internal/site"
)

// Only the CLI may change these directories. Caddy can read the filenames,
// which are derived exclusively from the checked binding and revision.
// Prepare outside the directories Caddy scans. A process killed before
// chmod (including under umask 077) cannot leave a half-readable target.
func (c Caddy) targetDir(path string, create bool) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) && create {
		tmp, err := os.MkdirTemp(filepath.Dir(c.path), ".keelstead-dir-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp)
		if err = os.Chmod(tmp, 0755); err != nil {
			return err
		}
		if err = os.Rename(tmp, path); err != nil {
			return err
		}
		return syncTargetDir(filepath.Dir(path))
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0755 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return errors.New("unexpected route directory permissions")
	}
	return nil
}

func syncTargetDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (c Caddy) switchTarget(from, to map[string]string, recovering bool) error {
	return c.applyTargets(from, to, recovering, false)
}

func (c Caddy) applyTargets(from, to map[string]string, recovering, upgrading bool) error {
	domains := maps.Clone(from)
	if domains == nil {
		domains = map[string]string{}
	}
	maps.Copy(domains, to)
	// A hostname cutover removes the old marker and adds the new one.
	// Other operations change one binding. Seeding unchanged literal
	// routes during a file migration is independent of that transition.
	adds, removes, updates := 0, 0, 0
	for domain := range domains {
		switch {
		case from[domain] == to[domain]:
		case from[domain] == "":
			adds++
		case to[domain] == "":
			removes++
		default:
			updates++
		}
	}
	if adds+updates > 1 || removes+updates > 1 {
		return errors.Join(ErrUntouched, errors.New("multiple backend changes"))
	}
	changed := false
	for _, domain := range slices.Sorted(maps.Keys(domains)) {
		before, next := from[domain], to[domain]
		// A literal direct route has no marker yet. A crash may have
		// prepared any subset of the old file's sites before the reload.
		seed := upgrading && (len(before) > 64 || len(next) > 64)
		if before == next && !seed {
			continue
		}
		if err := c.switchOne(domain, before, next, recovering, seed); err != nil {
			if changed {
				return fmt.Errorf("partial marker transition: %v", err)
			}
			return err
		}
		changed = true
	}
	return nil
}

func (c Caddy) switchOne(domain, before, next string, recovering, seed bool) error {
	if name, err := site.Domain(domain); err != nil || name != domain {
		return errors.Join(ErrUntouched, errors.New("invalid route domain"))
	}
	root := filepath.Join(filepath.Dir(c.path), "keelstead")
	dir := filepath.Join(root, domain)
	for _, path := range []string{root, dir} {
		if err := c.targetDir(path, true); err != nil {
			return errors.Join(ErrUntouched, err)
		}
	}
	saved, err := os.ReadDir(dir)
	if err != nil {
		return errors.Join(ErrUntouched, err)
	}
	current := ""
	for _, f := range saved {
		if current != "" || !f.Type().IsRegular() {
			return errors.Join(ErrUntouched, errors.New("unexpected route directory contents"))
		}
		current = f.Name()
	}
	if current != "" {
		data, e := checked(filepath.Join(dir, current))
		if e != nil || len(data) != 0 {
			return errors.Join(ErrUntouched, errors.New("unexpected marker owner, mode or content"))
		}
	}
	if (recovering || seed && (before == next || current == "")) && current == next {
		return nil
	}
	if current != before && !(seed && current == "") {
		return errors.Join(ErrUntouched, errors.New("unexpected route target; refusing to overwrite"))
	}
	switch {
	case current == "":
		return c.createMarker(filepath.Join(dir, next))
	case next == "":
		err = os.Remove(filepath.Join(dir, current))
	default:
		err = os.Rename(filepath.Join(dir, current), filepath.Join(dir, next))
	}
	if err != nil {
		return err
	}
	return syncTargetDir(dir)
}

// Publish the empty marker without clobbering a pre-existing binding.
func (c Caddy) createMarker(path string) error {
	f, err := os.CreateTemp(filepath.Dir(c.path), ".keelstead-marker-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = errors.Join(f.Chmod(0644), f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = os.Link(f.Name(), path); err != nil {
		return err
	}
	return syncTargetDir(filepath.Dir(path))
}
