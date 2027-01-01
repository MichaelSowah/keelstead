// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

// Release is one published revision of a site. It deliberately omits the
// image reference and the actor: those stay on the server.
type Release struct {
	SiteID    string
	Revision  int64
	Operation string
	Mode      string
	CI        bool
	Folder    string
	Label     string
	Published time.Time
	// Image and Tree are those of a version from files, else empty.
	Image string
	Tree  site.Tree
	// Digest and Static are those of a version of a static site since inventory
	// 37. Removed says that Keelstead removed its files on purpose.
	Digest  string
	Static  site.Static
	Removed bool
	// Request is the job of the agent's queue that published it, or empty.
	Request string
}

// Releases lists the newest committed revisions of a site, newest first.
func (s *Store) Releases(ctx context.Context, siteID string, limit int) ([]Release, error) {
	return s.releases(ctx, "r.site_id=? ORDER BY r.revision DESC LIMIT ?", siteID, limit)
}

// OldFiles lists the versions of a static site that lose their files once a
// version from the dashboard or CI with the files next is online, newest first.
// The two newest different sets of files stay, and those of a waiting version.
func (s *Store) OldFiles(ctx context.Context, item site.Site, next string) (old []Release, err error) {
	if ready, err := s.StaticFilesReady(); err != nil || !ready || item.Type != "static" {
		return nil, err
	}
	list, err := s.Releases(ctx, item.ID, -1)
	if err != nil {
		return nil, err
	}
	stay := keptDigests(list, item, next)
	return slices.DeleteFunc(list, func(r Release) bool { return r.Removed || slices.Contains(stay, r.Digest) }), nil
}

// OldDigests lists the files that nobody needs with the version online. That
// includes those of versions that never were online.
func (s *Store) OldDigests(ctx context.Context, item site.Site) ([]string, error) {
	if ready, err := s.StaticFilesReady(); err != nil || !ready || item.Type != "static" {
		return nil, err
	}
	list, err := s.Releases(ctx, item.ID, -1)
	if err != nil {
		return nil, err
	}
	all, err := s.texts(ctx, `SELECT DISTINCT a.digest FROM route_artifacts a JOIN candidates c ON c.job_id=a.job_id
 WHERE c.site_id=?1 AND NOT EXISTS(SELECT 1 FROM removed_files g WHERE g.site_id=?1 AND g.digest=a.digest) ORDER BY 1`, item.ID)
	stay := keptDigests(list, item, item.Active.Digest)
	return slices.DeleteFunc(all, func(digest string) bool { return slices.Contains(stay, digest) }), err
}

// keptDigests are the files that stay once those of next are online.
func keptDigests(list []Release, item site.Site, next string) []string {
	stay := []string{next}
	for _, r := range list {
		if len(stay) < 2 && !slices.Contains(stay, r.Digest) {
			stay = append(stay, r.Digest)
		}
	}
	if item.Candidate.Open() {
		stay = append(stay, item.Candidate.Digest)
	}
	return stay
}

// PublishedRelease looks up a single committed revision, including those older
// than the first page. Failed switches can share the same revision number.
func (s *Store) PublishedRelease(ctx context.Context, siteID string, revision int64) (Release, error) {
	rows, err := s.releases(ctx, "r.site_id=? AND r.revision=? LIMIT 1", siteID, revision)
	if err != nil {
		return Release{}, err
	}
	if len(rows) == 0 {
		return Release{}, site.ErrMissing
	}
	return rows[0], nil
}

const newestReleases = `r.site_id IN (SELECT id FROM sites WHERE domain NOT LIKE '@%')`
const newestFirst = ` ORDER BY COALESCE(j.finished_at,j.started_at) DESC,r.revision DESC,r.site_id LIMIT ?`

// RecentReleases lists the newest committed revisions of every active site,
// newest first.
func (s *Store) RecentReleases(ctx context.Context, limit int) ([]Release, error) {
	return s.releases(ctx, newestReleases+newestFirst, limit)
}

// RecentReleasesOf is the same for some of the sites.
func (s *Store) RecentReleasesOf(ctx context.Context, sites []string, limit int) ([]Release, error) {
	if len(sites) == 0 {
		return []Release{}, nil
	}
	ids, err := json.Marshal(sites)
	if err != nil {
		return nil, err
	}
	return s.releases(ctx, newestReleases+" AND r.site_id IN (SELECT value FROM json_each(?))"+newestFirst, string(ids), limit)
}

// OutputFolder is the public folder of the newest version that did not come from
// CI, as somebody chose it. CI sends only what is in it. A folder on the server
// says nothing about the project, so dist, the most usual one, stands for it.
func (s *Store) OutputFolder(ctx context.Context, siteID string) (string, error) {
	rows, err := s.releases(ctx, `r.site_id=? AND COALESCE(w.origin,'')<>'ci' ORDER BY r.revision DESC LIMIT 1`, siteID)
	switch {
	case err != nil || len(rows) == 0:
		return "dist", err
	case rows[0].Static.Rule == site.UploadRule:
		return cmp.Or(rows[0].Static.Folder, "."), nil
	}
	return cmp.Or(rows[0].Folder, "dist"), nil
}

func (s *Store) releases(ctx context.Context, where string, args ...any) ([]Release, error) {
	out := []Release{}
	v, err := s.schemaVersion()
	if err != nil || v < 4 {
		return out, err
	}
	ci := "0"
	if v >= 11 {
		ci = "EXISTS(SELECT 1 FROM ci_requests q WHERE q.job_id=r.candidate_id)"
	}
	folder := "''"
	if v >= FolderSchemaVersion {
		folder = "COALESCE((SELECT f.folder FROM release_folders f WHERE f.job_id=r.candidate_id),'')"
	}
	label := "''"
	if v >= SetupSchemaVersion {
		label = "COALESCE((SELECT d.label FROM release_details d WHERE d.job_id=r.candidate_id),'')"
	}
	request := "''"
	if v >= 23 {
		request = "COALESCE(j.request_id,'')"
	}
	code, files := "'','','','',''", ""
	if v >= FilesSchemaVersion {
		code = "COALESCE(c.image,''),COALESCE(t.files,''),COALESCE(t.origin,''),COALESCE(t.revision,''),COALESCE(t.name,'')"
		files = " LEFT JOIN release_files t ON t.job_id=r.candidate_id LEFT JOIN candidates c ON c.job_id=t.job_id"
	}
	static := "'','','','','','',0"
	if v >= StaticFilesSchemaVersion {
		static = `COALESCE(a.digest,''),COALESCE(w.rule,''),COALESCE(w.origin,''),COALESCE(w.revision,''),COALESCE(w.name,''),COALESCE(w.folder,''),
 EXISTS(SELECT 1 FROM removed_files g WHERE g.site_id=r.site_id AND g.digest=a.digest)`
		files += ` LEFT JOIN route_artifacts a ON a.job_id=r.candidate_id AND a.index_hash<>'' LEFT JOIN release_static w ON w.job_id=a.job_id`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT r.site_id,r.revision,j.operation,r.mode,`+ci+`,`+folder+`,`+label+`,COALESCE(j.finished_at,j.started_at),`+code+`,`+static+`,`+request+`
 FROM route_changes r JOIN jobs j ON j.id=r.job_id`+files+` WHERE r.committed=1 AND `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Release
		var stamp string
		if err = rows.Scan(&r.SiteID, &r.Revision, &r.Operation, &r.Mode, &r.CI, &r.Folder, &r.Label, &stamp,
			&r.Image, &r.Tree.Files, &r.Tree.Origin, &r.Tree.Revision, &r.Tree.Name,
			&r.Digest, &r.Static.Rule, &r.Static.Origin, &r.Static.Revision, &r.Static.Name, &r.Static.Folder, &r.Removed, &r.Request); err != nil {
			return nil, err
		}
		// SQLite CURRENT_TIMESTAMP is UTC without a zone.
		if r.Published, err = time.Parse(time.DateTime, stamp); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
