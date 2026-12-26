// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/keelstead/keelstead/internal/backup"
)

// siteList names the active sites inside a whole-server backup, so that each
// of them can show when it was last backed up. It is a file of its own: older
// versions read a receipt only up to a small size, and clean up a backup only
// when its folder holds nothing but the archive and the receipt. A backup
// without a list says nothing about a single site.
func (l layout) siteList(id string) string {
	return filepath.Join(l.data, "backup-sites", id+".json")
}

type siteListFile struct {
	ID, SHA256 string
	Sites      []string
}

// The list is read whole. This is room for far more sites than a server has.
const maxSiteList = 8 << 20

// saveSiteList is called for a published backup, and forgets the lists of
// backups that no longer exist.
func (l layout) saveSiteList(r Receipt, sites []string) error {
	path := l.siteList(r.ID)
	dir := filepath.Dir(path)
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := private(dir, true); err != nil {
		return err
	}
	kept, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, f := range kept {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || !backup.ValidID(id) {
			continue
		}
		if _, err = os.Lstat(filepath.Join(l.backups(), id)); errors.Is(err, os.ErrNotExist) {
			if err = os.Remove(filepath.Join(dir, f.Name())); err != nil {
				return err
			}
		}
	}
	b, err := json.Marshal(siteListFile{r.ID, r.SHA256, sites})
	if err != nil || len(b) > maxSiteList {
		return errors.Join(err, errors.New("too many sites for a list"))
	}
	return writeNew(path, b)
}

// includedSites is empty when there is no list that belongs to this archive.
func (l layout) includedSites(r Receipt) []string {
	path := l.siteList(r.ID)
	if r.Scope != "host" || private(filepath.Dir(path), true) != nil || private(path, false) != nil {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxSiteList+1))
	var list siteListFile
	if err != nil || len(b) > maxSiteList || json.Unmarshal(b, &list) != nil || list.ID != r.ID || list.SHA256 != r.SHA256 {
		return nil
	}
	return list.Sites
}

// archivePresent is the cheap check: the file is there with its whole size.
// Only keelstead backup verify reads its content.
func (l layout) archivePresent(r Receipt) bool {
	path := filepath.Join(l.backups(), r.ID, backup.Archive)
	if private(path, false) != nil {
		return false
	}
	st, err := os.Lstat(path)
	return err == nil && r.Size > 0 && st.Size() == r.Size
}
