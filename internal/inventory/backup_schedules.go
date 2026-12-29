// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"

	"github.com/google/uuid"
)

// BackupSchedule is what the inventory knows of scheduled backups. The timer
// of the system knows the time and the destination. Keep is a number of days,
// and 0 deletes nothing.
type BackupSchedule struct {
	ID, Kind string
	Keep     int
}

// BackupSchedule returns the schedule of a site, or of the whole server for an
// empty ID. It is empty without a row, and before schema 35.
func (s *Store) BackupSchedule(site string) (out BackupSchedule, err error) {
	if ready, e := s.ProtectionReady(); e != nil || !ready {
		return out, e
	}
	err = s.db.QueryRow("SELECT id,kind,coalesce(keep_days,0) FROM backup_schedules WHERE coalesce(site_id,'')=?", site).Scan(&out.ID, &out.Kind, &out.Keep)
	if errors.Is(err, sql.ErrNoRows) {
		return BackupSchedule{}, nil
	}
	return out, err
}

// BackupSchedules returns every schedule by its site. The one of the whole
// server has an empty key.
func (s *Store) BackupSchedules() (map[string]BackupSchedule, error) {
	out := map[string]BackupSchedule{}
	if ready, err := s.ProtectionReady(); err != nil || !ready {
		return out, err
	}
	rows, err := s.db.Query("SELECT coalesce(site_id,''),id,kind,coalesce(keep_days,0) FROM backup_schedules")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var site string
		var b BackupSchedule
		if err = rows.Scan(&site, &b.ID, &b.Kind, &b.Keep); err != nil {
			return nil, err
		}
		out[site] = b
	}
	return out, rows.Err()
}

// SaveBackupSchedule keeps the ID of a schedule that is there already, so the
// backups it made still belong to it. A new one gets a new ID and owns none.
func (s *Store) SaveBackupSchedule(site, kind string, keep int) (BackupSchedule, error) {
	if ready, err := s.ProtectionReady(); err != nil {
		return BackupSchedule{}, err
	} else if !ready {
		return BackupSchedule{}, s.TooOld(ErrProtectionSchema)
	}
	_, err := s.db.Exec(`INSERT INTO backup_schedules(id,site_id,kind,keep_days) VALUES(?1,nullif(?2,''),?3,nullif(?4,0))
 ON CONFLICT(coalesce(site_id,'')) DO UPDATE SET kind=excluded.kind,keep_days=excluded.keep_days,changed_at=CURRENT_TIMESTAMP`, uuid.NewString(), site, kind, keep)
	if err != nil {
		return BackupSchedule{}, err
	}
	return s.BackupSchedule(site)
}

// RemoveBackupSchedule forgets a schedule. Nothing deletes its backups after
// that.
func (s *Store) RemoveBackupSchedule(site string) error {
	if ready, err := s.ProtectionReady(); err != nil || !ready {
		return err
	}
	_, err := s.db.Exec("DELETE FROM backup_schedules WHERE coalesce(site_id,'')=?", site)
	return err
}

// NeededArchives are backups that something else still needs. Named has the
// proof of each removal that began or finished, and a finished one leaves its
// proof only in the audit. It also has the backup from before the last upgrade
// of the inventory, the only way back to the older version. OneOf has, for each site that
// is deleted and still has its data here, the backups that prove it is saved,
// the newest first. The first of them that still exists must stay.
type NeededArchives struct {
	Named map[string]bool
	OneOf [][]string
}

func (s *Store) NeededArchives() (out NeededArchives, err error) {
	out.Named = map[string]bool{}
	version, err := s.schemaVersion()
	if err != nil || version < PurgeSchemaVersion {
		return out, err
	}
	rows, err := s.db.Query(`SELECT site,archive FROM (
  SELECT '' AS site,archive_id AS archive,'' AS completed FROM purge_intents WHERE archive_id IS NOT NULL
  UNION SELECT '',archive_id,'' FROM purge_audit WHERE phase='completed' AND archive_id IS NOT NULL
  UNION SELECT '',archive_id,'' FROM purge_audit WHERE sequence=(SELECT max(sequence) FROM purge_audit WHERE phase='upgrade') AND archive_id IS NOT NULL
  UNION SELECT environment_id,archive_id,completed FROM purge_coverage c
   WHERE NOT EXISTS(SELECT 1 FROM purge_completions f WHERE f.environment_id=c.environment_id)
 ) ORDER BY site,julianday(completed) DESC,archive`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var last string
	for rows.Next() {
		var site, archive string
		if err = rows.Scan(&site, &archive); err != nil {
			return out, err
		}
		switch {
		case site == "":
			out.Named[archive] = true
		case site != last:
			last = site
			out.OneOf = append(out.OneOf, []string{archive})
		default:
			n := len(out.OneOf) - 1
			out.OneOf[n] = append(out.OneOf[n], archive)
		}
	}
	return out, rows.Err()
}
