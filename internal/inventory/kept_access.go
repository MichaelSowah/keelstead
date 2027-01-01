// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import "database/sql"

// SiteUser is a login that somebody added to the database of a site.
type SiteUser struct{ Site, Name string }

// AddedUsers lists the added logins of every database.
func (s *Store) AddedUsers() (out []SiteUser, err error) {
	v, err := s.schemaVersion()
	if err != nil || v < DatabasesSchemaVersion {
		return nil, err
	}
	err = s.eachOf("SELECT site_id,name FROM database_accounts WHERE role NOT IN ('owner','application') ORDER BY name", nil, func(rows *sql.Rows) error {
		var u SiteUser
		err := rows.Scan(&u.Site, &u.Name)
		out = append(out, u)
		return err
	})
	return out, err
}

// SendsEmail says that a service that sends email is set up.
func (s *Store) SendsEmail() (ready bool, err error) {
	v, err := s.schemaVersion()
	if err != nil || v < ServerSchemaVersion {
		return false, err
	}
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM message_services WHERE kind='email')").Scan(&ready)
	return ready, err
}
