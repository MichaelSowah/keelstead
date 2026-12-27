// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import "context"

const RoutingSchemaVersion = 32

// NewestVersion is the last schema this build can read or write.
const NewestVersion = RoutingSchemaVersion

// A site without a row in these tables is served as before.
//
// Names. A name belongs to one site. The first index and the four triggers
// refuse a second owner, also a name that an unfinished change wants. A name
// that is not enabled belongs to a restored or a deleted site. It holds nothing.
//
// Changes. One change of the routes can be open on the whole server. A new
// main name has a row in route_edits and one in route_changes, with one job.
//
// Certificates. The key and the certificate itself are a secret of the site.
// covers holds every name in the certificate, also the ones nobody uses. Caddy
// loads the active ones. new is saved and not in use yet, or again after a
// restore. retired was replaced.
//
// Commands. version is an ID made when a deployment of a new version starts, for
// a promotion before its release exists. A release that repeats that version,
// such as the one that puts a private site online, keeps the same ID. So it finds
// the same steps and cannot run a command twice. Command 0 is the migration, the
// others are numbered as in their set. database_id is empty without a managed one.
//
// approved is set by a password and lost in a restore. holder is the job or
// the request that paused the scheduled jobs of a site.
const routingSchema = `
CREATE TABLE site_names(
 site_id TEXT NOT NULL REFERENCES sites(id),
 name TEXT NOT NULL COLLATE NOCASE CHECK(length(name) BETWEEN 1 AND 253),
 serves INTEGER NOT NULL CHECK(serves IN (0,1)),
 enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
 PRIMARY KEY(site_id,name)
) STRICT;
CREATE UNIQUE INDEX enabled_name ON site_names(name) WHERE enabled=1;
CREATE TABLE route_edits(
 job_id TEXT PRIMARY KEY REFERENCES jobs(id),
 site_id TEXT NOT NULL REFERENCES sites(id),
 before TEXT NOT NULL, after TEXT NOT NULL,
 names TEXT NOT NULL CHECK(json_valid(names)),
 finished INTEGER NOT NULL DEFAULT 0 CHECK(finished IN (0,1))
) STRICT;
CREATE UNIQUE INDEX open_route_edit ON route_edits(finished) WHERE finished=0;
CREATE TRIGGER new_name_is_free BEFORE INSERT ON site_names
 WHEN NEW.enabled=1 AND EXISTS(SELECT 1 FROM sites WHERE domain=NEW.name)
 BEGIN SELECT RAISE(ABORT,'this name is the main name of a site'); END;
CREATE TRIGGER changed_name_is_free BEFORE UPDATE ON site_names
 WHEN NEW.enabled=1 AND EXISTS(SELECT 1 FROM sites WHERE domain=NEW.name)
 BEGIN SELECT RAISE(ABORT,'this name is the main name of a site'); END;
CREATE TRIGGER new_domain_is_free BEFORE INSERT ON sites
 WHEN EXISTS(SELECT 1 FROM site_names WHERE name=NEW.domain AND enabled=1)
 OR EXISTS(SELECT 1 FROM route_edits e,json_each(e.names) n WHERE e.finished=0 AND e.site_id<>NEW.id AND n.value=NEW.domain COLLATE NOCASE)
 BEGIN SELECT RAISE(ABORT,'this name belongs to another site'); END;
CREATE TRIGGER changed_domain_is_free BEFORE UPDATE OF domain ON sites
 WHEN EXISTS(SELECT 1 FROM site_names WHERE name=NEW.domain AND enabled=1)
 OR EXISTS(SELECT 1 FROM route_edits e,json_each(e.names) n WHERE e.finished=0 AND e.site_id<>NEW.id AND n.value=NEW.domain COLLATE NOCASE)
 BEGIN SELECT RAISE(ABORT,'this name belongs to another site'); END;
CREATE TRIGGER one_route_edit BEFORE INSERT ON route_edits
 WHEN EXISTS(SELECT 1 FROM route_changes r JOIN jobs j ON j.id=r.job_id WHERE j.finished_at IS NULL AND r.job_id<>NEW.job_id)
 BEGIN SELECT RAISE(ABORT,'another change of the routes is open'); END;
CREATE TRIGGER one_route_change BEFORE INSERT ON route_changes
 WHEN EXISTS(SELECT 1 FROM route_edits WHERE finished=0 AND job_id<>NEW.job_id)
 BEGIN SELECT RAISE(ABORT,'another change of the routes is open'); END;
CREATE TABLE certificates(
 id TEXT PRIMARY KEY, site_id TEXT NOT NULL REFERENCES sites(id),
 job_id TEXT NOT NULL REFERENCES jobs(id),
 fingerprint TEXT NOT NULL CHECK(length(fingerprint)=64),
 issuer TEXT NOT NULL CHECK(length(issuer)<=512),
 covers TEXT NOT NULL CHECK(json_valid(covers)),
 not_before TEXT NOT NULL, not_after TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('new','active','retired'))
) STRICT;
CREATE TABLE certificate_names(
 site_id TEXT NOT NULL REFERENCES sites(id),
 name TEXT NOT NULL COLLATE NOCASE CHECK(length(name) BETWEEN 1 AND 253),
 certificate_id TEXT NOT NULL REFERENCES certificates(id),
 PRIMARY KEY(site_id,name)
) STRICT;
CREATE TABLE routing_versions(
 site_id TEXT NOT NULL REFERENCES sites(id), number INTEGER NOT NULL CHECK(number>0),
 job_id TEXT NOT NULL REFERENCES jobs(id),
 document TEXT NOT NULL CHECK(length(CAST(document AS BLOB))<=65536),
 applied_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(site_id,number)
) STRICT;
CREATE TABLE site_routing(
 site_id TEXT PRIMARY KEY REFERENCES sites(id), active INTEGER,
 redirect_code INTEGER NOT NULL DEFAULT 301 CHECK(redirect_code IN (301,302,307,308)),
 FOREIGN KEY(site_id,active) REFERENCES routing_versions(site_id,number)
) STRICT;
CREATE TABLE command_sets(
 site_id TEXT NOT NULL REFERENCES sites(id), number INTEGER NOT NULL CHECK(number>0),
 job_id TEXT NOT NULL REFERENCES jobs(id),
 commands TEXT NOT NULL CHECK(json_valid(commands) AND length(CAST(commands AS BLOB))<=131072),
 approved INTEGER NOT NULL CHECK(approved IN (0,1)),
 saved_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(site_id,number)
) STRICT;
CREATE TABLE release_commands(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 version TEXT NOT NULL CHECK(length(version)=36),
 site_id TEXT NOT NULL, set_number INTEGER NOT NULL,
 omitted TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(omitted)),
 FOREIGN KEY(site_id,set_number) REFERENCES command_sets(site_id,number)
) STRICT;
CREATE TABLE command_steps(
 version TEXT NOT NULL CHECK(length(version)=36),
 site_id TEXT NOT NULL, set_number INTEGER NOT NULL,
 command INTEGER NOT NULL CHECK(command BETWEEN 0 AND 10),
 database_id TEXT NOT NULL,
 job_id TEXT UNIQUE REFERENCES jobs(id),
 state TEXT NOT NULL CHECK(state IN ('planned','started','ok','failed','timed_out','interrupted','unknown','skipped')),
 exit_code INTEGER CHECK(exit_code BETWEEN 0 AND 255),
 started_at TEXT, finished_at TEXT,
 PRIMARY KEY(version,command,database_id),
 FOREIGN KEY(site_id,set_number) REFERENCES command_sets(site_id,number),
 CHECK((job_id IS NULL)=(state IN ('planned','skipped'))),
 CHECK((started_at IS NULL)=(state IN ('planned','skipped'))),
 CHECK((finished_at IS NULL)=(state IN ('planned','started','skipped'))),
 CHECK(state<>'ok' OR exit_code=0)
) STRICT;
CREATE TABLE cron_jobs(
 id TEXT PRIMARY KEY, site_id TEXT NOT NULL REFERENCES sites(id),
 name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 64),
 schedule TEXT NOT NULL CHECK(length(schedule) BETWEEN 9 AND 256),
 command TEXT NOT NULL CHECK(length(CAST(command AS BLOB)) BETWEEN 1 AND 4096),
 seconds INTEGER NOT NULL CHECK(seconds BETWEEN 1 AND 86400),
 enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
 approved INTEGER NOT NULL CHECK(approved IN (0,1)),
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 UNIQUE(site_id,name), CHECK(enabled=0 OR approved=1)
) STRICT;
CREATE TABLE cron_pauses(
 site_id TEXT NOT NULL REFERENCES sites(id),
 source TEXT NOT NULL CHECK(source IN ('operator','change')),
 holder TEXT NOT NULL CHECK(length(holder)=36),
 paused_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(site_id,source)
) STRICT;
CREATE TABLE shown_commands(
 generation TEXT PRIMARY KEY,
 environment_id TEXT NOT NULL REFERENCES environments(id)
) STRICT;
PRAGMA user_version=32;`

// UpgradeRoutingSchema runs under the same admission as schema 27.
func (s *Store) UpgradeRoutingSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, RoutingSchemaVersion, archive, nil)
}
