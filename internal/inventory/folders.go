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

// newestVersion is the last schema this build can read or write.
const newestVersion = FolderSchemaVersion

var ErrFolderSchema = errors.New("choosing a folder requires inventory schema 28; run keelstead inventory upgrade --to=28 first")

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

// CheckFolder refuses a choice this inventory cannot save, before any
// image, file or service is touched.
func (s *Store) CheckFolder(item site.Site, c site.Candidate) error {
	if err := folderChoice(item, c); err != nil || c.Folder == "" && c.Files == "" {
		return err
	}
	v, err := s.schemaVersion()
	if err == nil && v < FolderSchemaVersion {
		return ErrFolderSchema
	}
	return err
}

func folderChoice(item site.Site, c site.Candidate) error {
	if c.Files != "" && (item.Type != "proxy" || !sha.MatchString(c.Files)) {
		return errors.New("only a reverse proxy accepts separate files")
	}
	if c.Folder == "" {
		return nil
	}
	if item.Type == "proxy" && c.Files == "" {
		return errors.New("a reverse proxy needs uploaded files before choosing a folder")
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
		return ErrFolderSchema
	}
	return change(tx, "INSERT INTO release_folders(job_id,folder,files) VALUES(?,?,?)", id, c.Folder, c.Files)
}

func (s *Store) loadFolder(item site.Site, c *site.Candidate) error {
	v, err := s.schemaVersion()
	if err != nil || v < FolderSchemaVersion {
		return err
	}
	err = s.db.QueryRow("SELECT folder,files FROM release_folders WHERE job_id=?", c.ID).Scan(&c.Folder, &c.Files)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil && folderChoice(item, *c) != nil {
		return errors.New("invalid release folder record")
	}
	return err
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
