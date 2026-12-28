// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import "context"

const FilesSchemaVersion = 33

// NewestVersion is the last schema this build can read or write.
const NewestVersion = FilesSchemaVersion

// A site or a version from a finished image has no row in these tables.
//
// file_sources says where the files of a site come from. Without a row, or with
// an empty repository, only a ZIP file or CI brings them.
//
// release_files makes a version one from files. files is the digest of the
// prepared tree in the private store. folders lists its writable folders and
// commands holds its own copy of the commands that create files, so a rollback
// runs those of the old version. contents is every folder its containers get, and
// what else Keelstead adds. It is saved before the first container is made, and
// each later check compares with it. key names the folders per version.
//
// prepared_files wait for a deployment, or say why there will be none.
//
// site_folders is the list for the next version. A folder that is no longer
// listed keeps its row and its data. made_at is set once a kept folder has data
// of the site. From then on a missing one is an error and is never made anew.
//
// The token or password of access_secrets is a secret of the server, like the
// one of a registry login.
const filesSchema = `
CREATE TABLE file_sources(
 site_id TEXT PRIMARY KEY REFERENCES sites(id),
 repository TEXT NOT NULL CHECK(length(repository)<=200),
 branch TEXT NOT NULL CHECK(length(branch)<=255),
 folder TEXT NOT NULL CHECK(length(folder)<=200),
 CHECK((repository='')=(branch=''))
) STRICT;
CREATE TABLE release_files(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 files TEXT NOT NULL CHECK(length(files)=64),
 folders TEXT NOT NULL CHECK(json_valid(folders)),
 commands TEXT NOT NULL CHECK(commands='' OR json_valid(commands) AND length(CAST(commands AS BLOB))<=131072),
 key TEXT NOT NULL DEFAULT '' CHECK(length(key) IN (0,64)),
 contents TEXT NOT NULL DEFAULT '' CHECK(contents='' OR json_valid(contents)),
 origin TEXT NOT NULL CHECK(origin IN ('zip','github','ci')),
 revision TEXT NOT NULL CHECK(length(revision) IN (0,40,64)),
 CHECK((key='')=(contents=''))
) STRICT;
CREATE TABLE migration_files(
 job_id TEXT PRIMARY KEY REFERENCES migrations(job_id),
 files TEXT NOT NULL CHECK(length(files)=64)
) STRICT;
CREATE TABLE prepared_files(
 id TEXT PRIMARY KEY, site_id TEXT NOT NULL REFERENCES sites(id),
 origin TEXT NOT NULL CHECK(origin IN ('zip','github','ci')),
 revision TEXT NOT NULL CHECK(length(revision) IN (0,40,64)),
 image TEXT NOT NULL,
 size INTEGER NOT NULL CHECK(size>=0),
 sha256 TEXT NOT NULL CHECK(length(sha256) IN (0,64)),
 state TEXT NOT NULL CHECK(state IN ('receiving','preparing','ready','failed')),
 files TEXT NOT NULL DEFAULT '' CHECK(length(files) IN (0,64)),
 reason TEXT NOT NULL DEFAULT '' CHECK(length(reason)<=64),
 report TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(report) AND length(CAST(report AS BLOB))<=1048576),
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 CHECK((state='ready')=(files<>'')), CHECK((state='failed')=(reason<>''))
) STRICT;
CREATE INDEX prepared_site ON prepared_files(site_id);
CREATE TABLE site_folders(
 site_id TEXT NOT NULL REFERENCES sites(id),
 path TEXT NOT NULL CHECK(length(path) BETWEEN 1 AND 200),
 kept INTEGER NOT NULL CHECK(kept IN (0,1)),
 listed INTEGER NOT NULL CHECK(listed IN (0,1)),
 leave_out TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(leave_out)),
 made_at TEXT,
 PRIMARY KEY(site_id,path,kept), CHECK(kept=1 OR made_at IS NULL)
) STRICT;
CREATE TABLE file_command_sets(
 site_id TEXT NOT NULL REFERENCES sites(id), number INTEGER NOT NULL CHECK(number>0),
 job_id TEXT NOT NULL REFERENCES jobs(id),
 commands TEXT NOT NULL CHECK(json_valid(commands) AND length(CAST(commands AS BLOB))<=131072),
 approved INTEGER NOT NULL CHECK(approved IN (0,1)),
 saved_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(site_id,number)
) STRICT;
CREATE TABLE access_secrets(
 id TEXT PRIMARY KEY,
 kind TEXT NOT NULL CHECK(kind IN ('github','composer')),
 name TEXT NOT NULL COLLATE NOCASE CHECK(length(name) BETWEEN 1 AND 253),
 username TEXT NOT NULL CHECK(length(username)<=256),
 saved_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 UNIQUE(kind,name)
) STRICT;
PRAGMA user_version=33;`

// UpgradeFilesSchema runs under the same admission as schema 27.
func (s *Store) UpgradeFilesSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, FilesSchemaVersion, archive, nil)
}

// FilesReady reports whether this inventory can save a version from files.
func (s *Store) FilesReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= FilesSchemaVersion, err
}
