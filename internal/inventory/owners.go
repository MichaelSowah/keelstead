// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"strings"
)

// Owned is a site or a copy with the production site it belongs to. Server and
// Backup are set for one that was restored from a backup and is not online yet.
// Original is the site it was made from, as far as the inventory knows: schema 40
// writes it down, and only for a site of this server.
type Owned struct{ ID, Production, Server, Backup, Original string }

// Owners lists everything that belongs to a production site in use. That includes
// copies that are gone, because their history stays with the site.
func (s *Store) Owners(ctx context.Context) ([]Owned, error) {
	v, err := s.schemaVersion()
	if err != nil || v == 1 {
		return nil, err
	}
	query := "SELECT id,id,'','','' FROM sites WHERE domain NOT LIKE '@%'"
	if v >= 12 {
		query = "SELECT e.id,p.id,'','','' FROM environments e JOIN sites p ON p.id=e.application_id WHERE p.domain NOT LIKE '@%'"
	}
	if v >= restoreVersion {
		query = `SELECT e.id,p.id,coalesce(r.source_server,''),coalesce(r.backup_id,''),coalesce(f.original,'') FROM environments e
 JOIN sites p ON p.id=e.application_id LEFT JOIN restored_sites r ON r.site_id=e.id WHERE p.domain NOT LIKE '@%'`
		if v < ServerSchemaVersion {
			query = strings.Replace(query, "f.original", "NULL", 1)
		} else {
			query = strings.Replace(query, " WHERE", " LEFT JOIN restored_from f ON f.site_id=r.site_id WHERE", 1)
		}
	}
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Owned
	for rows.Next() {
		var o Owned
		if err = rows.Scan(&o.ID, &o.Production, &o.Server, &o.Backup, &o.Original); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
