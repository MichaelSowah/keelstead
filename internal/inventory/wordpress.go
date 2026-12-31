// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// The finished jobs of WordPress.
const (
	WordPressUpdatesOp = "site.wordpress-updates"
	// WordPressDatabaseFailed is the result of an update whose version did not get
	// its tables ready.
	WordPressDatabaseFailed = "wordpress_database_failed"
)

func loadWordPress(q interface{ QueryRow(string, ...any) *sql.Row }, s *site.Site) error {
	w := &s.WordPress
	err := q.QueryRow("SELECT mode,network,updates,administrator FROM wordpress WHERE site_id=?", s.ID).Scan(&w.Mode, &w.Network, &w.Updates, &w.Administrator)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil && (s.Type != "php" || w.Validate() != nil) {
		err = errors.New("invalid record of WordPress")
	}
	return err
}

// saveWordPress is part of the registration of a site.
func saveWordPress(tx *sql.Tx, version int, id, kind string, w site.WordPress) error {
	if w.Mode == "" {
		return nil
	}
	if version < AppsSchemaVersion {
		return tooOld(version, site.AppsUpgrade)
	}
	if err := w.Validate(); err != nil {
		return err
	}
	if kind != "php" {
		return site.FilesType
	}
	return change(tx, "INSERT INTO wordpress(site_id,mode,network,updates,administrator) VALUES(?,?,?,?,?)", id, w.Mode, w.Network, w.Updates, w.Administrator)
}

// wordpressRow writes what a version has of WordPress.
func wordpressRow(tx *sql.Tx, version int, c site.Candidate) error {
	if c.Tree.WordPress == "" {
		return nil
	}
	if version < AppsSchemaVersion {
		return tooOld(version, site.AppsUpgrade)
	}
	info, err := wordpress.ReadContents(c.Tree.WordPress)
	if err != nil {
		return err
	}
	parts, err := json.Marshal(info.Parts)
	if err != nil {
		return err
	}
	return change(tx, "INSERT INTO release_wordpress(job_id,version,mode,parts) VALUES(?,?,?,?)", c.ID, info.Version, info.Mode, string(parts))
}

func (s *Store) wordpressOf(id string) (string, error) {
	var c wordpress.Contents
	var parts string
	err := s.db.QueryRow("SELECT version,mode,parts FROM release_wordpress WHERE job_id=?", id).Scan(&c.Version, &c.Mode, &parts)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(parts), &c.Parts)
	}
	if err != nil {
		return "", err
	}
	return c.Encode(), nil
}

// ImportWordPress keeps what the site had where its backup was made. It comes
// before the databases, because their logins depend on it.
func (s *Store) ImportWordPress(item site.Site, w site.WordPress) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var v int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v >= AppsSchemaVersion {
		if _, err = tx.Exec("DELETE FROM wordpress WHERE site_id=?", item.ID); err != nil {
			return err
		}
	}
	if err = saveWordPress(tx, v, item.ID, item.Type, w); err != nil {
		return err
	}
	return tx.Commit()
}

// foldersOfMode is the saved list of folders as a version with the other mode of
// WordPress needs it. followWordPress saves the same when that version goes online.
func foldersOfMode(tx *sql.Tx, siteID string, t site.Tree, list []site.Folder) ([]site.Folder, error) {
	if t.WordPress == "" {
		return list, nil
	}
	c, err := wordpress.ReadContents(t.WordPress)
	if err != nil || c.Mode == wordpress.Project {
		return list, err
	}
	var mode string
	if err = tx.QueryRow("SELECT mode FROM wordpress WHERE site_id=?", siteID).Scan(&mode); err != nil || mode == c.Mode || mode == wordpress.Project {
		return list, err
	}
	kept, made := wordpress.Folders(wordpress.Standard)
	list = slices.DeleteFunc(slices.Clone(list), func(f site.Folder) bool {
		return f.Kept && slices.Contains(kept, f.Path) || !f.Kept && slices.Contains(made, f.Path)
	})
	kept, made = wordpress.Folders(c.Mode)
	for _, name := range kept {
		list = append(list, site.Folder{Path: name, Kept: true})
	}
	for _, name := range made {
		list = append(list, site.Folder{Path: name})
	}
	return list, nil
}

// followWordPress makes the mode of a version that went online the one of its site.
// The next version then gets the folders of that mode. Plugins and themes that the
// site had in its own folders stay there until somebody deletes them.
func followWordPress(tx *sql.Tx, siteID, candidate string) error {
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version < AppsSchemaVersion {
		return err
	}
	var mode string
	err := tx.QueryRow("SELECT r.mode FROM release_wordpress r JOIN wordpress w ON w.site_id=? WHERE r.job_id=? AND r.mode<>w.mode AND w.mode<>'project' AND r.mode<>'project'", siteID, candidate).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	if err = change(tx, "UPDATE wordpress SET mode=? WHERE site_id=?", mode, siteID); err != nil {
		return err
	}
	list := func(names []string, kept, listed bool) error {
		for _, name := range names {
			if listed {
				err = change(tx, `INSERT INTO site_folders(site_id,path,kept,listed) VALUES(?,?,?,1) ON CONFLICT(site_id,path,kept) DO UPDATE SET listed=1`, siteID, name, kept)
			} else {
				_, err = tx.Exec("UPDATE site_folders SET listed=0 WHERE site_id=? AND path=? AND kept=?", siteID, name, kept)
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	kept, made := wordpress.Folders(wordpress.Standard)
	if err = errors.Join(list(kept, true, false), list(made, false, false)); err != nil {
		return err
	}
	kept, made = wordpress.Folders(mode)
	if err = errors.Join(list(kept, true, true), list(made, false, true)); err != nil {
		return err
	}
	_, err = tx.Exec("DELETE FROM site_folders WHERE site_id=? AND listed=0 AND made_at IS NULL", siteID)
	return err
}

// SaveWordPressUpdates turns the security releases of WordPress on or off.
func (s *Store) SaveWordPressUpdates(item site.Site, on bool) error {
	return s.folderJob(item, WordPressUpdatesOp, func(tx *sql.Tx) error {
		return change(tx, "UPDATE wordpress SET updates=? WHERE site_id=? AND mode<>'project'", on, item.ID)
	})
}
