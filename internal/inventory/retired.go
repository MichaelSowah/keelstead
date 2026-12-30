// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
)

type RetiredSite struct {
	Pending                                                                 string
	ID, Application, Domain, Kind, Archived, Replacement, Job, Server, Type string
	Uploads                                                                 bool
}

type RetirementPreview struct {
	RetiredSite
	Schema               int
	Database             site.Database
	Further              []site.Database `json:",omitempty"`
	Static               StaticIndexes
	Removed              []string `json:"-"` // Files that a clean-up can have left, see static.Leftover.
	Blockers             []string
	Payload, History     []string
	Candidates, Releases []string
	ReplacementRouted    bool
	// Kept are the kept folders with data of a site from files. Owned says that
	// somebody could write there, see OwnsFolders.
	Kept             []SiteFolder `json:",omitempty"`
	FromFiles, Owned bool         `json:",omitempty"`
}

// StaticIndexes holds the index digest of each used folder by bundle digest.
// Files in front of a proxy have no index. A version with another index file
// than index.html has its name after a question mark, which no folder has.
type StaticIndexes map[string]map[string]string

func indexKey(c site.Candidate) string {
	if name := site.IndexFile(c); name != site.StaticIndexFile {
		return c.Folder + "?" + name
	}
	return c.Folder
}

// IndexPlace returns the folder and the file of a key of StaticIndexes.
func IndexPlace(key string) (folder, name string) {
	folder, name, other := strings.Cut(key, "?")
	if !other {
		name = site.StaticIndexFile
	}
	return folder, name
}

// Add refuses two different indexes for one folder of the same bundle.
func (x StaticIndexes) Add(s site.Spec, c site.Candidate) error {
	digest, folder, index := s.Bundle(c), indexKey(c), c.IndexHash
	if s.Type == "proxy" && digest == "" {
		return nil
	}
	if old := x[digest][folder]; !sha.MatchString(digest) || (s.Type == "static") != sha.MatchString(index) || old != "" && old != index {
		return errors.New("invalid static binding")
	}
	if x[digest] == nil {
		x[digest] = make(map[string]string)
	}
	if index != "" {
		x[digest][folder] = index
	}
	return nil
}

func canonicalID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}

// The archived UUID is the only selector. A second site with the original
// name is displayed for operator awareness but never becomes the target.
func retiredRows(ctx context.Context, r inspect.Reader, v int, id string) ([]RetiredSite, error) {
	if v < 9 {
		return nil, nil
	}
	attrs := "s.id,'production',0"
	join := ""
	if v >= 18 {
		attrs = "e.application_id,e.name,e.uploads"
		join = " JOIN environments e ON e.id=s.id AND e.retired=1"
		var bad bool
		if err := r.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sites s LEFT JOIN environments e ON e.id=s.id
  LEFT JOIN archived_sites a ON a.site_id=s.id WHERE e.id IS NULL OR e.retired<>(a.site_id IS NOT NULL)
  OR (s.domain LIKE '@%')<>e.retired)`).Scan(&bad); err != nil || bad {
			return nil, errors.New("inconsistent retirement records")
		}
	}
	q := `SELECT s.id,a.domain,a.archived_at,a.job_id,s.server_id,s.type,coalesce(next.id,''),` + attrs + `,
 s.domain='@'||s.id AND j.target=s.id AND j.operation='site.delete' AND j.step='complete'
 AND j.finished_at IS NOT NULL AND s.server_id=(SELECT id FROM server)
 FROM archived_sites a JOIN sites s ON s.id=a.site_id JOIN jobs j ON j.id=a.job_id` + join + `
 LEFT JOIN sites next ON next.domain=a.domain
 WHERE (?1='' OR a.site_id=?1) ORDER BY a.archived_at,s.id`
	rows, err := r.QueryContext(ctx, q, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []RetiredSite
	for rows.Next() {
		var a RetiredSite
		var settled bool
		if err = rows.Scan(&a.ID, &a.Domain, &a.Archived, &a.Job, &a.Server, &a.Type, &a.Replacement, &a.Application, &a.Kind, &a.Uploads, &settled); err != nil {
			return nil, err
		}
		name, e := site.Domain(a.Domain)
		if !settled || !canonicalID(a.ID) || !canonicalID(a.Server) || !canonicalID(a.Job) || !canonicalID(a.Application) || a.Replacement != "" && !canonicalID(a.Replacement) || e != nil || name != a.Domain {
			return nil, errors.New("invalid or unfinished retirement")
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

func ListRetired(ctx context.Context, path string) (result []RetiredSite, err error) {
	err = inspect.Snapshot(ctx, path, func(r inspect.Reader, v int) error {
		if _, e := retirementSchema(ctx, r, v); e != nil {
			return e
		}
		var e error
		result, e = retiredRows(ctx, r, v, "")
		if e == nil && v >= PurgeSchemaVersion {
			for i, s := range result {
				if e = r.QueryRowContext(ctx, "SELECT coalesce(("+outstandingPurge+" AND i.environment_id=?),'')", s.ID).Scan(&result[i].Pending); e != nil {
					return e
				}
			}
		}
		return e
	})
	return
}

func PreviewRetired(ctx context.Context, path, id string) (p RetirementPreview, err error) {
	if !canonicalID(id) {
		return p, errors.New("expected an exact retired environment UUID")
	}
	err = inspect.Snapshot(ctx, path, func(r inspect.Reader, v int) error {
		tables, e := retirementSchema(ctx, r, v)
		if e != nil {
			return e
		}
		rows, e := retiredRows(ctx, r, v, id)
		if e != nil {
			return e
		}
		if len(rows) != 1 {
			return errors.New("UUID does not identify a completed retirement")
		}
		p.RetiredSite = rows[0]
		p.Schema = v
		if p.Replacement != "" {
			if e = r.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM site_policies WHERE site_id=? AND active_revision>0)", p.Replacement).Scan(&p.ReplacementRouted); e != nil {
				return e
			}
		}
		if v < stagingVersion {
			return errors.New("inventory lacks explicit retirement flags; preview requires schema 18 or later")
		}
		rules := retirementRules(v)
		for _, name := range tables {
			rule := rules[name]
			if rule.selection == "" {
				continue
			}
			var count int
			if e = r.QueryRowContext(ctx, "SELECT count(*) FROM "+name+" WHERE "+rule.selection, id).Scan(&count); e != nil {
				return e
			}
			if count == 0 {
				continue
			}
			item := fmt.Sprintf("%s=%d", name, count)
			if rule.action == "keep" {
				p.History = append(p.History, item)
			} else {
				p.Payload = append(p.Payload, item)
			}
		}
		if e = p.dependencies(ctx, r); e != nil {
			return e
		}
		return p.resources(ctx, r)
	})
	return
}

// Query both ends of historical references. Filtering to active rows or to
// the current route would miss retired children and previous promotions.
func (p *RetirementPreview) dependencies(ctx context.Context, r inspect.Reader) error {
	shared := `SELECT other.site_id FROM candidates mine JOIN candidates other ON other.release_id=mine.release_id
 WHERE mine.site_id=?1 AND other.site_id<>?1
 UNION SELECT coalesce(e.id,b.production_id) FROM candidates mine JOIN clone_baselines b ON b.release_id=mine.release_id
 LEFT JOIN environments e ON e.baseline_id=b.job_id
 WHERE mine.site_id=?1 AND coalesce(e.id,b.production_id)<>?1`
	if p.Schema >= FilesSchemaVersion {
		// All sites from files have the same few PHP images. Such a release goes
		// with the last site that has it, see retirePayload.
		shared = strings.ReplaceAll(shared, "WHERE mine.site_id=?1", "WHERE mine.site_id=?1 AND mine."+finishedImage)
	}
	checks := []struct {
		since         int
		reason, query string
	}{
		{18, "dependent stage", `SELECT id FROM environments WHERE application_id=?1 AND id<>?1`},
		{18, "clone baseline", `SELECT coalesce(e.id,b.production_id) FROM clone_baselines b
 LEFT JOIN environments e ON e.baseline_id=b.job_id JOIN candidates c ON c.job_id=b.deployment_id
 WHERE (e.id<>?1 AND (b.production_id=?1 OR c.site_id=?1))
 OR (c.site_id<>b.production_id AND ?1 IN (c.site_id,b.production_id,e.id))
 OR (e.id=?1 AND (e.application_id<>b.production_id OR b.retired<>1))`},
		{18, "shared release", shared},
		{18, "candidate job mismatch", `SELECT c.job_id FROM candidates c JOIN jobs j ON c.job_id=j.id WHERE c.site_id<>j.target AND ?1 IN (c.site_id,j.target)`},
		{18, "pending candidate", `SELECT x.latest_job FROM site_policies x JOIN jobs j ON x.latest_job=j.id
 LEFT JOIN candidates c ON c.job_id=x.latest_job WHERE x.site_id=?1 AND (c.site_id IS NULL OR j.step NOT IN ('failed','discarded'))`},
		{18, "candidate policy binding", `SELECT x.site_id FROM site_policies x JOIN candidates c ON c.job_id=x.latest_job WHERE c.site_id<>x.site_id AND ?1 IN (c.site_id,x.site_id)`},
		{18, "route binding", `SELECT x.site_id FROM route_changes x JOIN candidates c ON x.candidate_id=c.job_id
 WHERE c.site_id<>x.site_id AND ?1 IN (c.site_id,x.site_id)`},
		{18, "migration binding", `SELECT m.environment_id FROM migrations m JOIN databases d ON d.id=m.database_id
 WHERE m.environment_id<>d.site_id AND ?1 IN (m.environment_id,d.site_id)`},
		{19, "promotion", `SELECT prod.site_id FROM promotions p JOIN candidates prod ON prod.job_id=p.candidate_id
 JOIN candidates stage ON stage.job_id=p.stage_deployment JOIN clone_baselines b ON b.job_id=p.baseline_id
 LEFT JOIN environments e ON e.baseline_id=b.job_id
 WHERE prod.site_id<>?1 AND ?1 IN (p.stage_id,stage.site_id,e.id,b.production_id)
 OR (prod.site_id=?1 AND (b.production_id<>?1 OR p.stage_id<>stage.site_id))`},
		{20, "pending process drain", `SELECT environment_id FROM processes WHERE environment_id=?1 AND draining=1`},
		{25, "worker binding", `SELECT g.environment_id FROM worker_replicas x JOIN worker_groups g ON g.id=x.group_id
 LEFT JOIN candidates c ON c.job_id=x.deployment_id
 WHERE (g.environment_id=?1 AND (x.container_id IS NOT NULL OR x.deployment_id IS NOT NULL)) OR (c.site_id=?1 AND g.environment_id<>?1)`},
		{27, "pending purge record", outstandingPurge},
		{18, "unfinished inventory job", `SELECT id FROM jobs WHERE finished_at IS NULL`},
		{23, "unfinished request", `SELECT id FROM request_journal WHERE state='started'`},
		{18, "unexpected secret scope", `SELECT site FROM secrets WHERE site=?1 AND environment<>(SELECT name FROM environments WHERE id=?1)`},
	}
	for _, check := range checks {
		if p.Schema < check.since {
			continue
		}
		args := []any{}
		if strings.Contains(check.query, "?1") {
			args = append(args, p.ID)
		}
		rows, err := r.QueryContext(ctx, "SELECT DISTINCT * FROM ("+check.query+") ORDER BY 1", args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var ref string
			if err = rows.Scan(&ref); err != nil {
				rows.Close()
				return err
			}
			p.Blockers = append(p.Blockers, check.reason+" "+ref)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// Databases lists every database of the site, the main one first.
func (p RetirementPreview) Databases() []site.Database {
	return site.Site{Database: p.Database, Further: p.Further}.Databases()
}

func (p *RetirementPreview) databases(ctx context.Context, r inspect.Reader) error {
	if p.Schema < DatabasesSchemaVersion {
		return nil
	}
	rows, err := r.QueryContext(ctx, `SELECT d.id,d.name,j.step,coalesce(n.engine,''),coalesce(n.name,''),coalesce(o.name,''),coalesce(a.name,''),
 j.target=?1 AND j.operation='database.create' AND j.finished_at IS NOT NULL
 FROM (SELECT id,site_id,name,config FROM databases UNION ALL SELECT id,site_id,name,config FROM further_databases) d
 JOIN jobs j ON j.id=d.id LEFT JOIN database_names n ON n.database_id=d.id
 LEFT JOIN database_accounts o ON o.database_id=d.id AND o.role='owner'
 LEFT JOIN database_accounts a ON a.database_id=d.id AND a.role='application'
 WHERE d.site_id=?1 ORDER BY d.config,d.id`, p.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	p.Further = nil
	for rows.Next() {
		var d site.Database
		var bound bool
		if err = rows.Scan(&d.ID, &d.Name, &d.State, &d.Engine, &d.Real, &d.Owner, &d.App, &bound); err != nil {
			return err
		}
		if !bound || d.State != "complete" || d.Validate() != nil {
			return errors.New("unsettled managed database")
		}
		if d.ID == p.Database.ID {
			p.Database = d
		} else {
			p.Further = append(p.Further, d)
		}
	}
	return rows.Err()
}

func (p *RetirementPreview) kept(ctx context.Context, r inspect.Reader) (err error) {
	if p.Schema < FilesSchemaVersion {
		return nil
	}
	if err = errors.Join(r.QueryRowContext(ctx, ownsFolders, p.ID).Scan(&p.Owned), r.QueryRowContext(ctx, fromFiles, p.ID).Scan(&p.FromFiles)); err != nil {
		return err
	}
	rows, err := r.QueryContext(ctx, keptWithData, p.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	p.Kept, err = scanFolders(rows)
	return err
}

func (p *RetirementPreview) resources(ctx context.Context, r inspect.Reader) error {
	d := &p.Database
	err := r.QueryRowContext(ctx, `SELECT d.id,d.name,j.step FROM databases d JOIN jobs j ON j.id=d.id WHERE d.site_id=? AND j.target=d.site_id AND j.operation='database.create' AND j.finished_at IS NOT NULL`, p.ID).Scan(&d.ID, &d.Name, &d.State)
	if errors.Is(err, sql.ErrNoRows) {
		var exists bool
		if err = r.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM databases WHERE site_id=?)", p.ID).Scan(&exists); err != nil || exists {
			return errors.New("unverified database binding")
		}
	} else if err != nil || d.Validate() != nil || d.State != "complete" {
		return errors.New("unsettled managed database")
	}
	if err = errors.Join(p.databases(ctx, r), p.kept(ctx, r)); err != nil {
		return err
	}
	folder, join := "'',''", ""
	if p.Schema >= FolderSchemaVersion {
		folder, join = "coalesce(f.folder,''),coalesce(f.files,'')", " LEFT JOIN release_folders f ON f.job_id=c.job_id"
	}
	index, removed := "''", "0"
	if p.Schema >= StaticFilesSchemaVersion {
		index = "coalesce((SELECT index_file FROM release_static v WHERE v.job_id=c.job_id),'')"
		removed = "EXISTS(SELECT 1 FROM removed_files g WHERE g.site_id=c.site_id AND g.digest=a.digest)"
	}
	rows, err := r.QueryContext(ctx, `SELECT c.job_id,coalesce(c.release_id,''),coalesce(a.digest,''),coalesce(a.index_hash,''),`+folder+`,`+index+`,`+removed+` FROM candidates c
 LEFT JOIN route_artifacts a ON a.job_id=c.job_id`+join+` WHERE c.site_id=? ORDER BY c.job_id`, p.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	p.Static = make(StaticIndexes)
	for rows.Next() {
		var job, release string
		var c site.Candidate
		var gone bool
		if err = rows.Scan(&job, &release, &c.Digest, &c.IndexHash, &c.Folder, &c.Files, &c.Static.Index, &gone); err != nil {
			return err
		}
		if !canonicalID(job) {
			return errors.New("invalid deployment identity")
		}
		p.Candidates = append(p.Candidates, job)
		if release != "" {
			if !canonicalID(release) {
				return errors.New("invalid release identity")
			}
			if !slices.Contains(p.Releases, release) {
				p.Releases = append(p.Releases, release)
			}
		}
		if gone && !slices.Contains(p.Removed, c.Digest) {
			p.Removed = append(p.Removed, c.Digest)
		}
		if spec := (site.Spec{Type: p.Type}); spec.Direct() && !gone {
			if err = p.Static.Add(spec, c); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}
