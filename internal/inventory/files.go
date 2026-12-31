// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// treeChoice refuses a version that mixes files and finished images on one site.
func treeChoice(item site.Site, c site.Candidate) error {
	switch {
	case c.Listed():
		return imageChoice(item, c)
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
	rules, ok := item.FileRules()
	if !ok || rules.Public || rules.Served && c.Folder == "" {
		return site.FilesType
	}
	if !sha.MatchString(c.Tree.Files) || !rules.From(c.Tree.Origin) || !rules.Served && c.Tree.PHP != "" || !rules.Start && c.Tree.Start != "" {
		return errors.New("invalid version from files")
	}
	if rules.Start {
		if c.Tree.Start == "" {
			return site.StartRequired
		}
		if _, err := c.Tree.StartWords(); err != nil {
			return err
		}
	}
	if _, err := c.Tree.FileCommands(); err != nil {
		return err
	}
	if _, err := c.PHP(); err != nil {
		return err
	}
	if err := item.CheckWordPress(c.Tree); err != nil {
		return err
	}
	_, err := c.WritableFolders()
	return err
}

// Save the files in the transaction that creates their candidate.
func saveTree(tx *sql.Tx, item site.Site, c site.Candidate, r site.Release) error {
	if c.Listed() {
		if err := treeChoice(item, c); err != nil {
			return err
		}
		return saveImage(tx, item, c, r)
	}
	if err := treeChoice(item, c); err != nil || !c.FromFiles() {
		return err
	}
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if err := filesNeed(v, item); err != nil {
		return err
	}
	if r.Saved {
		if err := checkSavedFiles(tx, item.ID, c.Tree); err != nil {
			return err
		}
	}
	if err := firstFolders(tx, item.ID, c, r.LeaveOut); err != nil {
		return err
	}
	if r.Groups != nil {
		if err := saveGroups(tx, v, item.ID, r.Groups); err != nil {
			return err
		}
	}
	if err := change(tx, "INSERT INTO release_files(job_id,files,folders,commands,origin,revision,name) VALUES(?,?,?,?,?,?,?)",
		c.ID, c.Tree.Files, c.Tree.Folders, c.Tree.Commands, c.Tree.Origin, c.Tree.Revision, c.Tree.Name); err != nil {
		return err
	}
	if err := wordpressRow(tx, v, c); err != nil {
		return err
	}
	if c.Tree.Start != "" {
		return change(tx, "INSERT INTO release_start(job_id,command) VALUES(?,?)", c.ID, c.Tree.Start)
	}
	if c.Tree.PHP == "" {
		return nil
	}
	if v < CISchemaVersion {
		return site.PHPUpgrade
	}
	return change(tx, "INSERT INTO release_php(job_id,settings) VALUES(?,?)", c.ID, c.Tree.PHP)
}

// loadTree looks for files of every version, whatever else is recorded about
// it. A row that the site cannot have is an error: without it the version would
// count as a finished image, and that has none of its code.
func (s *Store) loadTree(item site.Site, c *site.Candidate) error {
	v, err := s.schemaVersion()
	if err != nil || v < FilesSchemaVersion {
		return err
	}
	if item.Type == "docker" && v >= AppsSchemaVersion {
		if err = s.loadImage(item, c); err != nil {
			return err
		}
	}
	t := &c.Tree // Without a row it stays as it is.
	err = s.db.QueryRow("SELECT files,folders,commands,origin,revision,name,key,contents FROM release_files WHERE job_id=?", c.ID).
		Scan(&t.Files, &t.Folders, &t.Commands, &t.Origin, &t.Revision, &t.Name, &t.Key, &t.Contents)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil && v >= CISchemaVersion {
		err = s.db.QueryRow("SELECT COALESCE((SELECT settings FROM release_php WHERE job_id=?),'')", c.ID).Scan(&t.PHP)
	}
	if err == nil && v >= NodeFilesSchemaVersion {
		err = s.db.QueryRow("SELECT COALESCE((SELECT command FROM release_start WHERE job_id=?),'')", c.ID).Scan(&t.Start)
	}
	if err == nil && v >= AppsSchemaVersion {
		t.WordPress, err = s.wordpressOf(c.ID)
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
	table, args := "release_files", []any{key, contents, c.ID}
	query := "UPDATE %[1]s SET key=?,contents=? WHERE job_id=? AND contents='' AND EXISTS(SELECT 1 FROM jobs WHERE id=%[1]s.job_id AND step='creating')"
	if c.Listed() {
		table = "release_image"
	} else {
		query, args = query+" AND files=?", append(args, c.Tree.Files)
	}
	if err = change(tx, fmt.Sprintf(query, table), args...); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		*c = next
	}
	return err
}

// filesOp is the job of commands that create files when no start of a version
// has one for them. See BeginFiles.
const filesOp = "site.files"

// BeginFiles opens a job for commands that create files. A version that starts
// needs none, because its start is a job already. A command that comes before
// its version does, and so does the restore of a server.
func (s *Store) BeginFiles(item site.Site) (string, error) {
	id := uuid.NewString()
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if err = change(tx, "INSERT INTO jobs(id,operation,target,step) VALUES(?,?,?,'making')", id, filesOp, item.ID); err != nil {
		return "", err
	}
	if err = s.linkJob(tx, id); err != nil {
		return "", err
	}
	return id, s.commitOperation(tx, id)
}

func (s *Store) EndFiles(id string, ok bool) error {
	step := "failed"
	if ok {
		step = "complete"
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, "UPDATE jobs SET step=?,finished_at=CURRENT_TIMESTAMP WHERE id=? AND operation=? AND finished_at IS NULL", step, id, filesOp); err != nil {
		return err
	}
	return tx.Commit()
}

// AbandonFiles ends what a stopped program left open. Only the holder of the
// writer lock knows that nobody works on it.
func (s *Store) AbandonFiles(siteID string) error {
	_, err := s.db.Exec("UPDATE jobs SET step='failed',finished_at=CURRENT_TIMESTAMP WHERE target=? AND operation=? AND finished_at IS NULL", siteID, filesOp)
	return err
}

// HasOpenWork reports a job or a command of a site that has not ended.
func (s *Store) HasOpenWork(siteID string) (open bool, err error) {
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs WHERE target=?1 AND finished_at IS NULL)
 OR EXISTS(SELECT 1 FROM command_steps WHERE site_id=?1 AND state='started')`, siteID).Scan(&open)
	return
}

// fromFiles reports a site that ever had a version from files, or its folders.
const fromFiles = `SELECT EXISTS(SELECT 1 FROM site_folders WHERE site_id=?1)
 OR EXISTS(SELECT 1 FROM release_files f JOIN candidates c ON c.job_id=f.job_id WHERE c.site_id=?1)`

// finishedImage leaves out the versions from files among candidates.
const finishedImage = "job_id NOT IN (SELECT job_id FROM release_files)"

// HasSite reports a site with this ID, also a retired one.
func (s *Store) HasSite(id string) (has bool, err error) {
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM sites WHERE id=?)", id).Scan(&has)
	return
}

// RestoreStopped records a site that cannot start after a restore, because its
// version cannot be made ready.
// Visitors get the answer of a stopped site. The container in its record is one
// of the old server, as in every earlier version, and does not exist here.
func (s *Store) RestoreStopped(item site.Site) error {
	if !item.Recovery || !item.Active.HasContents() {
		return errors.New("expected a restored site with folders or files")
	}
	_, err := s.db.Exec("UPDATE site_policies SET stopped=1 WHERE site_id=?", item.ID)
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
	err = s.db.QueryRow(ownsFolders, siteID).Scan(&owned)
	return
}

const ownsFolders = `SELECT EXISTS(SELECT 1 FROM route_changes WHERE site_id=?1)
 OR EXISTS(SELECT 1 FROM command_steps WHERE site_id=?1 AND started_at IS NOT NULL)
 OR EXISTS(SELECT 1 FROM jobs WHERE target=?1 AND operation IN ('site.run','site.migrate'))`

func keptFolder(tx *sql.Tx, siteID, path string) error {
	return change(tx, "UPDATE site_folders SET made_at=COALESCE(made_at,CURRENT_TIMESTAMP) WHERE site_id=? AND path=? AND kept=1", siteID, path)
}

// RecordKeptFolder says that a kept folder has data of the site. Whoever copies
// or restores one must call it before the first version of the site starts, or
// that version replaces the data.
func (s *Store) RecordKeptFolder(siteID, path string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	f := site.Folder{Path: path, Kept: true}
	if err = addToList(tx, siteID, "", f); err != nil {
		return err
	}
	if err = keptFolder(tx, siteID, path); err != nil {
		return err
	}
	return tx.Commit()
}

// OwnFolders says so for every kept folder of the version in Candidate, before a
// command of it starts.
func (s *Store) OwnFolders(item site.Site) error {
	if !item.Candidate.HasContents() {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = ownFolders(tx, item.ID, item.Candidate); err != nil {
		return err
	}
	return tx.Commit()
}

// ownFolders does so for a version that is about to go online.
func ownFolders(tx *sql.Tx, siteID string, c site.Candidate) error {
	if !c.HasContents() {
		return nil
	}
	list, err := c.WritableFolders()
	if err != nil {
		return err
	}
	if err = addToList(tx, siteID, c.Served(), list...); err != nil {
		return err
	}
	for _, f := range list {
		if f.Kept {
			if err = keptFolder(tx, siteID, f.Path); err != nil {
				return err
			}
		}
	}
	return nil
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
