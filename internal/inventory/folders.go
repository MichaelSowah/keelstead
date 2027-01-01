// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
)

const FolderSchemaVersion = 28

// A missing row keeps the behavior of releases recorded before schema 28.
// Never backfill one: the image or bundle alone decides for those releases.
const folderSchema = `
CREATE TABLE release_folders(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 folder TEXT NOT NULL CHECK(length(folder)<=200),
 files TEXT NOT NULL CHECK(files='' OR length(files)=64),
 CHECK(folder<>'' OR files<>'')
) STRICT;
CREATE TABLE migration_folders(
 job_id TEXT PRIMARY KEY REFERENCES migrations(job_id),
 folder TEXT NOT NULL CHECK(length(folder) BETWEEN 1 AND 200)
) STRICT;
PRAGMA user_version=28;`

// UpgradeFolderSchema runs under the same admission as schema 27.
func (s *Store) UpgradeFolderSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, FolderSchemaVersion, archive, nil)
}

// FoldersReady reports whether this inventory can save a folder.
func (s *Store) FoldersReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= FolderSchemaVersion, err
}

// CheckFolder refuses a choice this inventory cannot save, before any
// image, file or service is touched.
func (s *Store) CheckFolder(item site.Site, c site.Candidate) error {
	if err := treeChoice(item, c); err != nil {
		return err
	}
	if ready, err := s.AppsReady(); err != nil {
		return err
	} else if c.Listed() && !ready {
		return s.TooOld(site.ImageUpgrade)
	}
	if err := staticChoice(item, c); err != nil {
		return err
	}
	if err := folderChoice(item, c); err != nil || c.Folder == "" && c.Files == "" && !c.FromFiles() && !c.Static.Chosen() {
		return err
	}
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	if c.Static.Chosen() && v < StaticFilesSchemaVersion {
		return tooOld(v, site.StaticUpgrade)
	}
	if v < FolderSchemaVersion {
		return site.FolderUpgrade
	}
	if c.FromFiles() {
		if err = filesNeed(v, item); err != nil {
			return err
		}
	}
	if item.Type == "php" && c.Folder != "" || c.FromFiles() {
		vars, err := s.Settings(item, item.Config, nil)
		if err != nil {
			return err
		}
		for name := range vars {
			if item.Reserves(c, name) {
				return site.SettingTaken(name)
			}
		}
	}
	return nil
}

// UsesFolder reports whether a kept release or the open candidate has a
// saved folder. An image alone then no longer says where a command starts.
func (s *Store) UsesFolder(item site.Site) (found bool, err error) {
	if item.Candidate.Open() && item.Candidate.Folder != "" || item.Active.Folder != "" {
		return true, nil
	}
	v, err := s.schemaVersion()
	if err != nil || v < FolderSchemaVersion {
		return false, err
	}
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM release_folders f JOIN candidates c ON c.job_id=f.job_id
 JOIN route_changes r ON r.candidate_id=c.job_id AND r.committed=1 WHERE c.site_id=? AND f.folder<>'')`, item.ID).Scan(&found)
	return
}

// Migrations record where they started. PHP commands never leave the
// application directory, so their document root is not part of the record.
func saveMigrationFolder(tx *sql.Tx, item site.Site, job, folder string) error {
	if folder == "" {
		return nil
	}
	if err := commandFolder(item, folder); err != nil {
		return err
	}
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v < FolderSchemaVersion {
		return site.FolderUpgrade
	}
	return change(tx, "INSERT INTO migration_folders(job_id,folder) VALUES(?,?)", job, folder)
}

func commandFolder(item site.Site, folder string) error {
	if folder == "" {
		return nil
	}
	if item.CommandFolder(site.Candidate{Folder: folder}) == "" {
		return errors.New("commands of this site type always start in the application directory")
	}
	return site.ValidFolder(folder)
}

func folderChoice(item site.Site, c site.Candidate) error {
	if c.Files != "" && (item.Type != "proxy" || !sha.MatchString(c.Files)) {
		return errors.New("only a reverse proxy accepts separate files")
	}
	if c.Folder == "" {
		return nil
	}
	if item.Type == "proxy" && c.Files == "" {
		return site.FolderFiles
	}
	return site.ValidFolder(c.Folder)
}

// Save the choice in the transaction that creates its candidate.
func saveFolder(tx *sql.Tx, item site.Site, id string, c site.Candidate) error {
	if err := folderChoice(item, c); err != nil || c.Folder == "" && c.Files == "" {
		return err
	}
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v < FolderSchemaVersion {
		return site.FolderUpgrade
	}
	return change(tx, "INSERT INTO release_folders(job_id,folder,files) VALUES(?,?,?)", id, c.Folder, c.Files)
}

func (s *Store) loadFolder(item site.Site, c *site.Candidate) error {
	v, err := s.schemaVersion()
	if err != nil || v < FolderSchemaVersion {
		return err
	}
	err = s.db.QueryRow("SELECT folder,files FROM release_folders WHERE job_id=?", c.ID).Scan(&c.Folder, &c.Files)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && folderChoice(item, *c) != nil {
		return errors.New("invalid release folder record")
	}
	return s.loadTree(item, c)
}

// Waiting explains why another release cannot be prepared yet.
func Waiting(item site.Site) error {
	c := item.Candidate
	return fmt.Errorf("private candidate %s with %s is waiting; discard or activate it first", c.ID, item.FolderName(c.Folder))
}

// purgeVersion returns the live version once permanent removal is recorded.
func purgeVersion(ctx context.Context, q inspect.Reader) (int, error) {
	var v int
	if err := q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return 0, err
	}
	if v < PurgeSchemaVersion {
		return 0, errors.New("requires keelstead inventory upgrade --to=27")
	}
	return v, nil
}
