// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// SaveSourceOp is the job of a changed source.
const SaveSourceOp = "site.source"

// ErrSourceChanged means that somebody else saved another source meanwhile.
var ErrSourceChanged = errors.New("the source of this site changed; review it again")

// FileSources lists the sources by site. A site without a row has the zero one.
func (s *Store) FileSources(ctx context.Context) (map[string]site.Source, error) {
	if ready, err := s.FilesReady(); err != nil || !ready {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT site_id,repository,branch,folder FROM file_sources")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]site.Source{}
	for rows.Next() {
		var id string
		var v site.Source
		if err = rows.Scan(&id, &v.Repository, &v.Branch, &v.Folder); err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

func (s *Store) FileSource(id string) (site.Source, error) {
	all, err := s.FileSources(context.Background())
	return all[id], err
}

// SaveSource changes where the next files come from, and nothing that is
// online. The caller has checked the password.
func (s *Store) SaveSource(item site.Site, next, expected site.Source) error {
	if ready, err := s.FilesReady(); err != nil {
		return err
	} else if !ready {
		return s.TooOld(site.FilesUpgrade)
	}
	if err := takesFiles(item); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var now site.Source
	err = tx.QueryRow("SELECT repository,branch,folder FROM file_sources WHERE site_id=?", item.ID).Scan(&now.Repository, &now.Branch, &now.Folder)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if now != expected {
		return ErrSourceChanged
	}
	job := uuid.NewString()
	if err = change(tx, "INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,?,?,'complete',CURRENT_TIMESTAMP)", job, SaveSourceOp, item.ID); err != nil {
		return err
	}
	if err = s.linkJob(tx, job); err != nil {
		return err
	}
	if err = change(tx, `INSERT INTO file_sources(site_id,repository,branch,folder) VALUES(?,?,?,?)
 ON CONFLICT(site_id) DO UPDATE SET repository=excluded.repository,branch=excluded.branch,folder=excluded.folder`, item.ID, next.Repository, next.Branch, next.Folder); err != nil {
		return err
	}
	return s.commitOperation(tx, job)
}

// takesFiles refuses a site that can never run the files of a repository.
func takesFiles(item site.Site) error {
	rules, _ := item.FileRules()
	if !rules.From("github") {
		return site.FilesType
	}
	if rules.Public {
		return nil // Every version of a static site is files.
	}
	if item.Active.ID != "" && !item.Active.FromFiles() {
		return site.FilesImage
	}
	return nil
}

// Prepared are checked files that wait for a deployment.
type Prepared struct {
	ID, SiteID, Origin, Revision, Image string
	// Name is the ZIP, or the repository of the commit. Folder is the project
	// folder.
	Name, Folder  string
	Size          int64
	SHA256, Files string
	// Report is what the check found, as JSON.
	Report, Created string
	// Access are the package hosts that the check needed. Reading leaves it
	// empty: AccessSecrets has them.
	Access []string
}

// WasOnline reports whether this site already had a version online from this
// commit of this repository. What CI says about its files does not count.
func (s *Store) WasOnline(ctx context.Context, siteID, repository, commit string) (seen bool, err error) {
	const query = `SELECT 1 FROM %s f JOIN route_changes r ON r.candidate_id=f.job_id
 WHERE r.site_id=?1 AND r.committed=1 AND f.origin='github' AND f.revision=?2 AND f.name=?3 COLLATE NOCASE`
	seenIn := "EXISTS(" + fmt.Sprintf(query, "release_files") + ")"
	if ready, err := s.StaticFilesReady(); err != nil {
		return false, err
	} else if ready {
		seenIn += " OR EXISTS(" + fmt.Sprintf(query, "release_static") + ")"
	}
	err = s.db.QueryRowContext(ctx, "SELECT "+seenIn, siteID, commit, repository).Scan(&seen)
	return seen, err
}

// PreparedPerSite is how many of them a site keeps, and as many from CI. So a
// push never removes what somebody reviews in the dashboard, nor the reverse.
const PreparedPerSite = 2

// SavePrepared records them and removes the oldest above the limit.
func (s *Store) SavePrepared(item site.Site, p Prepared) error {
	if err := s.FilesReadyFor(item); err != nil {
		return err
	}
	rules, _ := item.FileRules()
	if !rules.Public {
		if err := checkTakesFiles(item); err != nil {
			return err
		}
	}
	if !rules.From(p.Origin) {
		return site.FilesType
	}
	if !json.Valid([]byte(p.Report)) || !sha.MatchString(p.Files) {
		return errors.New("invalid prepared files")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, `INSERT INTO prepared_files(id,site_id,origin,revision,name,folder,image,size,sha256,state,files,report) VALUES(?,?,?,?,?,?,?,?,?,'ready',?,?)`,
		p.ID, item.ID, p.Origin, p.Revision, p.Name, p.Folder, p.Image, p.Size, p.SHA256, p.Files, p.Report); err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM prepared_files WHERE site_id=?1 AND (origin='ci')=(?3='ci')
 AND id NOT IN (SELECT id FROM prepared_files WHERE site_id=?1 AND (origin='ci')=(?3='ci') ORDER BY created_at DESC,rowid DESC LIMIT ?2)`, item.ID, PreparedPerSite, p.Origin); err != nil {
		return err
	}
	if err = useAccess(tx, item.ID, p.Access); err != nil {
		return err
	}
	return tx.Commit()
}

// PreparedFiles lists the finished checks of a site, the newest first. Without
// a site it lists all.
func (s *Store) PreparedFiles(ctx context.Context, siteID string) ([]Prepared, error) {
	if ready, err := s.FilesReady(); err != nil || !ready {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,site_id,origin,revision,name,folder,image,size,sha256,files,report,created_at FROM prepared_files
 WHERE state='ready' AND (?1='' OR site_id=?1) ORDER BY created_at DESC,rowid DESC`, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Prepared
	for rows.Next() {
		var p Prepared
		if err = rows.Scan(&p.ID, &p.SiteID, &p.Origin, &p.Revision, &p.Name, &p.Folder, &p.Image, &p.Size, &p.SHA256, &p.Files, &p.Report, &p.Created); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// DropPrepared forgets prepared files. A version made from them stays.
func (s *Store) DropPrepared(ids ...string) error {
	for _, id := range ids {
		if _, err := s.db.Exec("DELETE FROM prepared_files WHERE id=?", id); err != nil {
			return err
		}
	}
	return nil
}

// NamedTrees are the digests of all files that a version, a migration, a
// finished check or a setup that can go on needs.
func (s *Store) NamedTrees(ctx context.Context) ([]string, error) {
	return s.texts(ctx, "SELECT files FROM release_files UNION SELECT files FROM migration_files UNION SELECT files FROM prepared_files WHERE files<>'' UNION "+setupTrees)
}

const setupTrees = `SELECT json_extract(options,'$.tree.Files') FROM planned_changes WHERE finished_at IS NULL AND json_valid(options) AND json_extract(options,'$.tree.Files')<>''`

// SiteTrees are the files of all versions and migrations of one site.
func (s *Store) SiteTrees(ctx context.Context, siteID string) ([]string, error) {
	if ready, err := s.FilesReady(); err != nil || !ready {
		return nil, err
	}
	return s.texts(ctx, `SELECT f.files FROM release_files f JOIN candidates c ON c.job_id=f.job_id WHERE c.site_id=?1
 UNION SELECT f.files FROM migration_files f JOIN migrations m ON m.job_id=f.job_id WHERE m.environment_id=?1`, siteID)
}

func (s *Store) texts(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		list = append(list, name)
	}
	slices.Sort(list)
	return list, rows.Err()
}

// NeededVersions are the newest published versions of a site with two different
// sets of files, and of folders. Another image or setting makes no other files,
// but can make other folders.
func (s *Store) NeededVersions(ctx context.Context, siteID string) (list []site.Candidate, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.job_id,t.files,t.key,t.contents FROM route_changes r JOIN release_files t ON t.job_id=r.candidate_id
 WHERE r.site_id=? AND r.committed=1 ORDER BY r.revision DESC`, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files, keys := map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var c site.Candidate
		if err = rows.Scan(&c.ID, &c.Tree.Files, &c.Tree.Key, &c.Tree.Contents); err != nil {
			return nil, err
		}
		if files[c.Tree.Files] = true; len(files) > 2 {
			break
		}
		if keys[c.Tree.Key] = true; len(keys) > 2 && len(list) > 0 {
			c.Tree.Key, c.Tree.Contents = "", "" // Its folders are made again if it comes back.
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// OpenTrees are the files of a check, of a setup that can go on, and of a version
// or migration that has not ended.
func (s *Store) OpenTrees(ctx context.Context) (list []string, err error) {
	return s.texts(ctx, `SELECT files FROM prepared_files WHERE files<>''
 UNION SELECT t.files FROM release_files t JOIN jobs j ON j.id=t.job_id WHERE j.finished_at IS NULL
 UNION SELECT t.files FROM migration_files t JOIN jobs j ON j.id=t.job_id WHERE j.finished_at IS NULL
 UNION `+setupTrees)
}
