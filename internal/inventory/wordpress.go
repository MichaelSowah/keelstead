// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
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
