// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/keelstead/keelstead/internal/site"
)

// Only the CLI may change these directories. Caddy can read the filenames,
// which are derived exclusively from the checked binding and revision.
func targetDir(path string) error {
	if err := os.Mkdir(path, 0755); err == nil {
		if err = os.Chmod(path, 0755); err != nil {
			return err
		}
		parent, err := os.Open(filepath.Dir(path))
		if err != nil {
			return err
		}
		defer parent.Close()
		return parent.Sync()
	} else if !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0755 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return errors.New("unexpected route directory permissions")
	}
	return nil
}

func (c Caddy) switchTarget(from, to map[string]string, recovering bool) error {
	domain := ""
	for _, set := range []map[string]string{from, to} {
		for k := range set {
			if from[k] != to[k] {
				if domain != "" && domain != k {
					return errors.Join(ErrUntouched, errors.New("multiple backend changes"))
				}
				domain = k
			}
		}
	}
	if domain == "" {
		return nil
	}
	if name, err := site.Domain(domain); err != nil || name != domain {
		return errors.Join(ErrUntouched, errors.New("invalid route domain"))
	}
	root := filepath.Join(filepath.Dir(c.path), "keelstead")
	dir := filepath.Join(root, domain)
	for _, path := range []string{root, dir} {
		if err := targetDir(path); err != nil {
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
	next := to[domain]
	if recovering && current == next {
		return nil
	}
	if current != from[domain] {
		return errors.Join(ErrUntouched, errors.New("unexpected route target; refusing to overwrite"))
	}
	switch {
	case current == "":
		f, e := os.OpenFile(filepath.Join(dir, next), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if e != nil {
			return errors.Join(ErrUntouched, e)
		}
		// A forced SSH command may inherit umask 077. Caddy opens this
		// empty marker as its service user to select the active backend.
		if err = errors.Join(f.Chmod(0644), f.Close()); err != nil {
			return err
		}
	case next == "":
		err = os.Remove(filepath.Join(dir, current))
	default:
		err = os.Rename(filepath.Join(dir, current), filepath.Join(dir, next))
	}
	if err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
