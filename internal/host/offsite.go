// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
)

func (l layout) remote() (*backup.Remote, error) {
	path := filepath.Join(l.config, "offsite.json")
	if err := private(path, false); err != nil {
		return nil, fmt.Errorf("configure off-site backups: %w", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return backup.NewRemote(b)
}

// The network operation must never hold the host inventory writer.
func (m SiteManager) PushBackup(ctx context.Context, id string) error {
	if !backup.ValidID(id) {
		return errors.New("invalid backup ID")
	}
	made, _ := m.readReceipt(id)
	_, err := m.trackAttempt(Attempt{ID: uuid.NewString(), Kind: "offsite", Scope: id, Schedule: made.Schedule}, func() (Receipt, error) { return Receipt{ID: id}, m.pushBackup(ctx, id) })
	return err
}
func (m SiteManager) pushBackup(ctx context.Context, id string) error {
	pin, err := lock(filepath.Join(m.host.backups(), id))
	if err != nil {
		return err
	}
	defer pin.Close()
	receipt, err := m.readReceipt(id)
	if err == nil {
		err = checkArchive(ctx, filepath.Join(m.host.backups(), id, backup.Archive), receipt)
	}
	if err != nil {
		return err
	}
	var remote *backup.Remote
	err = m.withInventory(false, func(_ *inventory.Store, h inventory.Server) error {
		if receipt.ServerID != h.ID {
			return errors.New("backup belongs to a different server")
		}
		var e error
		remote, e = m.host.remote()
		return e
	})
	if err != nil {
		return err
	}
	return m.sendChecked(ctx, remote, receipt)
}
func (m SiteManager) sendChecked(ctx context.Context, remote *backup.Remote, receipt Receipt) error {
	id := receipt.ID
	data, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	file, err := os.Open(filepath.Join(m.host.backups(), id, backup.Archive))
	if err != nil {
		return err
	}
	defer file.Close()
	return remote.Push(ctx, id, file, receipt.Size, receipt.SHA256, data)
}
