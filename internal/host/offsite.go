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
	"github.com/keelstead/keelstead/internal/management"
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

// PushBackup sends a backup to the destination with this name. Without a name it
// goes where its schedule sends it, or to the one of offsite.json. The network
// operation must never hold the host inventory writer.
func (m SiteManager) PushBackup(ctx context.Context, id, name string) error {
	if !backup.ValidID(id) {
		return errors.New("invalid backup ID")
	}
	made, _ := m.readReceipt(id)
	var to string
	if err := m.withInventory(false, func(db *inventory.Store, _ inventory.Server) (err error) {
		if name != "" {
			to, err = m.placeNamed(db, name)
			return err
		}
		to, err = scheduledPlace(db, made.Schedule)
		return err
	}); err != nil {
		return err
	}
	a := Attempt{ID: uuid.NewString(), Kind: "offsite", Scope: id, Schedule: made.Schedule}
	if to != management.FileDestination {
		a.Destination = to
	}
	_, err := m.trackAttempt(a, func() (Receipt, error) { return Receipt{ID: id}, m.pushBackup(ctx, id, to) })
	return err
}

func (m SiteManager) pushBackup(ctx context.Context, id, destination string) error {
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
	var to place
	err = m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		if receipt.ServerID != h.ID {
			return errors.New("backup belongs to a different server")
		}
		var e error
		to, e = m.placeIn(db, destination)
		return e
	})
	if err != nil {
		return err
	}
	return m.sendTo(ctx, to, receipt)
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
