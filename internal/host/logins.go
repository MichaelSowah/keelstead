// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

// A backup of the server records what the database server keeps in place of
// each password. The inventory alone is not enough: a user can change a
// password without Keelstead, and a change can be stopped halfway.

func loginScope(id string, s site.Site, d site.Database) vault.Scope {
	return vault.Scope{Site: s.ID, Environment: s.EnvironmentName, Name: "postgres-logins/" + id + "/" + d.ID}
}

func (m SiteManager) saveLogins(ctx context.Context, b *backup.Manifest, env *backup.Environment, key []byte) error {
	for i, d := range env.Site.Databases() {
		logins, err := m.tools.postgres().Logins(ctx, d)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(logins)
		if err != nil {
			return err
		}
		r, err := vault.SealVersion(key, loginScope(b.ID, env.Site, d), raw, b.KeyVersion)
		if err != nil {
			return err
		}
		env.Databases[i].Logins = &r
	}
	return nil
}

// readLogins is nil for a backup of a version that did not record them.
func readLogins(b backup.Manifest, env backup.Environment, d site.Database, key []byte) (map[string]string, error) {
	for _, c := range env.Databases {
		if c.ID != d.ID || c.Logins == nil {
			continue
		}
		raw, err := vault.Open(key, loginScope(b.ID, env.Site, d), *c.Logins)
		if err != nil {
			return nil, errors.New("cannot read the database logins of the backup")
		}
		logins := map[string]string{}
		return logins, json.Unmarshal(raw, &logins)
	}
	return nil, nil
}

// adoptLogins makes the restored inventory agree with what the database server
// had. A password that it no longer accepted never comes back. If nobody knows
// the one that replaced it, Keelstead makes its own logins a new one, and an
// added user stays without access until it gets a new one.
func adoptLogins(db *inventory.Store, key []byte, s site.Site, d site.Database, logins map[string]string) error {
	if logins == nil {
		return nil
	}
	for _, owner := range []bool{false, true} {
		real := logins[d.Role(owner)]
		now, err := db.DatabasePassword(key, s, d, owner)
		if err != nil {
			return err
		}
		if postgres.Matches(real, now) {
			continue
		}
		next, err := db.NextPassword(key, s, d, owner)
		if err != nil {
			return err
		}
		if next != "" && postgres.Matches(real, next) {
			// Only the record of this change was missing.
			err = db.FinishPassword(key, s, d, owner)
		} else {
			err = db.ReplacePassword(key, s, d, owner, agent.NewDatabasePassword())
		}
		if err != nil {
			return err
		}
	}
	users, err := db.Users(d)
	if err != nil {
		return err
	}
	for _, u := range users {
		// Nobody but Keelstead ever had the password of a second login.
		if u.Role == site.UserSecond || u.State == "adding" || u.State == "removing" {
			continue
		}
		real := logins[u.Name]
		if !postgres.IsVerifier(real) {
			if real, err = postgres.Verifier(agent.NewDatabasePassword()); err != nil {
				return err
			}
		}
		if err = db.ReplaceVerifier(key, s, d, u.DatabaseUser, real); err != nil {
			return err
		}
	}
	return nil
}
