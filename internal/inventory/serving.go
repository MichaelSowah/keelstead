// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"

	"github.com/keelstead/keelstead/internal/vault"
)

const ServingSchemaVersion = 31

// NewestVersion is the last schema this build can read or write.
const NewestVersion = ServingSchemaVersion

// A credential belongs to the server and serves every site whose image is at
// its registry and path. An empty path means the whole registry. The token is
// in secrets under CredentialScope, never here. The result of the last check
// is one word, so that an answer of a registry can never be kept.
//
// A release without a row in release_serving, and a site without a row in
// site_limits, has what every site had before this schema. The upgrade fills
// nothing in. A NULL in release_serving says that the value is not known: a
// site without a container has no port, and nobody wrote down the limits of a
// release that started before this schema.
const servingSchema = `
CREATE TABLE credentials(
 id TEXT PRIMARY KEY,
 registry TEXT NOT NULL CHECK(length(registry) BETWEEN 1 AND 255),
 path TEXT NOT NULL CHECK(length(path)<=255),
 username TEXT NOT NULL CHECK(length(username) BETWEEN 1 AND 255),
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 changed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 checked_at TEXT,
 result TEXT CHECK(length(result) BETWEEN 1 AND 64 AND result NOT GLOB '*[^a-z_]*'),
 UNIQUE(registry,path), CHECK((checked_at IS NULL)=(result IS NULL))
) STRICT;
CREATE TABLE release_serving(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 port INTEGER CHECK(port BETWEEN 1 AND 65535),
 health TEXT NOT NULL CHECK(health GLOB '/*' AND length(health)<=1024),
 memory_mib INTEGER CHECK(memory_mib BETWEEN 128 AND 65536),
 grace_seconds INTEGER CHECK(grace_seconds BETWEEN 1 AND 60)
) STRICT;
CREATE TABLE site_limits(
 site_id TEXT PRIMARY KEY REFERENCES sites(id),
 grace_seconds INTEGER NOT NULL CHECK(grace_seconds BETWEEN 1 AND 60)
) STRICT;
PRAGMA user_version=31;`

// UpgradeServingSchema runs under the same admission as schema 27.
func (s *Store) UpgradeServingSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, ServingSchemaVersion, archive, nil)
}

// CredentialScope is where the token of a credential is sealed. It carries
// the ID of the credential and not of the server, so a change of the host key
// does not have to rename it. No setting of a site can have this scope.
func CredentialScope(id string) vault.Scope {
	return vault.Scope{Site: "@host", Environment: id, Name: "registry"}
}

// CredentialNames lists where the stored credentials apply, for messages. It
// never reads a user name or a token.
func (s *Store) CredentialNames(ctx context.Context) ([]string, error) {
	v, err := s.schemaVersion()
	if err != nil || v < ServingSchemaVersion {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT CASE path WHEN '' THEN registry ELSE registry||'/'||path END FROM credentials ORDER BY 1")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}
