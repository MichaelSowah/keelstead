// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"slices"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/sshkeys"
)

// ManagementKeptAccess lists the CI keys, SFTP accounts and database logins of each
// site. They belong to the site, so they still work after a person is removed.
func (m SiteManager) ManagementKeptAccess(ctx context.Context) ([]management.KeptAccess, error) {
	out := []management.KeptAccess{}
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		keys, err := db.CIKeys("")
		if err != nil {
			return err
		}
		users, err := db.AddedUsers()
		if err != nil {
			return err
		}
		var accounts []inventory.SFTPAccount
		ready, err := db.ProtectionReady()
		if err == nil && ready {
			accounts, err = db.SFTPAccounts("")
		}
		if err != nil {
			return err
		}
		of := func(id string) *management.KeptAccess {
			if i := slices.IndexFunc(out, func(k management.KeptAccess) bool { return k.EnvironmentID == id }); i >= 0 {
				return &out[i]
			}
			out = append(out, management.KeptAccess{EnvironmentID: id, CIKeys: []string{}, SFTP: []string{}, DatabaseUsers: []string{}})
			return &out[len(out)-1]
		}
		for _, k := range keys {
			if k.State == inventory.KeyActive || k.State == inventory.KeyWaiting {
				to := of(k.SiteID)
				to.CIKeys = append(to.CIKeys, cmp.Or(k.Name, sshkeys.Display(k.Fingerprint)))
			}
		}
		for _, a := range accounts {
			if a.On {
				to := of(a.Site)
				to.SFTP = append(to.SFTP, a.Name)
			}
		}
		for _, u := range users {
			to := of(u.Site)
			to.DatabaseUsers = append(to.DatabaseUsers, u.Name)
		}
		return nil
	})
	return out, err
}

// ManagementEmailReady says whether Keelstead can send email.
func (m SiteManager) ManagementEmailReady(ctx context.Context) (ready bool, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (err error) {
		ready, err = db.SendsEmail()
		return err
	})
	return ready, err
}
