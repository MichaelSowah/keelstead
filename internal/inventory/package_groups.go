// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/keelstead/keelstead/internal/site"
)

// TypesReady reports an inventory that knows Python, and Go sites from files.
func (s *Store) TypesReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= TypesSchemaVersion, err
}

// TakeClients gives a Go site the database addresses for Go right before its
// first version from files. One that already had a version keeps what it has.
func (s *Store) TakeClients(item *site.Site, r site.Release) error {
	if item.Type != "go" || r.Tree.Files == "" || item.GoClients || item.Active.ID != "" {
		return nil
	}
	if ready, err := s.TypesReady(); err != nil {
		return err
	} else if !ready {
		return s.TooOld(site.GoUpgrade)
	}
	_, err := s.db.Exec("INSERT INTO go_clients(site_id) VALUES(?) ON CONFLICT DO NOTHING", item.ID)
	item.GoClients = err == nil
	return err
}

// PackageGroups are the extras and groups of its own packages that a Python
// site wants, for the next time that Keelstead installs them.
func (s *Store) PackageGroups(id string) (names []string, err error) {
	ready, err := s.TypesReady()
	if err != nil || !ready {
		return nil, err
	}
	var text string
	err = s.db.QueryRow("SELECT names FROM package_groups WHERE site_id=?", id).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(text), &names)
	}
	if err == nil {
		err = site.ValidGroups(names)
	}
	return names, err
}

// saveGroups replaces the list. No names is no row.
func saveGroups(db executor, version int, id string, names []string) error {
	if err := site.ValidGroups(names); err != nil {
		return err
	}
	if version < TypesSchemaVersion {
		if len(names) == 0 {
			return nil
		}
		return tooOld(version, site.PythonUpgrade)
	}
	if len(names) == 0 {
		_, err := db.Exec("DELETE FROM package_groups WHERE site_id=?", id)
		return err
	}
	text, err := json.Marshal(names)
	if err == nil {
		_, err = db.Exec("INSERT INTO package_groups(site_id,names) VALUES(?,?) ON CONFLICT(site_id) DO UPDATE SET names=excluded.names", id, string(text))
	}
	return err
}

// KnowsType refuses a new site that this inventory would give other names of
// its database than the page says.
func (s *Store) KnowsType(kind string, files bool) error {
	v, err := s.schemaVersion()
	switch {
	case err != nil:
		return err
	case kind == "node" && v < NodeFilesSchemaVersion:
		return tooOld(v, site.NodeUpgrade)
	case kind == "python" && v < TypesSchemaVersion:
		return tooOld(v, site.PythonUpgrade)
	case kind == "go" && files && v < TypesSchemaVersion:
		return tooOld(v, site.GoUpgrade)
	case kind == "proxy" && v < AppsSchemaVersion:
		return tooOld(v, site.OriginUpgrade)
	case kind == "docker" && v < AppsSchemaVersion:
		return tooOld(v, site.ImageUpgrade)
	}
	return nil
}
