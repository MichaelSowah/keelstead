// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/keelstead/keelstead/internal/site"
)

const StaticFilesSchemaVersion = 37

// NewestVersion is the last schema this build can read or write.
const NewestVersion = StaticFilesSchemaVersion

// release_static has the choices of one static version, see site.Static. A
// version from before this schema has no row and keeps behaving as it did, also
// after a rollback to it. Never backfill one.
//
// removed_files names the files of static versions that Keelstead removed on
// purpose. Backups and restores leave those out. Any other missing files are an
// error, so nothing that got lost goes unnoticed.
const staticFilesSchema = `
CREATE TABLE release_static(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 rule TEXT NOT NULL CHECK(length(rule) BETWEEN 1 AND 40),
 index_file TEXT NOT NULL CHECK(length(index_file) BETWEEN 5 AND 120),
 spa INTEGER NOT NULL CHECK(spa IN (0,1)),
 missing TEXT NOT NULL CHECK(missing IN ('','404.html','none')),
 clean INTEGER NOT NULL CHECK(clean IN (0,1)),
 origin TEXT NOT NULL CHECK(length(origin) BETWEEN 1 AND 40),
 revision TEXT NOT NULL CHECK(length(revision)<=200),
 name TEXT NOT NULL CHECK(length(name)<=500),
 folder TEXT NOT NULL CHECK(length(folder)<=200),
 CHECK(spa=0 OR missing<>'404.html')
) STRICT;
CREATE TABLE removed_files(
 site_id TEXT NOT NULL REFERENCES sites(id),
 digest TEXT NOT NULL CHECK(length(digest)=64),
 removed_at TEXT NOT NULL,
 PRIMARY KEY(site_id,digest)
) STRICT;
PRAGMA user_version=37;`

// UpgradeStaticFilesSchema runs under the same admission as schema 27.
func (s *Store) UpgradeStaticFilesSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, StaticFilesSchemaVersion, archive, nil)
}

func (s *Store) StaticFilesReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= StaticFilesSchemaVersion, err
}

// staticChoice checks the choices of a version against its site.
func staticChoice(item site.Site, c site.Candidate) error {
	if !c.Static.Chosen() {
		return nil
	}
	if item.Type != "static" {
		return errors.New("only a static site has these choices")
	}
	if c.Static.Rule == site.UploadRule && c.Folder != "" {
		return site.StaticFolder // Only the public folder was kept.
	}
	return c.Static.Validate()
}

// Save the choices in the transaction that creates their candidate.
func saveStatic(tx *sql.Tx, item site.Site, id string, c site.Candidate) error {
	if err := staticChoice(item, c); err != nil || !c.Static.Chosen() {
		return err
	}
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v < StaticFilesSchemaVersion {
		return tooOld(v, site.StaticUpgrade)
	}
	r := c.Static
	return change(tx, "INSERT INTO release_static(job_id,rule,index_file,spa,missing,clean,origin,revision,name,folder) VALUES(?,?,?,?,?,?,?,?,?,?)",
		id, r.Rule, r.Index, r.SPA, r.Missing, r.Clean, r.Origin, r.Revision, r.Name, r.Folder)
}

func (s *Store) loadStatic(item site.Site, c *site.Candidate) error {
	v, err := s.schemaVersion()
	if err != nil || v < StaticFilesSchemaVersion {
		return err
	}
	r := &c.Static
	err = s.db.QueryRow("SELECT rule,index_file,spa,missing,clean,origin,revision,name,folder FROM release_static WHERE job_id=?", c.ID).
		Scan(&r.Rule, &r.Index, &r.SPA, &r.Missing, &r.Clean, &r.Origin, &r.Revision, &r.Name, &r.Folder)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil && staticChoice(item, *c) != nil {
		return errors.New("invalid record of a static version")
	}
	return err
}

// RemovedFiles lists the files of this site that were removed on purpose.
func (s *Store) RemovedFiles(ctx context.Context, item site.Site) ([]string, error) {
	v, err := s.schemaVersion()
	if err != nil || v < StaticFilesSchemaVersion {
		return nil, err
	}
	return s.texts(ctx, "SELECT digest FROM removed_files WHERE site_id=? ORDER BY digest", item.ID)
}

// RecordedFiles lists the digests of the published files that versions of this
// site have, without the ones that were removed on purpose. Nothing else in its
// folder is needed.
func (s *Store) RecordedFiles(ctx context.Context, item site.Site) ([]string, error) {
	v, err := s.schemaVersion()
	if err != nil {
		return nil, err
	}
	query := "SELECT a.digest FROM route_artifacts a JOIN candidates c ON c.job_id=a.job_id WHERE c.site_id=?1"
	if v >= FolderSchemaVersion {
		// Those that a reverse proxy site serves beside its application.
		query += " UNION SELECT f.files FROM release_folders f JOIN candidates c ON c.job_id=f.job_id WHERE c.site_id=?1 AND f.files<>''"
	}
	all, err := s.texts(ctx, query, item.ID)
	if err != nil {
		return nil, err
	}
	removed, err := s.RemovedFiles(ctx, item)
	return slices.DeleteFunc(all, func(digest string) bool { return slices.Contains(removed, digest) }), err
}

// RecordRemoved is saved before the files go, so that a stop in between leaves
// files that nobody needs, never a version whose files are missing without a
// reason. The version online and a waiting one always keep theirs.
func (s *Store) RecordRemoved(item site.Site, digest string) error {
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	if v < StaticFilesSchemaVersion {
		return tooOld(v, site.StaticUpgrade)
	}
	if item.Type != "static" || !sha.MatchString(digest) {
		return errors.New("only the files of a static version can be removed")
	}
	// One statement: nothing can start to need the files in between.
	if _, err = s.db.Exec("INSERT INTO removed_files(site_id,digest,removed_at) SELECT ?1,?2,CURRENT_TIMESTAMP WHERE NOT ("+neededFiles+") ON CONFLICT DO NOTHING", item.ID, digest); err != nil {
		return err
	}
	var recorded bool
	if err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM removed_files WHERE site_id=? AND digest=?)", item.ID, digest).Scan(&recorded); err == nil && !recorded {
		err = errors.New("these files belong to the version online or to one that waits")
	}
	return err
}

// neededFiles also finds files that no version of the site has.
const neededFiles = `SELECT NOT EXISTS(SELECT 1 FROM route_artifacts a JOIN candidates c ON c.job_id=a.job_id WHERE c.site_id=?1 AND a.digest=?2)
 OR EXISTS(SELECT 1 FROM site_policies p JOIN route_changes r ON r.site_id=p.site_id AND r.revision=p.active_revision AND r.committed=1
  JOIN route_artifacts a ON a.job_id=r.candidate_id WHERE p.site_id=?1 AND a.digest=?2)
 OR EXISTS(SELECT 1 FROM site_policies p JOIN jobs j ON j.id=p.latest_job JOIN route_artifacts a ON a.job_id=j.id
  WHERE p.site_id=?1 AND a.digest=?2 AND j.step NOT IN ('failed','discarded'))`

// keepFiles forgets a removal when a new version brings the same files again.
func keepFiles(tx *sql.Tx, item site.Site, digest string) error {
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v < StaticFilesSchemaVersion || item.Type != "static" {
		return err
	}
	_, err := tx.Exec("DELETE FROM removed_files WHERE site_id=? AND digest=?", item.ID, digest)
	return err
}
