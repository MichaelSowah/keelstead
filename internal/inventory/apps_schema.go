// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import "context"

const AppsSchemaVersion = 39

// NewestVersion is the last schema this build can read or write.
const NewestVersion = AppsSchemaVersion

// A site from an older schema has no row in any of the new tables and keeps
// working as it always did. planned_stages is made again with one more stage, the
// installation of WordPress. No other table refers to it.
//
// wordpress are the PHP sites that run WordPress. In the mode standard it may
// change its own plugins and themes, in managed only Keelstead does. The code of
// a project comes from its owner, so Keelstead updates nothing there. updates
// is the switch for security releases of WordPress itself. administrator is the
// user as whom the dashboard logs in. There is never a password here.
//
// release_wordpress says what a version has. parts lists its plugins and themes
// with their versions. In the mode standard they lie in kept folders, so the list
// is empty.
//
// image_sites are the Docker sites with the choices of this schema. overlap lets
// the old version run until the new one is online, also with kept folders.
// clients gives them the usual names for their database address.
//
// release_image makes a version of a Docker site one with kept folders. folders,
// key and contents mean the same as in release_files, but the paths are full
// ones. site_folders lists these folders for the next version.
//
// proxy_sites follow a new address of their upstream by themselves. Every other
// proxy waits for its operator. keep_host sends the visitor's domain to the
// upstream. A version without a row sends the name of the upstream.
//
// site_news is what Keelstead last found out for a site: newer versions, or a
// new address of its upstream. It can be found again, so no backup has it.
const appsSchema = `
CREATE TABLE wordpress(
 site_id TEXT PRIMARY KEY REFERENCES sites(id),
 mode TEXT NOT NULL CHECK(mode IN ('standard','managed','project')),
 network INTEGER NOT NULL CHECK(network IN (0,1)),
 updates INTEGER NOT NULL CHECK(updates IN (0,1)),
 administrator TEXT NOT NULL DEFAULT '' CHECK(length(administrator)<=60),
 CHECK(mode<>'project' OR network=0 AND updates=0 AND administrator='')
) STRICT;
CREATE TABLE release_wordpress(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 version TEXT NOT NULL CHECK(length(version) BETWEEN 1 AND 40),
 mode TEXT NOT NULL CHECK(mode IN ('standard','managed','project')),
 parts TEXT NOT NULL CHECK(json_valid(parts) AND length(CAST(parts AS BLOB))<=262144),
 CHECK(mode<>'standard' OR parts='[]')
) STRICT;
CREATE TABLE image_sites(
 site_id TEXT PRIMARY KEY REFERENCES sites(id),
 overlap INTEGER NOT NULL CHECK(overlap IN (0,1)),
 clients INTEGER NOT NULL CHECK(clients IN (0,1))
) STRICT;
CREATE TABLE release_image(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 folders TEXT NOT NULL CHECK(json_valid(folders) AND length(CAST(folders AS BLOB))<=65536),
 key TEXT NOT NULL DEFAULT '' CHECK(length(key) IN (0,64)),
 contents TEXT NOT NULL DEFAULT '' CHECK(contents='' OR json_valid(contents)),
 CHECK((key='')=(contents=''))
) STRICT;
CREATE TABLE proxy_sites(
 site_id TEXT PRIMARY KEY REFERENCES sites(id)
) STRICT;
CREATE TABLE release_proxy(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 keep_host INTEGER NOT NULL CHECK(keep_host IN (0,1))
) STRICT;
CREATE TABLE site_news(
 site_id TEXT PRIMARY KEY REFERENCES sites(id),
 found TEXT NOT NULL CHECK(json_valid(found) AND length(CAST(found AS BLOB))<=1048576),
 checked_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
) STRICT;
CREATE TABLE planned_stages_next(
 change_id TEXT NOT NULL REFERENCES planned_changes(id),
 ordinal INTEGER NOT NULL CHECK(ordinal>=0),
 stage TEXT NOT NULL CHECK(stage IN ('register','repository','backup','database','variables','wordpress','check','migrate','online','workers','schedule')),
 state TEXT NOT NULL CHECK(state IN ('planned','started','done','failed')),
 request_id TEXT NOT NULL,
 PRIMARY KEY(change_id,ordinal), UNIQUE(change_id,stage)
) STRICT;
INSERT INTO planned_stages_next(change_id,ordinal,stage,state,request_id) SELECT change_id,ordinal,stage,state,request_id FROM planned_stages ORDER BY rowid;
DROP TABLE planned_stages;
ALTER TABLE planned_stages_next RENAME TO planned_stages;
PRAGMA user_version=39;`

// UpgradeAppsSchema runs under the same admission as schema 27.
func (s *Store) UpgradeAppsSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, AppsSchemaVersion, archive, nil)
}

// AppsReady reports an inventory that knows WordPress, Docker sites with kept
// folders, and proxies with choices.
func (s *Store) AppsReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= AppsSchemaVersion, err
}
