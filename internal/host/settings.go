// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"sort"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// environment returns what one release of a site runs with.
func (m SiteManager) environment(db *inventory.Store, s site.Site, c site.Candidate) (site.Environment, error) {
	return m.commandEnvironment(db, s, c, false)
}
func (m SiteManager) commandEnvironment(db *inventory.Store, s site.Site, c site.Candidate, migration bool) (site.Environment, error) {
	var env site.Environment
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return env, err
	}
	settings, err := db.Settings(s, c.Config, key)
	if err != nil {
		return env, err
	}
	s.FilterRecovery(settings)
	// A site on its way online or to another main name starts with its new
	// address. What is saved
	// changes only once visitors can reach it.
	if v, found := settings[site.AddressVariable]; found {
		address, moved, err := db.StartingAddress(s, c.ID, v.Value)
		if err != nil {
			return env, err
		}
		if moved {
			v.Value = address
		} else if s.Recovery {
			v.Value = s.CopyAddress(v.Value)
		}
		settings[site.AddressVariable] = v
	} else if own, err := copyAddress(db, s); err != nil {
		return env, err
	} else if own != "" {
		settings[site.AddressVariable] = site.Setting{Value: own, Visible: true}
	}
	if err = s.CheckIntegrations(settings); err != nil {
		return env, err
	}
	for k, v := range s.StagingControls() {
		if _, exists := settings[k]; !exists {
			env.Values = append(env.Values, k+"="+v)
		}
	}
	links := map[string]string{}
	for k, v := range settings {
		if v.Link != "" {
			links[k] = v.Link
			continue
		}
		env.Values = append(env.Values, k+"="+v.Value)
		if v.Secret {
			env.Mask = append(env.Mask, v.Value)
		}
	}
	if s.Database.ID != "" {
		if s.Database.State != "complete" {
			return env, errors.New("database provisioning incomplete; repeat database create")
		}
		if c.Config >= s.Database.Config {
			if err = attachDatabase(db, key, s, &env, migration, supplied(s.Database, c.Names) && s.ConnectionNames(s.Database.Engine, settings) != nil, links); err != nil {
				return env, err
			}
			links = nil
		}
	}
	if len(links) > 0 {
		return env, errors.New("a variable is filled from a database that this version of the site does not have")
	}
	if err = attachFurther(db, key, s, c.Config, settings, &env); err != nil {
		return env, err
	}
	if s.Uploads {
		env.UploadDir, err = m.host.uploadDir(s, false, siteUser)
		if err != nil {
			return env, err
		}
	}
	sort.Strings(env.Values)
	return env, nil
}

// copyAddress is the address that a staging copy gets when nobody saved one for
// it. An application that reads none on the live site gets none here.
func copyAddress(db *inventory.Store, s site.Site) (string, error) {
	if s.EnvironmentName != "staging" || s.Direct() {
		return "", nil
	}
	prod, err := db.ActiveEnvironment(context.Background(), s.ApplicationID)
	if errors.Is(err, site.ErrMissing) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	saved, err := db.Settings(prod, prod.Config, nil)
	if _, reads := saved[site.AddressVariable]; err != nil || !reads {
		return "", err
	}
	return site.PreviewURL(s.GuardedHost()), nil
}

func (m SiteManager) ChangeSettings(domain string, batch map[string]site.Setting) (revision int64, err error) {
	err = m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
		if s.Direct() {
			return errContainerOnly
		}
		if s.Database.ID != "" {
			if s.Provisioning() {
				return errors.New("database provisioning incomplete")
			}
			for k := range batch {
				if s.Database.Reserves(k) {
					return errors.New("managed database setting is reserved")
				}
			}
		}
		key, e := os.ReadFile(m.host.key())
		if e != nil {
			return e
		}
		revision, e = db.ChangeSettings(s, key, batch)
		return e
	})
	return
}

func (m SiteManager) Settings(domain string) (s site.Site, values map[string]site.Setting, err error) {
	s, err = m.recorded(domain)
	if err != nil {
		return
	}
	err = m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		if s.Direct() {
			return errContainerOnly
		}
		values, e = db.Settings(s, s.Config, nil)
		return e
	})
	return
}
