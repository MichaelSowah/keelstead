// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"

	"github.com/keelstead/keelstead/internal/vault"
)

const ServerSchemaVersion = 40

// NewestVersion is the last schema this build can read or write.
const NewestVersion = ServerSchemaVersion

// diskAlert is the one alert that every server begins with.
const diskAlert = "'00000000-0000-4000-8000-000000000080','disk',80,1,1"

// A server from an older schema has no row in any of the new tables except one
// alert for the disk, and sends nothing before somebody sets up a service. The
// secrets of destinations and message services are sealed in the table secrets.
//
// restored_from names the site that a restored one was made from, so that the
// people of the original may see it. It has no reference, because the original may
// be deleted for good.
//
// site_checks says how often a site is asked whether it is up, and 0 never. A
// site without a row is asked every five minutes. disk_limits are in bytes.
//
// destinations are the places for backups outside this server. settings has no
// secret. A period deletes only what remote_copies lists. schedule_id is the
// schedule that made the copy, or empty for a backup somebody sent by hand.
// scope is the site in the backup, because each has its own newest two. upload
// is the number of an upload in parts, so that one cut off by a crash can be
// ended. Copies go through leaving, so that a deletion cut off halfway can go on.
//
// message_services is at most one email service and one Slack channel. Every
// kind of event is reported unless it is in muted_events.
//
// panel_address is the public address of the dashboard, and what protects it
// beside the sign-in. Without a domain only the tunnel leads there. The protection
// can be there before.
const serverSchema = `
CREATE TABLE restored_from(
 site_id TEXT PRIMARY KEY REFERENCES sites(id),
 original TEXT NOT NULL CHECK(length(original)=36 AND original<>site_id)
) STRICT;
CREATE TABLE site_checks(
 site_id TEXT PRIMARY KEY REFERENCES sites(id),
 minutes INTEGER NOT NULL CHECK(minutes IN (0,1,5,15))
) STRICT;
CREATE TABLE disk_limits(
 site_id TEXT PRIMARY KEY REFERENCES sites(id),
 bytes INTEGER NOT NULL CHECK(bytes>0)
) STRICT;
CREATE TABLE server_details(
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 display TEXT NOT NULL CHECK(length(display)<=64),
 region TEXT NOT NULL CHECK(length(region)<=64),
 timezone TEXT NOT NULL CHECK(length(timezone)<=64)
) STRICT;
CREATE TABLE destinations(
 id TEXT PRIMARY KEY CHECK(length(id)=36),
 name TEXT NOT NULL COLLATE NOCASE UNIQUE CHECK(length(name) BETWEEN 1 AND 64),
 kind TEXT NOT NULL CHECK(kind IN ('s3','sftp','webdav')),
 settings TEXT NOT NULL CHECK(json_valid(settings) AND length(CAST(settings AS BLOB))<=8192),
 keep_days INTEGER CHECK(keep_days IN (7,14,30,90)),
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 changed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
) STRICT;
CREATE TABLE schedule_destinations(
 schedule_id TEXT PRIMARY KEY REFERENCES backup_schedules(id) ON DELETE CASCADE,
 destination_id TEXT NOT NULL REFERENCES destinations(id)
) STRICT;
CREATE INDEX schedule_destination ON schedule_destinations(destination_id);
CREATE TABLE remote_copies(
 destination_id TEXT NOT NULL REFERENCES destinations(id),
 backup_id TEXT NOT NULL CHECK(length(backup_id) BETWEEN 1 AND 64),
 schedule_id TEXT NOT NULL DEFAULT '' CHECK(length(schedule_id) IN (0,36)),
 scope TEXT NOT NULL DEFAULT 'host' CHECK(scope='host' OR length(scope)=36),
 size INTEGER NOT NULL CHECK(size>=0),
 state TEXT NOT NULL CHECK(state IN ('sending','kept','leaving')),
 upload TEXT NOT NULL DEFAULT '' CHECK(length(upload)<=2048),
 sent_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(destination_id,backup_id)
) STRICT;
CREATE INDEX remote_copy_schedule ON remote_copies(destination_id,schedule_id,sent_at);
CREATE TABLE message_services(
 kind TEXT PRIMARY KEY CHECK(kind IN ('email','slack')),
 service TEXT NOT NULL CHECK(length(service) BETWEEN 1 AND 32),
 settings TEXT NOT NULL CHECK(json_valid(settings) AND length(CAST(settings AS BLOB))<=4096),
 changed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
) STRICT;
CREATE TABLE muted_events(
 event TEXT PRIMARY KEY CHECK(length(event) BETWEEN 1 AND 64 AND event NOT GLOB '*[^a-z_]*')
) STRICT;
CREATE TABLE metric_alerts(
 id TEXT PRIMARY KEY CHECK(length(id)=36),
 metric TEXT NOT NULL CHECK(metric IN ('cpu','memory','disk','load')),
 threshold REAL NOT NULL CHECK(threshold>0 AND threshold<=10000 AND (metric='load' OR threshold<=100)),
 email INTEGER NOT NULL CHECK(email IN (0,1)),
 slack INTEGER NOT NULL CHECK(slack IN (0,1)),
 enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
) STRICT;
INSERT INTO metric_alerts(id,metric,threshold,email,slack) VALUES(` + diskAlert + `);
CREATE TABLE panel_address(
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 domain TEXT NOT NULL DEFAULT '' CHECK(length(domain)<=253 AND domain NOT GLOB '*[^a-z0-9.-]*'),
 username TEXT NOT NULL DEFAULT '' CHECK(length(username)<=64),
 networks TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(networks) AND length(CAST(networks AS BLOB))<=16384),
 changed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
) STRICT;
PRAGMA user_version=40;`

// DestinationScope, MessageScope and PanelScope are where the secrets of these
// settings are sealed: the access of a destination, the key, password or webhook
// of a message service, and the hash of the password in front of the dashboard.
func DestinationScope(id string) vault.Scope {
	return vault.Scope{Site: "@host", Environment: id, Name: "destination"}
}

func MessageScope(kind string) vault.Scope {
	return vault.Scope{Site: "@host", Environment: kind, Name: "messages"}
}

func PanelScope() vault.Scope {
	return vault.Scope{Site: "@host", Environment: "panel", Name: "password"}
}

// suspendServer closes the public address on a server restored from a backup. Its
// name still leads to the old server. Everything else stays, also the list of
// copies, which no schedule deletes any more. Those that were on their way belong
// to the old server, which may have ended them since.
func suspendServer(tx *sql.Tx, version int) error {
	if version < ServerSchemaVersion {
		return nil
	}
	if _, err := tx.Exec("DELETE FROM panel_address; DELETE FROM remote_copies WHERE state<>'kept'"); err != nil {
		return err
	}
	at := PanelScope()
	_, err := tx.Exec("DELETE FROM secrets WHERE site=? AND environment=? AND name=?", at.Site, at.Environment, at.Name)
	return err
}

// UpgradeServerSchema runs under the same admission as schema 27.
func (s *Store) UpgradeServerSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, ServerSchemaVersion, archive, nil)
}

// ServerReady reports an inventory that knows alerts, limits, destinations and
// the public address of the dashboard.
func (s *Store) ServerReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= ServerSchemaVersion, err
}
