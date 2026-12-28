// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/keelstead/keelstead/internal/site"
)

// treeChoice refuses a version that mixes files and finished images on one site.
func treeChoice(item site.Site, c site.Candidate) error {
	switch {
	case !c.FromFiles() && c.Tree != (site.Tree{}):
		return errors.New("invalid version from files")
	case !c.FromFiles() && item.Active.FromFiles():
		return site.FilesOnly // Its image alone has no code.
	case !c.FromFiles():
		return nil
	case item.Active.ID != "" && !item.Active.FromFiles():
		return site.FilesImage
	}
	return validTree(item, c)
}

func validTree(item site.Site, c site.Candidate) error {
	if item.Type != "php" || c.Folder == "" {
		return site.FilesType
	}
	if !sha.MatchString(c.Tree.Files) || !slices.Contains([]string{"zip", "github", "ci"}, c.Tree.Origin) ||
		c.Tree.Commands != "" && !json.Valid([]byte(c.Tree.Commands)) {
		return errors.New("invalid version from files")
	}
	_, err := c.WritableFolders()
	return err
}

// Save the files in the transaction that creates their candidate.
func saveTree(tx *sql.Tx, item site.Site, c site.Candidate) error {
	if err := treeChoice(item, c); err != nil || !c.FromFiles() {
		return err
	}
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v < FilesSchemaVersion {
		return site.FilesUpgrade
	}
	return change(tx, "INSERT INTO release_files(job_id,files,folders,commands,origin,revision) VALUES(?,?,?,?,?,?)",
		c.ID, c.Tree.Files, c.Tree.Folders, c.Tree.Commands, c.Tree.Origin, c.Tree.Revision)
}

// loadTree looks for files of every version, whatever else is recorded about
// it. A row that the site cannot have is an error: without it the version would
// count as a finished image, and that has none of its code.
func (s *Store) loadTree(item site.Site, c *site.Candidate) error {
	v, err := s.schemaVersion()
	if err != nil || v < FilesSchemaVersion {
		return err
	}
	t := &c.Tree
	err = s.db.QueryRow("SELECT files,folders,commands,origin,revision,key,contents FROM release_files WHERE job_id=?", c.ID).
		Scan(&t.Files, &t.Folders, &t.Commands, &t.Origin, &t.Revision, &t.Key, &t.Contents)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil && validTree(item, *c) != nil {
		return errors.New("invalid record of a version from files")
	}
	return err
}

// SaveContents records what the containers of a version get, before the first
// one is made. It is never changed afterwards on this server.
func (s *Store) SaveContents(c *site.Candidate, key, contents string) error {
	next := *c
	next.Tree.Key, next.Tree.Contents = key, contents
	if _, err := next.SavedContents(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, `UPDATE release_files SET key=?,contents=? WHERE job_id=? AND files=? AND contents=''
 AND EXISTS(SELECT 1 FROM jobs WHERE id=release_files.job_id AND step='creating')`, key, contents, c.ID, c.Tree.Files); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		*c = next
	}
	return err
}

// KeptFolder reports whether a kept folder has data of the site. Then it must
// be there.
func (s *Store) KeptFolder(siteID, path string) (made bool, err error) {
	err = s.db.QueryRow("SELECT made_at IS NOT NULL FROM site_folders WHERE site_id=? AND path=? AND kept=1", siteID, path).Scan(&made)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

// OwnsFolders reports whether the kept folders of a site can hold data that
// somebody wants. Until then each version that starts fills them anew, so that
// one that failed leaves nothing behind. The first switch ends that, also one
// that fails, because visitors may have come. So does the first command: it can
// write a file, such as a key, and is not repeated for the next version.
func (s *Store) OwnsFolders(siteID string) (owned bool, err error) {
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM route_changes WHERE site_id=?1)
 OR EXISTS(SELECT 1 FROM command_steps WHERE site_id=?1 AND started_at IS NOT NULL)
 OR EXISTS(SELECT 1 FROM jobs WHERE target=?1 AND operation IN ('site.run','site.migrate'))`, siteID).Scan(&owned)
	return
}

const keptFolder = `INSERT INTO site_folders(site_id,path,kept,listed,made_at) VALUES(?,?,1,1,CURRENT_TIMESTAMP)
 ON CONFLICT(site_id,path,kept) DO UPDATE SET made_at=COALESCE(made_at,CURRENT_TIMESTAMP)`

// RecordKeptFolder says that a kept folder has data of the site. Whoever copies
// or restores one must call it before the first version of the site starts, or
// that version replaces the data.
func (s *Store) RecordKeptFolder(siteID, path string) error {
	_, err := s.db.Exec(keptFolder, siteID, path)
	return err
}

// ownFolders does so for a version that is about to go online.
func ownFolders(tx *sql.Tx, siteID string, c site.Candidate) error {
	if !c.FromFiles() {
		return nil
	}
	list, err := c.WritableFolders()
	for _, f := range list {
		if err == nil && f.Kept {
			_, err = tx.Exec(keptFolder, siteID, f.Path)
		}
	}
	return err
}

// filesOf selects the digest of the files of a candidate, empty for a finished
// image. An image alone does not say which code a version runs.
func filesOf(version int, alias string) string {
	if version < FilesSchemaVersion {
		return "''"
	}
	return fmt.Sprintf("COALESCE((SELECT t.files FROM release_files t WHERE t.job_id=%s.job_id),'')", alias)
}

// Migrations record whose code ran, beside the image.
func saveMigrationFiles(tx *sql.Tx, job, files string) error {
	if files == "" {
		return nil
	}
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v < FilesSchemaVersion {
		return site.FilesUpgrade
	}
	return change(tx, "INSERT INTO migration_files(job_id,files) VALUES(?,?)", job, files)
}

func migrationFiles(tx *sql.Tx, id string) (files string, err error) {
	var v int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v < FilesSchemaVersion {
		return "", err
	}
	err = tx.QueryRow("SELECT files FROM migration_files WHERE job_id=?", id).Scan(&files)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}
