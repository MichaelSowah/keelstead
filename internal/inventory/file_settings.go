// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/keelstead/keelstead/internal/site"
)

// What the next version of a site from files gets: the commands that create
// files and the writable folders. A version keeps its own copy of both.

// TakesFiles reports a site whose next version comes from files. The version
// that is online decides, and before the first one whatever was saved for it.
func (s *Store) TakesFiles(item site.Site) (yes bool, err error) {
	if ready, err := s.FilesReady(); err != nil || !ready {
		return false, err
	}
	if rules, ok := item.FileRules(); !ok || rules.Public {
		return false, nil
	}
	if item.Active.ID != "" {
		return item.Active.FromFiles(), nil
	}
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM file_sources WHERE site_id=?1) OR EXISTS(SELECT 1 FROM prepared_files WHERE site_id=?1)
 OR EXISTS(SELECT 1 FROM site_folders WHERE site_id=?1) OR EXISTS(SELECT 1 FROM file_command_sets WHERE site_id=?1)
 OR EXISTS(SELECT 1 FROM release_files f JOIN candidates c ON c.job_id=f.job_id WHERE c.site_id=?1)`, item.ID).Scan(&yes)
	return
}

// CanSaveFiles refuses to save commands or folders of files, with the reason.
func (s *Store) CanSaveFiles(item site.Site) error {
	if err := checkTakesFiles(item); err != nil {
		return err
	}
	return s.FilesReadyFor(item)
}

// FilesReadyFor refuses a site that needs a newer inventory for its files.
func (s *Store) FilesReadyFor(item site.Site) error {
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	return filesNeed(v, item)
}

// filesNeed refuses files for a type that this inventory does not know them for.
func filesNeed(v int, item site.Site) error {
	rules, _ := item.FileRules()
	switch {
	case v < FilesSchemaVersion:
		return tooOld(v, site.FilesUpgrade)
	case item.Type == "python" && v < TypesSchemaVersion:
		return tooOld(v, site.PythonUpgrade)
	case item.Type == "go" && v < TypesSchemaVersion:
		return tooOld(v, site.GoUpgrade)
	case rules.Start && v < NodeFilesSchemaVersion:
		return tooOld(v, site.NodeUpgrade)
	case rules.Public && v < StaticFilesSchemaVersion:
		return tooOld(v, site.StaticUpgrade)
	}
	return nil
}

// checkTakesFiles refuses to save them for a site that never uses them. A new
// site can have them before its first files.
func checkTakesFiles(item site.Site) error {
	if rules, ok := item.FileRules(); !ok || rules.Public {
		return site.FilesType
	}
	if item.Active.ID != "" && !item.Active.FromFiles() {
		return site.FilesImage
	}
	return nil
}

// A set of commands that create files has the number and the job of the set that
// it was saved with. It has no row when there are none.
func saveFileCommands(tx *sql.Tx, item site.Site, job string, list []site.Command, number int64, approved bool) error {
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if list == nil {
		var err error
		if list, err = savedFileCommands(tx, v, item.ID, number-1); err != nil {
			return err
		}
	}
	if len(list) == 0 {
		return nil
	}
	if err := checkTakesFiles(item); err != nil {
		return err
	}
	if err := filesNeed(v, item); err != nil {
		return err
	}
	return change(tx, "INSERT INTO file_command_sets(site_id,number,job_id,commands,approved) VALUES(?,?,?,?,?)", item.ID, number, job, site.EncodeCommands(list), approved)
}

func savedFileCommands(tx *sql.Tx, version int, siteID string, number int64) (list []site.Command, err error) {
	if version < FilesSchemaVersion {
		return nil, nil
	}
	var raw string
	err = tx.QueryRow("SELECT commands FROM file_command_sets WHERE site_id=? AND number=?", siteID, number).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &list)
	}
	return
}

// loadFileCommands adds them to the set with the same number. Both are approved
// together, so one without its password stops the whole set.
func (s *Store) loadFileCommands(siteID string, c *SavedCommands) error {
	if ready, err := s.FilesReady(); err != nil || !ready {
		return err
	}
	var raw string
	var approved bool
	err := s.db.QueryRow("SELECT commands,approved FROM file_command_sets WHERE site_id=? AND number=?", siteID, c.Number).Scan(&raw, &approved)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	list, err := site.Tree{Commands: raw}.FileCommands()
	for _, v := range list {
		c.Files = append(c.Files, v.Command)
	}
	c.Approved = c.Approved && approved
	return err
}
