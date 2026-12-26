// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func (m SiteManager) localReceipts(server string) ([]Receipt, error) {
	root := m.host.backups()
	if err := private(root, true); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var sets []Receipt
	for _, d := range dirs {
		if !backup.ValidID(d.Name()) {
			continue
		}
		r, e := m.readReceipt(d.Name())
		if e != nil || r.ServerID != server || r.Completed.IsZero() {
			return nil, fmt.Errorf("%w: check %s/receipt.json, backup times may be incomplete", ErrBackupWarning, d.Name())
		}
		path := filepath.Join(root, r.ID, backup.Archive)
		if e = private(path, false); e != nil {
			return nil, e
		}
		if fi, e := os.Stat(path); e != nil || fi.Size() != r.Size || r.Size <= 0 {
			return nil, errors.New("missing or truncated backup " + r.ID)
		}
		sets = append(sets, r)
	}
	sortReceipts(sets)
	return sets, nil
}

func sortReceipts(sets []Receipt) {
	slices.SortFunc(sets, func(a, b Receipt) int {
		if a.Completed.Equal(b.Completed) {
			return strings.Compare(a.ID, b.ID)
		}
		return b.Completed.Compare(a.Completed)
	})
}

// Both previews use the same sorted set and pending purge pin.
func removalCandidates(sets []Receipt, keep int, pin string) []Receipt {
	var remove []Receipt
	count := map[string]int{}
	for _, r := range sets {
		count[r.Scope]++
		if count[r.Scope] <= keep || r.ID == pin {
			continue
		}
		remove = append(remove, r)
	}
	return remove
}

type Retention struct {
	Remove       []Receipt
	Confirmation string
}

// Recompute the complete set under the same lock as capture. Verify all
// survivors and refuse unfamiliar files before deleting the first byte.
func (m SiteManager) Prune(keep int, confirm string) (p Retention, err error) {
	if keep < 2 {
		return p, errors.New("retain at least two backups per scope")
	}
	err = m.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
		_, pin, e := db.PendingPurge()
		if e != nil {
			return e
		}
		sets, e := m.localReceipts(h.ID)
		if e != nil {
			return e
		}
		p.Remove = removalCandidates(sets, keep, pin)
		for _, r := range p.Remove {
			files, e := os.ReadDir(filepath.Join(m.host.backups(), r.ID))
			if e != nil {
				return e
			}
			if len(files) != 2 {
				return errors.New("unexpected files in backup " + r.ID)
			}
		}
		if len(p.Remove) == 0 {
			if confirm != "" {
				return errors.New("retention plan changed")
			}
			return nil
		}
		b, _ := json.Marshal(sets)
		p.Confirmation = fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "prune-v2/%s/%d/%s/%s", h.ID, keep, pin, b)))
		if confirm == "" {
			return nil
		}
		if confirm != p.Confirmation {
			return errors.New("retention plan changed; repeat --check")
		}
		for _, r := range p.Remove {
			pin, e := lock(filepath.Join(m.host.backups(), r.ID))
			if e != nil {
				return fmt.Errorf("backup %s in use: %w", r.ID, e)
			}
			defer pin.Close()
		}
		for _, r := range sets {
			if _, e = m.VerifyBackup(r.ID); e != nil {
				return e
			}
		}
		for _, r := range p.Remove {
			dir := filepath.Join(m.host.backups(), r.ID)
			// Move a whole set out of the receipt namespace before removing its two files.
			trash := filepath.Join(m.host.backups(), ".pruning-"+r.ID)
			if e = renameNew(dir, trash); e != nil {
				return e
			}
			for _, f := range []string{backup.Archive, "receipt.json", ""} {
				if e = os.Remove(filepath.Join(trash, f)); e != nil {
					return e
				}
			}
			if e = os.Remove(m.host.siteList(r.ID)); e != nil && !errors.Is(e, os.ErrNotExist) {
				return e
			}
		}
		return nil
	})
	return
}
