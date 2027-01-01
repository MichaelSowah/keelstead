// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"

	"github.com/keelstead/keelstead/internal/site"
)

// ServerDetails are what the operator says about this server. TimeZone is for
// new accounts.
type ServerDetails struct{ Display, Region, TimeZone string }

// ServerDetails are empty until somebody saves them.
func (s *Store) ServerDetails() (d ServerDetails, err error) {
	if ready, err := s.ServerReady(); err != nil || !ready {
		return d, err
	}
	err = s.db.QueryRow("SELECT display,region,timezone FROM server_details").Scan(&d.Display, &d.Region, &d.TimeZone)
	if errors.Is(err, sql.ErrNoRows) {
		return d, nil
	}
	return d, err
}

func (s *Store) SaveServerDetails(ctx context.Context, d ServerDetails) error {
	return s.changeServer(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO server_details(singleton,display,region,timezone) VALUES(1,?1,?2,?3) ON CONFLICT(singleton) DO UPDATE SET display=?1,region=?2,timezone=?3", d.Display, d.Region, d.TimeZone)
		return err
	})
}

// DiskLimits are the limits of sites in bytes. A site without one is missing.
func (s *Store) DiskLimits() (map[string]int64, error) {
	limits := map[string]int64{}
	if ready, err := s.ServerReady(); err != nil || !ready {
		return limits, err
	}
	rows, err := s.db.Query("SELECT site_id,bytes FROM disk_limits")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var bytes int64
		if err = rows.Scan(&id, &bytes); err != nil {
			return nil, err
		}
		limits[id] = bytes
	}
	return limits, rows.Err()
}

// SetDiskLimit takes 0 for a site without a limit.
func (s *Store) SetDiskLimit(ctx context.Context, id string, bytes int64) error {
	return s.changeServer(ctx, func(tx *sql.Tx) error {
		var here bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sites WHERE id=?)", id).Scan(&here); err != nil {
			return err
		}
		if !here {
			return site.ErrMissing
		}
		if bytes == 0 {
			_, err := tx.Exec("DELETE FROM disk_limits WHERE site_id=?", id)
			return err
		}
		_, err := tx.Exec("INSERT INTO disk_limits(site_id,bytes) VALUES(?1,?2) ON CONFLICT(site_id) DO UPDATE SET bytes=?2", id, bytes)
		return err
	})
}

// SiteImages are the images of all versions of each site in use. Keelstead keeps
// them for a rollback.
func (s *Store) SiteImages(ctx context.Context) (map[string][]string, error) {
	images := map[string][]string{}
	if v, err := s.schemaVersion(); err != nil || v < deploymentVersion {
		return images, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT c.site_id,coalesce(l.image_id,r.image_id) FROM candidates c JOIN sites s ON s.id=c.site_id
 LEFT JOIN local_images l ON l.job_id=c.job_id LEFT JOIN releases r ON r.id=c.release_id
 WHERE s.domain NOT LIKE '@%' AND coalesce(l.image_id,r.image_id,'')<>'' ORDER BY 1,2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, image string
		if err = rows.Scan(&id, &image); err != nil {
			return nil, err
		}
		images[id] = append(images[id], image)
	}
	return images, rows.Err()
}
