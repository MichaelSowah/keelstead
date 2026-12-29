// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

func (m SiteManager) EnableUploads(domain string) error {
	return m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
		return m.ensureUploads(db, &s, 65532)
	})
}

// Repeating allocation validates the existing leaf without recreating
// missing data. Each stage gets its own directory under the application.
func (m SiteManager) ensureUploads(db *inventory.Store, s *site.Site, uid int) error {
	if s.Direct() || s.Candidate.Open() {
		return errors.New("resolve any pending candidate on a container site first")
	}
	if _, err := m.host.uploadDir(*s, !s.Uploads, uid); err != nil {
		return err
	}
	if s.Uploads {
		return nil
	}
	if err := db.EnableUploads(*s); err != nil {
		return err
	}
	s.Uploads = true
	return nil
}

// The allocation intent exists, but the first mkdir failed before
// this request created anything. Later failures may need inspection.
type allocationRefused struct{ error }

func (e *allocationRefused) Unwrap() error { return e.error }

// Only the leaf belongs to the application. Never recreate missing data
// silently on a later deploy or let a symlink select another host path.
func (l layout) uploadDir(s site.Site, create bool, uid int) (string, error) {
	if s.EnvironmentName == "staging" && s.ApplicationID == s.ID {
		return "", errors.New("staging storage requires a separate environment")
	}
	created := false
	mkdir := func(name string) error {
		err := os.Mkdir(name, 0700)
		if err == nil {
			created = true
		} else if !created && !errors.Is(err, os.ErrExist) {
			return &allocationRefused{err}
		}
		return err
	}
	dir := l.sites
	for _, id := range []string{s.ApplicationID, s.ID} {
		if uuid.Validate(id) != nil {
			return "", errors.New("invalid storage identity")
		}
		dir = filepath.Join(dir, id)
		if create {
			if err := mkdir(dir); err != nil && !errors.Is(err, os.ErrExist) {
				return "", err
			}
		}
		if err := private(dir, true); err != nil {
			return "", err
		}
	}
	dir = filepath.Join(dir, "uploads")
	if create {
		if err := mkdir(dir); err == nil {
			if err = os.Chown(dir, uid, -1); err != nil {
				return "", err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return dir, closeUploads(dir, uid)
}

// closeUploads sets the mode of the uploads back to 0700. The site owns them, so
// it can change it, and so can its SFTP account.
func closeUploads(dir string, uid int) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || int(info.Sys().(*syscall.Stat_t).Uid) != uid {
		return errors.New("unsafe uploads directory")
	}
	if info.Mode() == os.ModeDir|0700 {
		return nil
	}
	f, err := inspect.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	now, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, now) {
		return errors.New("unsafe uploads directory")
	}
	return unix.Fchmod(descriptor(f), 0700)
}
