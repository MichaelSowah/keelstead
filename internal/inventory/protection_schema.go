// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"regexp"
)

const ProtectionSchemaVersion = 35

// NewestVersion is the last schema this build can read or write.
const NewestVersion = ProtectionSchemaVersion

// visitor_names are the names for basic authentication. The hash of each
// password is in secrets, sealed for the site. See visitorScope. A routing
// document never holds a name, so an earlier version cannot bring one back.
//
// sftp_accounts are users of this server, so a name exists once. uid is the
// number of that user. An account that came with a backup has none until someone
// turns it on. 65532 belongs to the sites. home is the kept writable folder in
// which it starts, or empty for the uploads. The public key is no secret.
//
// backup_schedules says how often a schedule runs and for how many days its
// backups stay. Each backup carries the id, so a schedule that is removed and
// made again deletes nothing of the one before. A row without a site is for the whole server. The timer of the
// system still knows the time. Without a row it is daily, as before this schema,
// and without days nothing is deleted.
//
// trash knows where a file in the trash of a site came from. place is the
// folder like home, and path the rest. A file name can be any bytes, so it is no
// text. The row comes before the file moves and goes after it left, and state
// says which of the two may not have happened yet.
//
// cloudflare_networks is the list of networks that the operator accepted last.
// The Caddyfile is made from it, so it belongs to the server like the sites, and
// a repair or a restore gives the same file. Without a row the list that came
// with this version counts.
//
// purge_extras is purge_resources for what came later. That table fixes its
// list of kinds. The steps of one removal are numbered across both. See
// purgeSteps.
const protectionSchema = `
CREATE TABLE visitor_names(
 site_id TEXT NOT NULL REFERENCES sites(id),
 name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 64 AND name NOT GLOB '*[^A-Za-z0-9._@-]*'),
 changed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(site_id,name)
) STRICT;
CREATE TABLE sftp_accounts(
 name TEXT PRIMARY KEY CHECK(length(name) BETWEEN 1 AND 32 AND name GLOB '[a-z]*' AND name NOT GLOB '*[^a-z0-9_-]*'),
 site_id TEXT NOT NULL REFERENCES sites(id),
 uid INTEGER UNIQUE CHECK(uid>=1000 AND uid<>65532),
 label TEXT NOT NULL DEFAULT '' CHECK(length(label)<=64),
 public_key TEXT NOT NULL CHECK(length(public_key) BETWEEN 1 AND 4096 AND public_key NOT GLOB '*[^ -~]*'),
 home TEXT NOT NULL DEFAULT '' CHECK(length(CAST(home AS BLOB))<=1024),
 enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 last_used TEXT,
 CHECK(enabled=0 OR uid IS NOT NULL)
) STRICT;
CREATE INDEX sftp_accounts_site ON sftp_accounts(site_id);
CREATE TABLE backup_schedules(
 id TEXT PRIMARY KEY CHECK(length(id)=36),
 site_id TEXT REFERENCES sites(id),
 kind TEXT NOT NULL CHECK(kind IN ('hourly','daily','weekly')),
 keep_days INTEGER CHECK(keep_days IN (7,14,30,90)),
 changed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
) STRICT;
CREATE UNIQUE INDEX one_backup_schedule ON backup_schedules(coalesce(site_id,''));
CREATE TABLE trash(
 id TEXT PRIMARY KEY CHECK(length(id)=36),
 site_id TEXT NOT NULL REFERENCES sites(id),
 place TEXT NOT NULL CHECK(length(CAST(place AS BLOB))<=1024),
 path BLOB NOT NULL CHECK(length(path) BETWEEN 1 AND 4096),
 directory INTEGER NOT NULL CHECK(directory IN (0,1)),
 size INTEGER NOT NULL CHECK(size>=0),
 reason TEXT NOT NULL CHECK(reason IN ('deleted','replaced','edited')),
 state TEXT NOT NULL CHECK(state IN ('arriving','kept','leaving')),
 deleted_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
) STRICT;
CREATE INDEX trash_site ON trash(site_id,deleted_at);
CREATE TABLE cloudflare_networks(
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 networks TEXT NOT NULL CHECK(length(networks) BETWEEN 1 AND 16384),
 accepted_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
) STRICT;
CREATE TABLE purge_extras(
 operation_id TEXT NOT NULL REFERENCES purge_intents(id),
 ordinal INTEGER NOT NULL CHECK(ordinal>=0),
 kind TEXT NOT NULL CHECK(kind IN ('trash','sftp_user')),
 identity_sha256 TEXT NOT NULL CHECK(length(identity_sha256)=64),
 state TEXT NOT NULL CHECK(state IN ('planned','started','verified')),
 PRIMARY KEY(operation_id,ordinal), UNIQUE(operation_id,kind,identity_sha256)
) STRICT;
PRAGMA user_version=35;`

// These limits are for one site.
const (
	MaxVisitors     = 10
	MaxSFTPAccounts = 10
)

var accountName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// retireProtection closes what lets anyone in or starts by itself. Names, their
// hashes and the trash stay until the site is deleted for good.
func retireProtection(tx *sql.Tx, id string) error {
	_, err := tx.Exec("UPDATE sftp_accounts SET enabled=0 WHERE site_id=?1; DELETE FROM backup_schedules WHERE site_id=?1", id)
	return err
}

// suspendProtection turns off every SFTP account. Its user number belongs to
// the old server and may be taken here. Timers and the trash stayed there, so
// every schedule is manual again and the trash is empty.
func suspendProtection(tx *sql.Tx, version int) error {
	if version < ProtectionSchemaVersion {
		return nil
	}
	_, err := tx.Exec("UPDATE sftp_accounts SET enabled=0,uid=NULL,last_used=NULL; DELETE FROM backup_schedules; DELETE FROM trash")
	return err
}

// UpgradeProtectionSchema runs under the same admission as schema 27.
func (s *Store) UpgradeProtectionSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, ProtectionSchemaVersion, archive, nil)
}

func (s *Store) ProtectionReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= ProtectionSchemaVersion, err
}
