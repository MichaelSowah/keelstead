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
	// Destination is the saved one its copies go to. It is empty for a schedule
	// without copies, and for one that uses offsite.json.
	Destination string
}

// BackupSchedule returns the schedule of a site, or of the whole server for an
// empty ID. It is empty without a row, and before schema 35.
func (s *Store) BackupSchedule(site string) (out BackupSchedule, err error) {
	if ready, e := s.ProtectionReady(); e != nil || !ready {
		return out, e
	}
	columns, e := s.scheduleColumns()
	if e != nil {
		return out, e
	}
	err = s.db.QueryRow("SELECT "+columns+" FROM backup_schedules b WHERE coalesce(site_id,'')=?", site).Scan(&out.ID, &out.Kind, &out.Keep, &out.Destination)
	if errors.Is(err, sql.ErrNoRows) {
		return BackupSchedule{}, nil
	}
	return out, err
}

func (s *Store) scheduleColumns() (string, error) {
	ready, err := s.ServerReady()
	if ready {
		return "id,kind,coalesce(keep_days,0),coalesce((SELECT destination_id FROM schedule_destinations WHERE schedule_id=b.id),'')", err
	}
	return "id,kind,coalesce(keep_days,0),''", err
}

// BackupSchedules returns every schedule by its site. The one of the whole
// server has an empty key.
func (s *Store) BackupSchedules() (map[string]BackupSchedule, error) {
	out := map[string]BackupSchedule{}
	if ready, err := s.ProtectionReady(); err != nil || !ready {
		return out, err
	}
	columns, err := s.scheduleColumns()
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query("SELECT coalesce(site_id,'')," + columns + " FROM backup_schedules b")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var site string
		var b BackupSchedule
		if err = rows.Scan(&site, &b.ID, &b.Kind, &b.Keep, &b.Destination); err != nil {
			return nil, err
		}
		out[site] = b
	}
	return out, rows.Err()
}

// SaveBackupSchedule keeps the ID of a schedule that is there already, so the
// backups it made still belong to it. A new one gets a new ID and owns none.
func (s *Store) SaveBackupSchedule(site, kind string, keep int, destination string) (BackupSchedule, error) {
	if ready, err := s.ProtectionReady(); err != nil {
		return BackupSchedule{}, err
	} else if !ready {
		return BackupSchedule{}, s.TooOld(ErrProtectionSchema)
	}
	ready, err := s.ServerReady()
	if err != nil {
		return BackupSchedule{}, err
	}
	if !ready && destination != "" {
		return BackupSchedule{}, s.TooOld(ErrServerSchema)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return BackupSchedule{}, err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO backup_schedules(id,site_id,kind,keep_days) VALUES(?1,nullif(?2,''),?3,nullif(?4,0))
 ON CONFLICT(coalesce(site_id,'')) DO UPDATE SET kind=excluded.kind,keep_days=excluded.keep_days,changed_at=CURRENT_TIMESTAMP`, uuid.NewString(), site, kind, keep)
	if err == nil && ready {
		_, err = tx.Exec("DELETE FROM schedule_destinations WHERE schedule_id=(SELECT id FROM backup_schedules WHERE coalesce(site_id,'')=?)", site)
	}
	if err == nil && destination != "" {
		_, err = tx.Exec("INSERT INTO schedule_destinations SELECT id,? FROM backup_schedules WHERE coalesce(site_id,'')=?", destination, site)
	}
	if err == nil {
		err = tx.Commit()
	}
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
