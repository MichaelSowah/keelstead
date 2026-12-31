// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/keelstead/keelstead/internal/site"
)

// OverlapOp is the finished job of a new answer to whether two versions may run
// at once.
const OverlapOp = "site.overlap"

// imageChoice checks a version of a finished image with a saved list of folders.
// It has nothing of a version from files but its start command.
func imageChoice(item site.Site, c site.Candidate) error {
	rest := c.Tree
	rest.Folders, rest.Start, rest.Key, rest.Contents = "", "", "", ""
	if item.Type != "docker" || rest != (site.Tree{}) {
		return errors.New("invalid folders of a finished image")
	}
	if c.Tree.Start != "" {
		if _, err := c.Tree.StartWords(); err != nil {
			return err
		}
	}
	_, err := c.WritableFolders()
	return err
}

// saveImage records it in the transaction that creates the version.
func saveImage(tx *sql.Tx, item site.Site, c site.Candidate, r site.Release) error {
	if err := needsApps(tx); err != nil {
		return err
	}
	if err := manageImage(tx, item.ID, false); err != nil {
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
	list, err := c.WritableFolders()
	if err != nil {
		return err
	}
	paths := []string{}
	for _, f := range list {
		paths = append(paths, f.Path)
	}
	folders, err := json.Marshal(paths)
	if err != nil {
		return err
	}
	if err = change(tx, "INSERT INTO release_image(job_id,folders) VALUES(?,?)", c.ID, string(folders)); err != nil || c.Tree.Start == "" {
		return err
	}
	return change(tx, "INSERT INTO release_start(job_id,command) VALUES(?,?)", c.ID, c.Tree.Start)
}

func needsApps(tx *sql.Tx) error {
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v < AppsSchemaVersion {
		return tooOld(v, site.ImageUpgrade)
	}
	return nil
}

// manageImage gives a Docker site its own choices. One from before keeps the
// names that it always had for its database.
func manageImage(tx *sql.Tx, siteID string, clients bool) error {
	_, err := tx.Exec("INSERT INTO image_sites(site_id,overlap,clients) VALUES(?,0,?) ON CONFLICT DO NOTHING", siteID, clients)
	return err
}

// loadImage reads what saveImage wrote.
func (s *Store) loadImage(item site.Site, c *site.Candidate) error {
	t, folders := &c.Tree, ""
	err := s.db.QueryRow(`SELECT folders,key,contents,COALESCE((SELECT command FROM release_start t WHERE t.job_id=r.job_id),'')
 FROM release_image r WHERE job_id=?`, c.ID).Scan(&folders, &t.Key, &t.Contents, &t.Start)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	var paths []string
	if err == nil {
		err = json.Unmarshal([]byte(folders), &paths)
	}
	if err != nil {
		return err
	}
	list := []site.Folder{}
	for _, path := range paths {
		list = append(list, site.Folder{Path: path, Kept: true})
	}
	t.Folders = site.EncodeFolders(list)
	if imageChoice(item, *c) != nil {
		return errors.New("invalid record of a Docker version")
	}
	return nil
}

// NextRelease gives a new version of a Docker site the folders that are saved
// for it and the start command of the version online. A release that brings its
// own, or repeats an earlier version, stays as it is. So does any site from
// before these choices.
func (s *Store) NextRelease(item site.Site, r site.Release) (site.Release, error) {
	if !item.Managed || r.Repeats() || r.Tree != (site.Tree{}) {
		return r, nil
	}
	list, err := s.Folders(item.ID)
	if err != nil {
		return r, err
	}
	r.Tree = site.Tree{Folders: site.EncodeFolders(ListedFolders(list)), Start: item.Active.Tree.Start}
	r.Saved = true
	return r, nil
}

// SaveOverlap saves whether the old version may run until the new one is online.
func (s *Store) SaveOverlap(item site.Site, overlap bool) error {
	return s.folderJob(item, OverlapOp, func(tx *sql.Tx) error {
		if err := needsApps(tx); err != nil {
			return err
		}
		return change(tx, "UPDATE image_sites SET overlap=?1 WHERE site_id=?2 AND overlap<>?1", overlap, item.ID)
	})
}

// BeginStart repeats the running version of a Docker site with another start
// command, as site.EncodeStart writes it. An empty one is that of the image.
func (s *Store) BeginStart(item site.Site, start string) (site.Candidate, error) {
	if item.Revision == 0 || item.Stopped {
		return site.Candidate{}, errors.New("expected a running site")
	}
	r, err := s.StartRelease(item, start)
	if err != nil {
		return site.Candidate{}, err
	}
	return s.beginCandidate(item, r, item.Revision, "", "", RuntimeOp, nil)
}

// StartRelease is what BeginStart records. A version from before these choices
// gets the folders that are saved for the next one.
func (s *Store) StartRelease(item site.Site, start string) (site.Release, error) {
	r := item.Active.Release()
	if !item.Active.Listed() {
		list, err := s.Folders(item.ID)
		if err != nil {
			return r, err
		}
		r.Tree.Folders = site.EncodeFolders(ListedFolders(list))
	}
	r.Tree.Start = start
	return r, nil
}
