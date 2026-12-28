// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// SaveFoldersOp and DeleteFolderOp are the finished jobs of the two changes.
const (
	SaveFoldersOp  = "site.folders"
	DeleteFolderOp = "site.folder-delete"
)

// SiteFolder is a writable folder in the settings of a site. The next version
// gets those that are Listed. Made says that a kept one has data of the site,
// also after it left the list.
type SiteFolder struct {
	site.Folder
	LeaveOut     []string
	Listed, Made bool
}

// Folders returns the settings of a site, sorted by their path. There is none
// before the first version from files or the first save.
func (s *Store) Folders(siteID string) (list []SiteFolder, err error) {
	if ready, err := s.FilesReady(); err != nil || !ready {
		return nil, err
	}
	rows, err := s.db.Query("SELECT path,kept,listed,leave_out,made_at IS NOT NULL FROM site_folders WHERE site_id=? ORDER BY path,kept", siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f SiteFolder
		var leave string
		if err = rows.Scan(&f.Path, &f.Kept, &f.Listed, &leave, &f.Made); err == nil {
			err = json.Unmarshal([]byte(leave), &f.LeaveOut)
		}
		if err != nil {
			return nil, err
		}
		list = append(list, f)
	}
	return list, rows.Err()
}

// ListedFolders are those of the next version.
func ListedFolders(list []SiteFolder) (out []site.Folder) {
	for _, f := range list {
		if f.Listed {
			out = append(out, f.Folder)
		}
	}
	return
}

// SaveFolders replaces the list for the next version. Nothing on the disk
// changes, so a kept folder that leaves the list keeps its row and its data. The
// caller has compared the old list with the one that was reviewed.
func (s *Store) SaveFolders(item site.Site, list []SiteFolder) error {
	if err := s.CanSaveFiles(item); err != nil {
		return err
	}
	var folders []site.Folder
	for _, f := range list {
		folders = append(folders, f.Folder)
		if err := site.ValidLeaveOut(f.LeaveOut); err != nil || !f.Kept && len(f.LeaveOut) > 0 {
			return site.FoldersInvalid
		}
	}
	if err := site.ValidFolders(folders, item.Active.Folder); err != nil {
		return err
	}
	return s.folderJob(item, SaveFoldersOp, func(tx *sql.Tx) error { return listFolders(tx, item.ID, append([]SiteFolder{}, list...)) })
}

// listFolders does nothing for a nil list.
func listFolders(tx *sql.Tx, siteID string, list []SiteFolder) error {
	if list == nil {
		return nil
	}
	if _, err := tx.Exec("UPDATE site_folders SET listed=0 WHERE site_id=?", siteID); err != nil {
		return err
	}
	for _, f := range list {
		leave, err := json.Marshal(append([]string{}, f.LeaveOut...))
		if err != nil {
			return err
		}
		if err = change(tx, `INSERT INTO site_folders(site_id,path,kept,listed,leave_out) VALUES(?,?,?,1,?)
 ON CONFLICT(site_id,path,kept) DO UPDATE SET listed=1,leave_out=excluded.leave_out`, siteID, f.Path, f.Kept, string(leave)); err != nil {
			return err
		}
	}
	return nil
}

// ErrSavedFiles says that the folders or commands of a next version are not the
// ones that are saved for the site.
var ErrSavedFiles = errors.New("the writable folders or the file commands of this site changed; review the deployment again")

// checkSavedFiles compares them in the transaction that records the version.
// Without any saved folder the version brings the first list.
func checkSavedFiles(tx *sql.Tx, siteID string, t site.Tree) error {
	rows, err := tx.Query("SELECT path,kept,listed FROM site_folders WHERE site_id=?", siteID)
	if err != nil {
		return err
	}
	defer rows.Close()
	any := false
	var list []site.Folder
	for rows.Next() {
		var f site.Folder
		listed := false
		if err = rows.Scan(&f.Path, &f.Kept, &listed); err != nil {
			return err
		}
		if any = true; listed {
			list = append(list, f)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if any && site.EncodeFolders(list) != t.Folders {
		return ErrSavedFiles
	}
	commands, approved := "", true
	err = tx.QueryRow(`SELECT COALESCE(f.commands,''),s.approved AND COALESCE(f.approved,1) FROM command_sets s
 LEFT JOIN file_command_sets f ON f.site_id=s.site_id AND f.number=s.number WHERE s.site_id=? ORDER BY s.number DESC LIMIT 1`, siteID).Scan(&commands, &approved)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if commands != t.Commands || commands != "" && !approved {
		return ErrSavedFiles
	}
	return nil
}

// ForgetFolder ends the record of a kept folder that is not on the list, when
// its data goes away for good.
func (s *Store) ForgetFolder(item site.Site, path string) error {
	return s.folderJob(item, DeleteFolderOp, func(tx *sql.Tx) error {
		return change(tx, "UPDATE site_folders SET made_at=NULL WHERE site_id=? AND path=? AND kept=1 AND listed=0 AND made_at IS NOT NULL", item.ID, path)
	})
}

func (s *Store) folderJob(item site.Site, op string, save func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	job := uuid.NewString()
	if err = change(tx, "INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,?,?,'complete',CURRENT_TIMESTAMP)", job, op, item.ID); err != nil {
		return err
	}
	if err = s.linkJob(tx, job); err != nil {
		return err
	}
	if err = save(tx); err != nil {
		return err
	}
	return s.commitOperation(tx, job)
}

// firstFolders makes the folders of the first version the settings of the site.
// Afterwards only a save changes the list. A row that left it stays, so that an
// empty list is not taken for one that was never there.
func firstFolders(tx *sql.Tx, siteID string, c site.Candidate) error {
	var any bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM site_folders WHERE site_id=?)", siteID).Scan(&any); err != nil || any {
		return err
	}
	list, err := c.WritableFolders()
	for _, f := range list {
		if err == nil {
			err = change(tx, "INSERT INTO site_folders(site_id,path,kept,listed) VALUES(?,?,?,1)", siteID, f.Path, f.Kept)
		}
	}
	return err
}

// copyFolders gives a new staging copy the list of production, without its data.
func copyFolders(tx *sql.Tx, version int, source, target string) error {
	if version < FilesSchemaVersion {
		return nil
	}
	_, err := tx.Exec("INSERT INTO site_folders(site_id,path,kept,listed,leave_out) SELECT ?,path,kept,listed,leave_out FROM site_folders WHERE site_id=? AND listed=1", target, source)
	return err
}
