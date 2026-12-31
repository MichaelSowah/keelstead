// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"

	"github.com/keelstead/keelstead/internal/site"
)

const NodeFilesSchemaVersion = 36

// NewestVersion is the last schema this build can read or write.
const NewestVersion = NodeFilesSchemaVersion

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

// startNodeClients gives a new site the addresses for Node.js. A staging copy
// does as its production site does, so that both are tested alike.
func startNodeClients(tx *sql.Tx, version int, id, kind, parent string) error {
	if version < NodeFilesSchemaVersion || kind != "node" {
		return nil
	}
	_, err := tx.Exec("INSERT INTO node_clients(site_id) SELECT ?1 WHERE ?2='' OR EXISTS(SELECT 1 FROM node_clients WHERE site_id=?2)", id, parent)
	return err
}

// importNodeClients keeps what the site had where its backup was made.
func (s *Store) importNodeClients(item, source site.Site) error {
	ready, err := s.NodeFilesReady()
	clients := source.NodeAddress()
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
