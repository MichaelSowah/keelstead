// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"

	"github.com/keelstead/keelstead/internal/site"
)

const NodeFilesSchemaVersion = 36

// release_start belongs to a version from files, like release_php. It has the
// words of the command that starts it, as site.EncodeStart writes them.
//
// node_clients are the sites whose database address is written for the clients
// of Node.js. A Node.js site from before this schema has no row and keeps the
// address and the names that it always had.
const nodeFilesSchema = `
CREATE TABLE release_start(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 command TEXT NOT NULL CHECK(json_valid(command) AND length(CAST(command AS BLOB)) BETWEEN 4 AND 32768)
) STRICT;
CREATE TABLE node_clients(
 site_id TEXT PRIMARY KEY REFERENCES sites(id)
) STRICT;
PRAGMA user_version=36;`

// UpgradeNodeFilesSchema runs under the same admission as schema 27.
func (s *Store) UpgradeNodeFilesSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, NodeFilesSchemaVersion, archive, nil)
}

func (s *Store) NodeFilesReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= NodeFilesSchemaVersion, err
}

// startClients gives a new site the addresses for Node.js. A staging copy does
// as its production site does, so that both are tested alike. A Go site gets
// those for Go with its first files, see TakeClients. A copy of a Python site
// installs the same groups of packages.
func startClients(tx *sql.Tx, version int, id, kind, parent string) error {
	if kind == "php" && parent != "" && version >= AppsSchemaVersion {
		_, err := tx.Exec("INSERT INTO wordpress(site_id,mode,network,updates,administrator) SELECT ?1,mode,network,updates,administrator FROM wordpress WHERE site_id=?2", id, parent)
		return err
	}
	if kind == "go" && parent != "" && version >= TypesSchemaVersion {
		_, err := tx.Exec("INSERT INTO go_clients(site_id) SELECT ?1 WHERE EXISTS(SELECT 1 FROM go_clients WHERE site_id=?2)", id, parent)
		return err
	}
	if kind == "python" && parent != "" && version >= TypesSchemaVersion {
		_, err := tx.Exec("INSERT INTO package_groups(site_id,names) SELECT ?1,names FROM package_groups WHERE site_id=?2", id, parent)
		return err
	}
	if kind == "docker" && parent != "" && version >= AppsSchemaVersion {
		_, err := tx.Exec("INSERT INTO image_sites(site_id,overlap,clients) SELECT ?1,overlap,clients FROM image_sites WHERE site_id=?2", id, parent)
		return err
	}
	if version < NodeFilesSchemaVersion || kind != "node" {
		return nil
	}
	_, err := tx.Exec("INSERT INTO node_clients(site_id) SELECT ?1 WHERE ?2='' OR EXISTS(SELECT 1 FROM node_clients WHERE site_id=?2)", id, parent)
	return err
}

// importClients keeps what the site had where its backup was made.
func (s *Store) importClients(item, source site.Site) error {
	if source.WordPress.Mode != "" {
		return s.ImportWordPress(item, source.WordPress)
	}
	if source.Managed {
		if ready, err := s.AppsReady(); err != nil {
			return err
		} else if !ready {
			// Its version has folders that this inventory cannot name.
			return s.TooOld(site.ImageUpgrade)
		}
		_, err := s.db.Exec(`INSERT INTO image_sites(site_id,overlap,clients) VALUES(?,?,?)
 ON CONFLICT(site_id) DO UPDATE SET overlap=excluded.overlap,clients=excluded.clients`, item.ID, source.Overlap, source.OwnImage.Clients)
		return err
	}
	if source.GoClients {
		if ready, err := s.TypesReady(); err != nil {
			return err
		} else if !ready {
			return s.TooOld(site.GoUpgrade)
		}
		_, err := s.db.Exec("INSERT INTO go_clients(site_id) VALUES(?) ON CONFLICT DO NOTHING", item.ID)
		return err
	}
	ready, err := s.NodeFilesReady()
	clients := source.Clients() == site.NodeClients
	switch {
	case err != nil || clients && ready:
		return err
	case clients:
		// Its version expects names that this inventory cannot promise.
		return s.TooOld(site.NodeUpgrade)
	case !ready:
		return nil
	}
	_, err = s.db.Exec("DELETE FROM node_clients WHERE site_id=?", item.ID)
	return err
}
