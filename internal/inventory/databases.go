// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

const DatabasesSchemaVersion = 30

// NewestVersion is the last schema this build can read or write.
const NewestVersion = DatabasesSchemaVersion

// The first database of a site stays in databases, which migrations refer to.
// A database without a row in database_names keeps the names made from its ID.
// A name stays taken until its site is removed for good. A password is never
// here, and a visible value is known by the exact revision that saved it.
const databasesSchema = `
CREATE TABLE further_databases(
 id TEXT PRIMARY KEY REFERENCES jobs(id),
 site_id TEXT NOT NULL REFERENCES sites(id),
 name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 31),
 config INTEGER NOT NULL,
 removal TEXT UNIQUE REFERENCES jobs(id),
 UNIQUE(site_id,name)
) STRICT;
CREATE TABLE database_names(
 database_id TEXT PRIMARY KEY REFERENCES jobs(id),
 site_id TEXT NOT NULL REFERENCES sites(id),
 engine TEXT NOT NULL CHECK(engine IN ('postgresql','mysql')),
 name TEXT UNIQUE NOT NULL CHECK(length(name) BETWEEN 1 AND 63)
) STRICT;
CREATE TABLE database_accounts(
 name TEXT PRIMARY KEY CHECK(length(name) BETWEEN 1 AND 63),
 database_id TEXT NOT NULL REFERENCES jobs(id),
 site_id TEXT NOT NULL REFERENCES sites(id),
 job_id TEXT NOT NULL REFERENCES jobs(id),
 role TEXT NOT NULL CHECK(role IN ('owner','application','second','read','write','migration'))
) STRICT;
CREATE UNIQUE INDEX own_account ON database_accounts(database_id,role) WHERE role IN ('owner','application','second');
CREATE TABLE visible_settings(
 site_id TEXT NOT NULL, name TEXT NOT NULL, revision INTEGER NOT NULL,
 PRIMARY KEY(site_id,name,revision),
 FOREIGN KEY(site_id,name,revision) REFERENCES settings(site_id,name,revision)
) STRICT;
PRAGMA user_version=30;`

// UpgradeDatabasesSchema runs under the same admission as schema 27.
func (s *Store) UpgradeDatabasesSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, DatabasesSchemaVersion, archive, nil)
}

// CreateDatabase reserves the first or a further database with the names the
// developer chose. The same choice continues one that was interrupted.
func (s *Store) CreateDatabase(item site.Site, c site.DatabaseChoice, key []byte) (site.Database, error) {
	c, err := c.Complete()
	if err != nil {
		return site.Database{}, err
	}
	usual, _ := site.DatabaseChoice{Name: c.Name}.Complete()
	for _, d := range item.Databases() {
		if d.Name != c.Name {
			continue
		}
		if d.Real == "" && c == usual || d.Real == c.Name && d.Owner == c.Owner && d.App == c.App && d.Engine == c.Engine {
			return d, nil
		}
		return site.Database{}, errors.New("this site already has a database with this name")
	}
	v, err := s.schemaVersion()
	if err != nil {
		return site.Database{}, err
	}
	if v < DatabasesSchemaVersion {
		if item.Database.ID != "" || c != usual {
			return site.Database{}, site.DatabasesUpgrade
		}
		return s.PlanDatabase(item, c.Name, key)
	}
	if len(item.Databases()) >= site.MaxDatabases {
		return site.Database{}, site.ErrDatabaseLimit
	}
	return s.reserveDatabase(item, site.Database{ID: uuid.NewString(), Name: c.Name, Config: item.Config + 1, State: "provisioning",
		Engine: c.Engine, Real: c.Name, Owner: c.Owner, App: c.App}, key)
}

func nameFree(tx *sql.Tx, d site.Database) error {
	var taken bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM database_names WHERE name=?) OR EXISTS(SELECT 1 FROM database_accounts WHERE name IN (?,?))`, d.Real, d.Owner, d.App).Scan(&taken)
	if err == nil && taken {
		return site.ErrNameTaken
	}
	return err
}

func saveNames(tx *sql.Tx, item site.Site, d site.Database) error {
	if _, err := tx.Exec("INSERT INTO database_names(database_id,site_id,engine,name) VALUES(?,?,?,?)", d.ID, item.ID, d.Engine, d.Real); err != nil {
		return err
	}
	_, err := tx.Exec("INSERT INTO database_accounts(name,database_id,site_id,job_id,role) VALUES(?1,?3,?4,?3,'owner'),(?2,?3,?4,?3,'application')", d.Owner, d.App, d.ID, item.ID)
	return err
}

// loadNamed adds the chosen names and the databases after the first one.
func (s *Store) loadNamed(item *site.Site) error {
	v, err := s.schemaVersion()
	if err != nil || v < DatabasesSchemaVersion {
		return err
	}
	rows, err := s.db.Query(`SELECT d.id,d.name,j.step,d.config,coalesce(n.engine,''),coalesce(n.name,''),coalesce(o.name,''),coalesce(a.name,'')
 FROM (SELECT id,site_id,name,config FROM databases UNION ALL SELECT id,site_id,name,config FROM further_databases) d
 JOIN jobs j ON j.id=d.id LEFT JOIN database_names n ON n.database_id=d.id
 LEFT JOIN database_accounts o ON o.database_id=d.id AND o.role='owner'
 LEFT JOIN database_accounts a ON a.database_id=d.id AND a.role='application'
 WHERE d.site_id=? ORDER BY d.config,d.id`, item.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var d site.Database
		if err = rows.Scan(&d.ID, &d.Name, &d.State, &d.Config, &d.Engine, &d.Real, &d.Owner, &d.App); err != nil {
			return err
		}
		if d.ID == item.Database.ID {
			item.Database = d
		} else {
			item.Further = append(item.Further, d)
		}
	}
	return rows.Err()
}
