// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// InventoryDigest streams the occupied pages in a single SQLite read
// snapshot. Include page 1 (schema and commit counter) and overflow pages.
// Free pages are intentionally excluded: SQLite can reuse them and leave
// different unused bytes behind after rolling back a killed transaction.
// dbstat walks in name/path order and sqlite_dbpage reads through the pager.
// Both virtual tables are built into the pinned SQLite driver.
func (s *Store) InventoryDigest(ctx context.Context) (string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.pgno,p.data FROM dbstat('main') AS s
 CROSS JOIN sqlite_dbpage('main') AS p ON p.pgno=s.pageno
 ORDER BY s.name,s.path`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	h := sha256.New()
	var header bool
	var number [8]byte
	for rows.Next() {
		var pg uint64
		var data []byte
		if err = rows.Scan(&pg, &data); err != nil {
			return "", err
		}
		if pg == 1 {
			header = true
		}
		binary.BigEndian.PutUint64(number[:], pg)
		h.Write(number[:])
		h.Write(data)
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	if !header {
		return "", errors.New("missing inventory header")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Store) BackupSchema() (int, error) { return s.schemaVersion() }

func (s *Store) Snapshot(ctx context.Context, path string) error {
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return err
	}
	copy, err := Open(path, true)
	if err != nil {
		return err
	}
	defer copy.Close()
	var result string
	if err = copy.db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New("inventory snapshot failed quick_check")
	}
	_, err = copy.Server()
	return err
}

// Retired sites keep storage and deployment history under their original ID.
// Recover the display name without looking up a possibly reused domain.
func (s *Store) Retired() ([]site.Site, error) {
	v, err := s.schemaVersion()
	if err != nil || v < 9 {
		return nil, err
	}
	q := strings.Replace(selectSites(v), "s.domain", "a.domain", 1)
	rows, err := s.db.Query(q + " JOIN archived_sites a ON a.site_id=s.id ORDER BY s.id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []site.Site
	for rows.Next() {
		item, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range items {
		if err = s.loadActive(&items[i]); err != nil {
			return nil, err
		}
	}
	return items, nil
}

// Export only rows owned by this environment. Blobs remain opaque, including
// the encrypted values and migration fingerprints. No host proof or key export.
// What refers to a running release, an open change or a pause stays here.
func (s *Store) BackupRecords(ctx context.Context, item site.Site) (map[string][]map[string]any, error) {
	v, err := s.schemaVersion()
	if err != nil {
		return nil, err
	}
	// Keep the legacy payload byte-compatible. For grouped inventories
	// the manifest hash of records.json tracks configuration, not slots.
	processes := "SELECT environment_id,role,generation,argv,grace_seconds,enabled FROM processes WHERE environment_id=? ORDER BY role"
	if v >= workerGroupVersion {
		processes = "SELECT " + definitionColumns + " FROM (" + processDefinitions + ") WHERE environment_id=? ORDER BY role,group_name"
	}
	out := make(map[string][]map[string]any)
	for _, t := range []struct {
		version     int
		name, query string
	}{
		{1, "secrets", "SELECT * FROM secrets WHERE site=? ORDER BY name"},
		{3, "releases", "SELECT DISTINCT r.* FROM releases r JOIN candidates c ON c.release_id=r.id WHERE c.site_id=? ORDER BY r.id"},
		{7, "settings", "SELECT * FROM settings WHERE site_id=? ORDER BY revision,name"},
		{DatabasesSchemaVersion, "visible_settings", "SELECT * FROM visible_settings WHERE site_id=? ORDER BY revision,name"},
		{RoutingSchemaVersion, "site_names", "SELECT * FROM site_names WHERE site_id=? ORDER BY name"},
		{RoutingSchemaVersion, "certificates", "SELECT * FROM certificates WHERE site_id=? ORDER BY id"},
		{RoutingSchemaVersion, "certificate_names", "SELECT * FROM certificate_names WHERE site_id=? ORDER BY name"},
		{RoutingSchemaVersion, "routing_versions", "SELECT * FROM routing_versions WHERE site_id=? ORDER BY number"},
		{RoutingSchemaVersion, "site_routing", "SELECT * FROM site_routing WHERE site_id=?"},
		{RoutingSchemaVersion, "command_sets", "SELECT * FROM command_sets WHERE site_id=? ORDER BY number"},
		{RoutingSchemaVersion, "cron_jobs", "SELECT * FROM cron_jobs WHERE site_id=? ORDER BY name"},
		{FilesSchemaVersion, "file_sources", "SELECT * FROM file_sources WHERE site_id=?"},
		{FilesSchemaVersion, "release_files", "SELECT r.job_id,r.files,r.folders,r.commands,r.origin,r.revision,r.name FROM release_files r JOIN candidates c ON c.job_id=r.job_id WHERE c.site_id=? ORDER BY r.job_id"},
		{FilesSchemaVersion, "site_folders", "SELECT * FROM site_folders WHERE site_id=? ORDER BY path,kept"},
		{FilesSchemaVersion, "file_command_sets", "SELECT * FROM file_command_sets WHERE site_id=? ORDER BY number"},
		{10, "origins", "SELECT * FROM origins WHERE site_id=? ORDER BY url"},
		{1, "migration_jobs", "SELECT j.*,r.id AS review_id,r.step AS review,r.finished_at AS reviewed_at FROM jobs j LEFT JOIN jobs r ON r.operation='site.migration.review' AND r.target=j.id WHERE j.target=? AND j.operation='site.migrate' ORDER BY j.rowid"},
		{15, "migrations", "SELECT m.*,j.step,j.started_at,j.finished_at FROM migrations m JOIN jobs j ON j.id=m.job_id WHERE environment_id=? ORDER BY job_id"},
		{FolderSchemaVersion, "migration_folders", "SELECT f.* FROM migration_folders f JOIN migrations m ON m.job_id=f.job_id WHERE m.environment_id=? ORDER BY f.job_id"},
		{FilesSchemaVersion, "migration_files", "SELECT f.* FROM migration_files f JOIN migrations m ON m.job_id=f.job_id WHERE m.environment_id=? ORDER BY f.job_id"},
		{processVersion, "processes", processes},
		{workerGroupVersion, "suspended_processes", "SELECT " + definitionColumns + " FROM suspended_processes WHERE environment_id=? ORDER BY role,group_name,generation"},
		{ServingSchemaVersion, "release_serving", "SELECT r.* FROM release_serving r JOIN candidates c ON c.job_id=r.job_id WHERE c.site_id=? ORDER BY r.job_id"},
		{ServingSchemaVersion, "site_limits", "SELECT * FROM site_limits WHERE site_id=?"},
		{CISchemaVersion, "release_php", "SELECT r.* FROM release_php r JOIN candidates c ON c.job_id=r.job_id WHERE c.site_id=? ORDER BY r.job_id"},
		{NodeFilesSchemaVersion, "release_start", "SELECT r.* FROM release_start r JOIN candidates c ON c.job_id=r.job_id WHERE c.site_id=? ORDER BY r.job_id"},
		{StaticFilesSchemaVersion, "release_static", "SELECT r.* FROM release_static r JOIN candidates c ON c.job_id=r.job_id WHERE c.site_id=? ORDER BY r.job_id"},
		{StaticFilesSchemaVersion, "removed_files", "SELECT * FROM removed_files WHERE site_id=? ORDER BY digest"},
		{TypesSchemaVersion, "package_groups", "SELECT * FROM package_groups WHERE site_id=?"},
		{AppsSchemaVersion, "wordpress", "SELECT * FROM wordpress WHERE site_id=?"},
		{AppsSchemaVersion, "release_wordpress", "SELECT r.* FROM release_wordpress r JOIN candidates c ON c.job_id=r.job_id WHERE c.site_id=? ORDER BY r.job_id"},
		{AppsSchemaVersion, "image_sites", "SELECT * FROM image_sites WHERE site_id=?"},
		// key and contents name folders of this server.
		{AppsSchemaVersion, "release_image", "SELECT r.job_id,r.folders FROM release_image r JOIN candidates c ON c.job_id=r.job_id WHERE c.site_id=? ORDER BY r.job_id"},
		{AppsSchemaVersion, "proxy_sites", "SELECT * FROM proxy_sites WHERE site_id=?"},
		{AppsSchemaVersion, "release_proxy", "SELECT r.* FROM release_proxy r JOIN candidates c ON c.job_id=r.job_id WHERE c.site_id=? ORDER BY r.job_id"},
		{ProtectionSchemaVersion, "visitor_names", "SELECT * FROM visitor_names WHERE site_id=? ORDER BY name"},
		// The user number, the switch and the last use belong to this server.
		{ProtectionSchemaVersion, "sftp_accounts", "SELECT site_id,name,label,public_key,home FROM sftp_accounts WHERE site_id=? ORDER BY name"},
		{19, "promotions", "SELECT p.* FROM promotions p JOIN candidates c ON c.job_id=p.candidate_id WHERE c.site_id=? ORDER BY p.rowid"},
		{18, "baseline", "SELECT b.* FROM clone_baselines b JOIN environments e ON e.baseline_id=b.job_id WHERE e.id=?"},
	} {
		if v < t.version {
			continue
		}
		rows, err := s.db.QueryContext(ctx, t.query, item.ID)
		if err != nil {
			return nil, err
		}
		cols, err := rows.Columns()
		if err != nil {
			rows.Close()
			return nil, err
		}
		for rows.Next() {
			vals := make([]any, len(cols))
			dest := make([]any, len(cols))
			for i := range vals {
				dest[i] = &vals[i]
			}
			if err = rows.Scan(dest...); err != nil {
				rows.Close()
				return nil, err
			}
			row := make(map[string]any, len(cols))
			for i, k := range cols {
				row[k] = vals[i]
			}
			out[t.name] = append(out[t.name], row)
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Scheduled jobs never follow a domain from a retired site to its replacement.
func (s *Store) ScheduledDomain(id string) (string, error) {
	var domain string
	if err := s.db.QueryRow("SELECT domain FROM sites WHERE id=? AND domain NOT LIKE '@%'", id).Scan(&domain); err != nil {
		return "", errors.New("scheduled environment missing or retired")
	}
	return site.Domain(domain)
}

// An unrelated open job cannot invalidate a scoped export. Whole-host
// restores require a snapshot without any unfinished inventory work.
func (s *Store) BackupReady(id string) error { return s.backupReady(id, "NULL") }

// backupReady leaves out the job that except finds.
func (s *Store) backupReady(id, except string, args ...any) error {
	if err := s.checkPurgeIdle(id); err != nil {
		return err
	}
	var busy bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM jobs WHERE finished_at IS NULL AND (?='' OR target=?) AND id IS NOT ("+except+"))", append([]any{id, id}, args...)...).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return errors.New("unfinished inventory work; inspect pending jobs")
	}
	return nil
}
