// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
)

const CISchemaVersion = 34

// NewestVersion is the last schema this build can read or write.
const NewestVersion = CISchemaVersion

// Keys. A row says what a key may do now, whatever stands in root's SSH file.
// A new line names only the site and the fingerprint and needs an active row.
// Such a key belongs to one site for good, so its fingerprint is unique. Lines
// from before this schema are old: they work as long as no row stops them, and
// the same old key can have a line for two sites. Rows of stopped and removed
// keys stay, so a line that comes back by hand opens nothing.
//
// The upgrade fills in the old keys from the requests they made. A key that was
// never used has no request. Its line is found in root's file. Actors that are
// no fingerprint come from tests and imports. Earlier lines of a restored site
// are over. See endCILines.
//
// went_online stops a key of a private site: until then a push reached only its
// owner. public_key is what the operator installs and is no secret.
//
// ci_address is what GitHub uses to reach this server. Without a row the
// server suggests one.
//
// release_php belongs to a version, like its port. No row means that the image
// decides, as before this schema.
//
// ci_files is what CI sent: files that arrived completely, or an image for a job
// of the agent. It has what the sender says about them and what became of them.
// status answers from it after a lost connection. The ID is also the one of the
// job, and handed says that the agent was asked for one. reason is all that CI
// hears. code is the exact one for the dashboard, and command the text of the
// command that it is about, never its output. A row stays with its version, and
// only the newest of those without one stay.
const ciKeysSchema = `
CREATE TABLE ci_keys(
 site_id TEXT NOT NULL REFERENCES sites(id),
 fingerprint TEXT NOT NULL CHECK(length(fingerprint)=64 AND fingerprint NOT GLOB '*[^0-9a-f]*'),
 name TEXT NOT NULL CHECK(length(name)<=32 AND name NOT GLOB '*[^a-z0-9-]*'),
 public_key TEXT NOT NULL CHECK(length(public_key)<=128),
 state TEXT NOT NULL CHECK(state IN ('waiting','active','stopped','removed')),
 reason TEXT NOT NULL DEFAULT '' CHECK(reason='' OR reason='went_online' AND state='stopped'),
 old INTEGER NOT NULL CHECK(old IN (0,1)),
 installed INTEGER NOT NULL CHECK(installed IN (0,1)),
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 ends_at TEXT, last_use TEXT,
 PRIMARY KEY(site_id,fingerprint),
 CHECK((ends_at IS NOT NULL)=(state='waiting')),
 CHECK(installed=1 OR state<>'active'), CHECK(installed=0 OR state<>'waiting'),
 CHECK(installed=1 OR old=0), CHECK(old=1 OR (name<>'' AND public_key<>''))
) STRICT;
CREATE UNIQUE INDEX one_ci_key ON ci_keys(fingerprint) WHERE old=0;
INSERT INTO ci_keys(site_id,fingerprint,name,public_key,state,old,installed,last_use)
 SELECT c.site_id,r.actor,'','',CASE WHEN s.domain LIKE '@%' OR EXISTS(SELECT 1 FROM jobs e WHERE e.operation='ci.end' AND e.target=s.id) THEN 'removed' ELSE 'active' END,1,1,max(j.started_at)
 FROM ci_requests r JOIN candidates c ON c.job_id=r.job_id JOIN jobs j ON j.id=r.job_id JOIN sites s ON s.id=c.site_id
 WHERE length(r.actor)=64 AND r.actor NOT GLOB '*[^0-9a-f]*' GROUP BY c.site_id,r.actor;
INSERT INTO ci_keys(site_id,fingerprint,name,public_key,state,old,installed)
 SELECT s.id,substr(j.target,38),'','','active',1,1 FROM jobs j JOIN sites s ON s.id=substr(j.target,1,36) WHERE j.operation='ci.key' AND s.domain NOT LIKE '@%'
 ON CONFLICT(site_id,fingerprint) DO UPDATE SET state='active';
CREATE TABLE ci_commands(
 site_id TEXT PRIMARY KEY REFERENCES sites(id),
 allowed INTEGER NOT NULL CHECK(allowed IN (0,1))
) STRICT;
CREATE TABLE ci_address(
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 host TEXT NOT NULL CHECK(length(host) BETWEEN 1 AND 253),
 port INTEGER NOT NULL CHECK(port BETWEEN 1 AND 65535)
) STRICT;
CREATE TABLE release_php(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 settings TEXT NOT NULL CHECK(json_valid(settings) AND length(CAST(settings AS BLOB))<=16384)
) STRICT;
CREATE TABLE ci_files(
 id TEXT PRIMARY KEY CHECK(length(id)=36),
 site_id TEXT NOT NULL REFERENCES sites(id),
 fingerprint TEXT NOT NULL CHECK(length(fingerprint)=64 AND fingerprint NOT GLOB '*[^0-9a-f]*'),
 expected_revision INTEGER NOT NULL CHECK(expected_revision>=0),
 revision TEXT NOT NULL DEFAULT '' CHECK(length(revision) IN (0,40,64) AND revision NOT GLOB '*[^0-9a-f]*'),
 sha256 TEXT NOT NULL DEFAULT '' CHECK(length(sha256) IN (0,64) AND sha256 NOT GLOB '*[^0-9a-f]*'),
 image TEXT NOT NULL DEFAULT '' CHECK(length(image)<=512),
 handed INTEGER NOT NULL DEFAULT 0 CHECK(handed IN (0,1)),
 state TEXT NOT NULL CHECK(state IN ('running','done','failed')),
 reason TEXT NOT NULL DEFAULT '' CHECK(length(reason)<=32 AND reason NOT GLOB '*[^a-z_]*'),
 code TEXT NOT NULL DEFAULT '' CHECK(length(code)<=48 AND code NOT GLOB '*[^a-z0-9_]*'),
 command TEXT NOT NULL DEFAULT '' CHECK(length(CAST(command AS BLOB))<=4096),
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 job_id TEXT UNIQUE REFERENCES candidates(job_id),
 CHECK((sha256='')=(revision='') AND (sha256='')=(image<>'')),
 CHECK((reason<>'')=(state='failed')), CHECK(code||command='' OR state='failed'),
 CHECK(state<>'done' OR job_id IS NOT NULL)
) STRICT;
PRAGMA user_version=34;`

// removeCIKeys keeps the rows, so that these keys stay blocked.
const removeCIKeys = "UPDATE ci_keys SET state='removed',reason='',ends_at=NULL"

// These journal entries need no newer schema. ciEnded names a site whose lines
// from before a restore are over, and ciWritten a line that root wrote for it
// since, as the ID of the site and the fingerprint.
const (
	ciEnded   = "ci.end"
	ciWritten = "ci.key"
)

// endCILines ends every line that is in root's file now. The restored server
// can be the same machine, with the same file. The backup does not know what
// was stopped since, nor a key that was never used, and before schema 34 it
// knows no stop at all.
func endCILines(tx *sql.Tx) error {
	_, err := tx.Exec(`DELETE FROM jobs WHERE operation='` + ciWritten + `';
INSERT INTO jobs(id,operation,target,step,finished_at) SELECT ` + newUUID + `,'` + ciEnded + `',id,'complete',CURRENT_TIMESTAMP FROM sites s
 WHERE NOT EXISTS(SELECT 1 FROM jobs WHERE operation='` + ciEnded + `' AND target=s.id)`)
	return err
}

// suspendCI ends every key: they belong to the old server and its address.
// Commands wait for a password.
func suspendCI(tx *sql.Tx, version int) error {
	if err := endCILines(tx); err != nil || version < CISchemaVersion {
		return err
	}
	_, err := tx.Exec(removeCIKeys + "; DELETE FROM ci_commands; DELETE FROM ci_address; DELETE FROM ci_files WHERE job_id IS NULL")
	return err
}

// UpgradeCISchema runs under the same admission as schema 27.
func (s *Store) UpgradeCISchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, CISchemaVersion, archive, nil)
}

func (s *Store) CIReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= CISchemaVersion, err
}
