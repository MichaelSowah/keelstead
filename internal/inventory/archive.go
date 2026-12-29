// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

const archiveSchema = `CREATE TABLE archived_sites(
 site_id TEXT PRIMARY KEY REFERENCES sites(id), domain TEXT NOT NULL,
 job_id TEXT NOT NULL UNIQUE REFERENCES jobs(id), archived_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
) STRICT;
PRAGMA user_version=9;`

type Retirement struct{ ID, SiteID, Domain string }

func (s *Store) PendingRetirement() (Retirement, error) {
	var p Retirement
	v, err := s.schemaVersion()
	if err != nil || v < 9 {
		return p, err
	}
	err = s.db.QueryRow(`SELECT j.id,s.id,s.domain FROM jobs j JOIN sites s ON j.target=s.id WHERE j.operation='site.delete' AND j.finished_at IS NULL LIMIT 1`).Scan(&p.ID, &p.SiteID, &p.Domain)
	if errors.Is(err, sql.ErrNoRows) {
		return Retirement{}, nil
	}
	return p, err
}

func (s *Store) CheckRetirement(item site.Site) error {
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	if v >= stagingVersion {
		var active bool
		if err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM environments WHERE application_id=? AND name='staging' AND retired=0)`, item.ID).Scan(&active); err != nil {
			return err
		}
		if active {
			return errors.New("retire staging before deleting its production site")
		}
	}
	return nil
}

func (s *Store) BeginRetirement(item site.Site) (Retirement, error) {
	if err := s.Upgrade(); err != nil {
		return Retirement{}, err
	}
	if err := s.CheckRetirement(item); err != nil {
		return Retirement{}, err
	}
	p := Retirement{uuid.NewString(), item.ID, item.Domain}
	tx, err := s.db.Begin()
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?,'site.delete',?,'retiring')", p.ID, item.ID); err != nil {
		return p, err
	}
	if err = s.linkJob(tx, p.ID); err != nil {
		return p, err
	}
	return p, tx.Commit()
}

// Keep the original site row and its foreign keys. An invalid DNS key
// reserves its identity while releasing the public name for registration.
func (s *Store) Archive(p Retirement) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var v int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v >= stagingVersion {
		if err = change(tx, "UPDATE environments SET retired=1 WHERE id=? AND retired=0", p.SiteID); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE clone_baselines SET retired=1 WHERE job_id=(SELECT baseline_id FROM environments WHERE id=?)", p.SiteID); err != nil {
			return err
		}
	}
	if v >= RoutingSchemaVersion {
		// Every name of a deleted site is free again, and its jobs never start.
		if _, err = tx.Exec("UPDATE site_names SET enabled=0 WHERE site_id=?1; UPDATE cron_jobs SET enabled=0 WHERE site_id=?1", p.SiteID); err != nil {
			return err
		}
		// Nobody can use its keys again. The backup from before still has them.
		if err = dropCertificates(tx, "site_id=?", p.SiteID); err != nil {
			return err
		}
	}
	if v >= FilesSchemaVersion {
		// Nobody deploys its checked files any more, and it asks no package host.
		// The tokens are those of the server and stay.
		if _, err = tx.Exec("DELETE FROM prepared_files WHERE site_id=?1; DELETE FROM access_uses WHERE site_id=?1", p.SiteID); err != nil {
			return err
		}
	}
	if v >= CISchemaVersion {
		// Its lines may still be in root's file. They never open anything again.
		if _, err = tx.Exec(removeCIKeys+" WHERE site_id=?1; DELETE FROM ci_commands WHERE site_id=?1; DELETE FROM ci_files WHERE site_id=?1 AND job_id IS NULL", p.SiteID); err != nil {
			return err
		}
	}
	if v >= ProtectionSchemaVersion {
		if err = retireProtection(tx, p.SiteID); err != nil {
			return err
		}
	}
	if err = change(tx, "INSERT INTO archived_sites(site_id,domain,job_id) VALUES(?,?,?)", p.SiteID, p.Domain, p.ID); err != nil {
		return err
	}
	if err = change(tx, "UPDATE sites SET domain=? WHERE id=? AND domain=?", "@"+p.SiteID, p.SiteID, p.Domain); err != nil {
		return err
	}
	if err = change(tx, "UPDATE jobs SET step='complete',finished_at=CURRENT_TIMESTAMP WHERE id=? AND target=? AND step='retiring'", p.ID, p.SiteID); err != nil {
		return err
	}
	if s.request != "" {
		if _, err = tx.Exec("INSERT INTO jobs(id,operation,target,step,finished_at,request_id) VALUES(?,'site.retired',?,'complete',CURRENT_TIMESTAMP,?)", uuid.NewString(), p.SiteID, s.request); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// A partially retired site has a durable intent and requires a new
// confirmation. Do not guess success from a missing domain.
func (s *Store) RetirementOutcome(id string) (string, string) {
	var done, pending bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs j JOIN archived_sites a ON j.target=a.site_id WHERE j.request_id=r.id AND j.operation='site.retired' AND j.target=r.target AND j.finished_at IS NOT NULL),
 EXISTS(SELECT 1 FROM jobs j WHERE j.operation='site.delete' AND j.target=r.target AND j.finished_at IS NULL)
 FROM request_journal r WHERE r.id=? AND r.operation IN ('retire','stage-retire')`, id).Scan(&done, &pending)
	if err == nil {
		if done {
			return "succeeded", "complete"
		}
		if pending {
			return "failed", "retirement_pending"
		}
	}
	return "", ""
}
