// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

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
	rows, err := s.db.Query(foldersOf+" ORDER BY path,kept", siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFolders(rows)
}

const (
	foldersOf    = "SELECT path,kept,listed,leave_out,made_at IS NOT NULL FROM site_folders WHERE site_id=?"
	keptWithData = foldersOf + " AND kept=1 AND made_at IS NOT NULL ORDER BY path"
)

// RetiredKept has the paths of the kept folders with data of every retired site.
func (s *Store) RetiredKept() (map[string][]string, error) {
	if ready, err := s.FilesReady(); err != nil || !ready {
		return nil, err
	}
	rows, err := s.db.Query("SELECT f.site_id,f.path FROM site_folders f JOIN archived_sites a ON a.site_id=f.site_id WHERE f.kept=1 AND f.made_at IS NOT NULL ORDER BY f.path")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	kept := map[string][]string{}
	for rows.Next() {
		var id, path string
		if err = rows.Scan(&id, &path); err != nil {
			return nil, err
		}
		kept[id] = append(kept[id], path)
	}
	return kept, rows.Err()
}

func scanFolders(rows *sql.Rows) (list []SiteFolder, err error) {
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
	if err := s.CanSaveFolders(item); err != nil {
		return err
	}
	var folders []site.Folder
	for _, f := range list {
		folders = append(folders, f.Folder)
		if err := site.ValidLeaveOut(f.LeaveOut); err != nil || !f.Kept && len(f.LeaveOut) > 0 {
			return site.FoldersInvalid
		}
	}
	if err := item.TakesFolders(folders); err != nil {
		return err
	}
	old, err := s.Folders(item.ID)
	if err != nil {
		return err
	}
	if err = FitsWaiting(item, old, list); err != nil {
		return err
	}
	return s.folderJob(item, SaveFoldersOp, func(tx *sql.Tx) error {
		if item.Type == "docker" {
			if err := manageImage(tx, item.ID, false); err != nil {
				return err
			}
		}
		return listFolders(tx, item.ID, append([]SiteFolder{}, list...))
	})
}

// CanSaveFolders is CanSaveFiles also for a Docker site, which has folders but
// never files.
func (s *Store) CanSaveFolders(item site.Site) error {
	if item.Type != "docker" {
		return s.CanSaveFiles(item)
	}
	if ready, err := s.AppsReady(); err != nil || ready {
		return err
	}
	return s.TooOld(site.ImageUpgrade)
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

// checkSavedFiles compares them in the transaction that records the version. As
// long as firstFolders applies, the version brings the list.
func checkSavedFiles(tx *sql.Tx, siteID string, t site.Tree) error {
	settled, err := foldersSettled(tx, siteID)
	if err != nil {
		return err
	}
	rows, err := tx.Query("SELECT path,kept,listed FROM site_folders WHERE site_id=?", siteID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var list []site.Folder
	for rows.Next() {
		var f site.Folder
		listed := false
		if err = rows.Scan(&f.Path, &f.Kept, &listed); err != nil {
			return err
		}
		if listed {
			list = append(list, f)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	if list, err = foldersOfMode(tx, siteID, t, list); err != nil {
		return err
	}
	if settled && site.EncodeFolders(list) != t.Folders {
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

// foldersSettled reports whether the list belongs to the site: a version was
// online, or somebody saved it. Until then a new version brings its own list.
func foldersSettled(q interface {
	QueryRow(string, ...any) *sql.Row
}, siteID string) (settled bool, err error) {
	err = q.QueryRow(`SELECT EXISTS(SELECT 1 FROM route_changes WHERE site_id=?1 AND committed=1)
 OR EXISTS(SELECT 1 FROM jobs WHERE target=?1 AND operation=?2)`, siteID, SaveFoldersOp).Scan(&settled)
	return
}

// firstFolders makes the folders of a version the settings of the site, until one
// is online or somebody saves the list. A first version that failed is often
// tried again with another list. A kept folder that already has data of the site
// keeps its row. Afterwards the version must only fit beside the list.
func firstFolders(tx *sql.Tx, siteID string, c site.Candidate, leaveOut map[string][]string) error {
	list, err := c.WritableFolders()
	if err != nil {
		return err
	}
	for path, leave := range leaveOut {
		if !slices.Contains(list, site.Folder{Path: path, Kept: true}) || site.ValidLeaveOut(leave) != nil {
			return site.FoldersInvalid
		}
	}
	settled, err := foldersSettled(tx, siteID)
	if err != nil {
		return err
	}
	if settled {
		_, err = missingFolders(tx, siteID, c.Served(), list)
		return err
	}
	if _, err = tx.Exec("UPDATE site_folders SET listed=0 WHERE site_id=?", siteID); err != nil {
		return err
	}
	for _, f := range list {
		// Without a choice an earlier one stays, such as that of production.
		var leave any
		if chosen, ok := leaveOut[f.Path]; ok {
			b, err := json.Marshal(append([]string{}, chosen...))
			if err != nil {
				return err
			}
			leave = string(b)
		}
		if err = change(tx, `INSERT INTO site_folders(site_id,path,kept,listed,leave_out) VALUES(?1,?2,?3,1,COALESCE(?4,'[]'))
 ON CONFLICT(site_id,path,kept) DO UPDATE SET listed=1,leave_out=COALESCE(?4,leave_out)`, siteID, f.Path, f.Kept, leave); err != nil {
			return err
		}
	}
	_, err = tx.Exec("DELETE FROM site_folders WHERE site_id=? AND listed=0 AND made_at IS NULL", siteID)
	return err
}

// FoldersSettled says that a next version has to take the saved list: one is
// online, or somebody saved it.
func (s *Store) FoldersSettled(siteID string) (bool, error) { return foldersSettled(s.db, siteID) }

// missingFolders returns those of a version that the site never had. A version
// from staging can bring some. A kept one must fit beside the list, or the next
// version would lose sight of its data. One that somebody took off the list has a
// row, so it does not come back.
func missingFolders(tx *sql.Tx, siteID, root string, folders []site.Folder) (missing []site.Folder, err error) {
	rows, err := tx.Query("SELECT path,kept,listed FROM site_folders WHERE site_id=?", siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var known, listed []site.Folder
	for rows.Next() {
		var f site.Folder
		var on bool
		if err = rows.Scan(&f.Path, &f.Kept, &on); err != nil {
			return nil, err
		}
		if known = append(known, f); on {
			listed = append(listed, f)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return placeFolders(known, listed, root, folders)
}

// FitsWaiting refuses a new list that has no place for a kept folder of a version
// that waits to go online. Otherwise only its switch would fail, after its
// commands have run. old is the list that is saved now.
func FitsWaiting(item site.Site, old, list []SiteFolder) error {
	c := item.Candidate
	if !c.Open() || !c.HasContents() {
		return nil
	}
	folders, err := c.WritableFolders()
	if err != nil {
		return err
	}
	var known, listed []site.Folder
	for _, f := range old {
		known = append(known, f.Folder)
	}
	for _, f := range list {
		known, listed = append(known, f.Folder), append(listed, f.Folder)
	}
	if _, err = placeFolders(known, listed, c.Served(), folders); errors.Is(err, site.FoldersConflict) {
		return site.FoldersWaiting
	}
	return err
}

func placeFolders(known, listed []site.Folder, root string, folders []site.Folder) (missing []site.Folder, err error) {
	// The kept ones first: they must have a place.
	for _, kept := range []bool{true, false} {
		for _, f := range folders {
			if f.Kept != kept || slices.Contains(known, f) {
				continue
			}
			if site.KnownFolders(append(slices.Clone(listed), f), root) == nil {
				missing, listed = append(missing, f), append(listed, f)
			} else if kept {
				return nil, site.FoldersConflict
			}
		}
	}
	return missing, nil
}

// addToList gives the next version the folders that this one brings.
func addToList(tx *sql.Tx, siteID, root string, folders ...site.Folder) error {
	missing, err := missingFolders(tx, siteID, root, folders)
	for _, f := range missing {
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

type folderRecord struct {
	Site     string `json:"site_id"`
	Path     string
	Kept     int
	Listed   int
	LeaveOut string  `json:"leave_out"`
	Made     *string `json:"made_at"`
}

// importFolders gives a restored site the list of its backup. A kept folder that
// has data is recorded at once, so that the first version does not fill it anew.
// The caller puts the data there before the inventory is published.
func (s *Store) importFolders(item, source site.Site, records []folderRecord) error {
	if len(records) == 0 {
		return nil
	}
	if ready, err := s.FilesReady(); err != nil || !ready {
		return errors.Join(err, s.TooOld(site.FilesUpgrade))
	}
	bad := errors.New("invalid writable folders in the backup")
	var listed []site.Folder
	for _, r := range records {
		var leave []string
		if r.Site != source.ID || json.Unmarshal([]byte(r.LeaveOut), &leave) != nil || site.ValidLeaveOut(leave) != nil ||
			site.KnownFolders([]site.Folder{{Path: r.Path, Kept: r.Kept == 1}}, "") != nil || r.Kept == 0 && (len(leave) > 0 || r.Made != nil) {
			return bad
		}
		if r.Listed == 1 {
			listed = append(listed, site.Folder{Path: r.Path, Kept: r.Kept == 1})
		}
	}
	// Not against the folder that visitors see: it can have changed since.
	if site.KnownFolders(listed, "") != nil {
		return bad
	}
	save := func(tx *sql.Tx) error {
		for _, r := range records {
			if err := change(tx, "INSERT INTO site_folders(site_id,path,kept,listed,leave_out,made_at) VALUES(?,?,?,?,?,CASE WHEN ? THEN CURRENT_TIMESTAMP END)",
				item.ID, r.Path, r.Kept, r.Listed, r.LeaveOut, r.Made != nil); err != nil {
				return err
			}
		}
		return nil
	}
	if source.Revision > 0 {
		// The list is settled, so the version that comes back does not replace it.
		return s.folderJob(item, SaveFoldersOp, save)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = save(tx); err != nil {
		return err
	}
	return tx.Commit()
}
