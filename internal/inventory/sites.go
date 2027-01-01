// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// Upgrade only on the first registration, in the same transaction as the
// site and its completed job. Older inventories stay readable without writes.
const siteSchema = `CREATE TABLE sites (
 id TEXT PRIMARY KEY, server_id TEXT NOT NULL REFERENCES server(id),
 domain TEXT NOT NULL UNIQUE COLLATE NOCASE,
 type TEXT NOT NULL CHECK(type='docker'),
 port INTEGER NOT NULL CHECK(port BETWEEN 1 AND 65535),
 health TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
) STRICT;
PRAGMA user_version=2;`

func selectSites(version int) string {
	base := `SELECT s.id,s.server_id,s.domain,s.type,s.port,s.health,s.created_at,0,`
	if version >= 6 {
		base = `SELECT s.id,s.server_id,s.domain,s.preset,s.port,s.health,s.created_at,0,`
	}
	if version >= 10 {
		base = `SELECT s.id,s.server_id,s.domain,s.type,COALESCE(s.port,0),s.health,s.created_at,s.spa,`
	}
	if version == 2 {
		return base + `0,'',0,'','','','','','','',0 FROM sites s`
	}
	stopped := "0,"
	if version >= 5 {
		stopped = "COALESCE(p.stopped,0),"
	}
	return base + stopped + `COALESCE(p.repository,''),COALESCE(p.active_revision,0),
	 COALESCE(c.job_id,''), COALESCE(c.image,''), COALESCE(j.step,''), COALESCE(c.failure,''),
	 COALESCE(c.container_id,''), COALESCE(c.release_id,''), COALESCE(r.image_id,''), COALESCE(c.port,0)
	 FROM sites s LEFT JOIN site_policies p ON p.site_id=s.id
	 LEFT JOIN candidates c ON c.job_id=p.latest_job
	 LEFT JOIN releases r ON r.id=c.release_id
	 LEFT JOIN jobs j ON j.id=c.job_id`
}

func scanSite(row interface{ Scan(...any) error }) (site.Site, error) {
	var s site.Site
	c := &s.Candidate
	err := row.Scan(&s.ID, &s.ServerID, &s.Domain, &s.Type, &s.Port, &s.Health, &s.CreatedAt, &s.SPA,
		&s.Stopped, &s.Repository, &s.Revision, &c.ID, &c.Image, &c.Step, &c.Failure, &c.ContainerID, &c.ReleaseID, &c.ImageID, &c.Port)
	if errors.Is(err, sql.ErrNoRows) {
		return s, site.ErrMissing
	}
	if err != nil {
		return s, err
	}
	if uuid.Validate(s.ID) != nil || uuid.Validate(s.ServerID) != nil || s.Spec.Validate() != nil {
		return site.Site{}, errors.New("invalid site record")
	}
	if (s.Repository != "" && site.Repository(s.Repository) != nil) || (c.ID != "" && (uuid.Validate(c.ID) != nil || !s.Direct() && s.Allows(c.Image) != nil)) {
		return site.Site{}, errors.New("invalid deployment record")
	}
	s.ApplicationID, s.EnvironmentName = s.ID, "production"
	return s, nil
}

func (s *Store) Site(domain string) (site.Site, error) {
	version, err := s.schemaVersion()
	if err != nil {
		return site.Site{}, err
	}
	if version == 1 {
		return site.Site{}, site.ErrMissing
	}
	item, err := scanSite(s.db.QueryRow(selectSites(version)+" WHERE s.domain=?", domain))
	if err == nil {
		err = s.loadActive(&item)
	}
	return item, err
}

// ManagementPage uses a stable UUID keyset, even if domains are reused.
func (s *Store) ManagementPage(ctx context.Context, after string, limit int) ([]site.Site, error) {
	v, err := s.schemaVersion()
	if err != nil || v == 1 {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, selectSites(v)+" WHERE s.domain NOT LIKE '@%' AND s.id>? ORDER BY s.id LIMIT ?", after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []site.Site
	for rows.Next() {
		item, e := scanSite(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ActiveEnvironment(ctx context.Context, id string) (site.Site, error) {
	v, err := s.schemaVersion()
	if err != nil {
		return site.Site{}, err
	}
	if v == 1 {
		return site.Site{}, site.ErrMissing
	}
	item, err := scanSite(s.db.QueryRowContext(ctx, selectSites(v)+" WHERE s.id=? AND s.domain NOT LIKE '@%'", id))
	if err == nil {
		err = s.loadActive(&item)
	}
	return item, err
}

func (s *Store) Sites() ([]site.Site, error) {
	version, err := s.schemaVersion()
	if err != nil || version == 1 {
		return nil, err
	}
	rows, err := s.db.Query(selectSites(version) + " WHERE s.domain NOT LIKE '@%' ORDER BY s.domain")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sites []site.Site
	for rows.Next() {
		item, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		sites = append(sites, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range sites {
		if err = s.loadActive(&sites[i]); err != nil {
			return nil, err
		}
	}
	return sites, nil
}

// Register is serialized by the host inventory lock. Identical retries return
// the existing site without changing its ID or adding a second job.
func (s *Store) Register(serverID string, spec site.Spec) (site.Site, error) {
	return s.register(serverID, spec, "")
}

// RegisterStaging only allocates a fresh isolated inventory target. It does
// not copy secrets, approve repositories, create routes or start a clone.
func (s *Store) RegisterStaging(prod site.Site, domain string) (site.Site, error) {
	spec := prod.Spec
	spec.Domain = domain
	if prod.ID == "" || prod.EnvironmentName != "production" || domain == prod.Domain {
		return site.Site{}, site.ErrConflict
	}
	return s.register(prod.ServerID, spec, prod.ID)
}
func (s *Store) register(serverID string, spec site.Spec, parent string) (site.Site, error) {
	var empty site.Site
	if err := spec.Validate(); err != nil {
		return empty, err
	}
	version, err := s.schemaVersion()
	if err != nil {
		return empty, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	item, err := registerTx(tx, version, serverID, spec, parent)
	if err != nil {
		return empty, err
	}
	return item, tx.Commit()
}

func registerTx(tx *sql.Tx, version int, serverID string, spec site.Spec, parent string) (site.Site, error) {
	return registerWithID(tx, version, serverID, spec, parent, uuid.NewString())
}
func registerWithID(tx *sql.Tx, version int, serverID string, spec site.Spec, parent, id string) (site.Site, error) {
	if err := site.CheckCustomerDomain(spec.Domain); err != nil {
		return site.Site{}, err
	}
	return insertSite(tx, version, serverID, spec, parent, id)
}

// RegisterPrivate creates a site that only a signed-in operator can open.
// Like a setup, and unlike Register, a site that exists is an error.
func (s *Store) RegisterPrivate(serverID string, spec site.Spec) (site.Site, error) {
	var empty site.Site
	if err := spec.Validate(); err != nil {
		return empty, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	var version int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return empty, err
	}
	if version < SetupSchemaVersion {
		return empty, site.SetupUpgrade
	}
	taken, err := domainTaken(tx, spec.Domain, "")
	if err != nil {
		return empty, err
	}
	if taken {
		return empty, site.ErrConflict
	}
	item, err := registerPrivate(tx, version, serverID, spec, uuid.NewString())
	if err != nil {
		return empty, err
	}
	return item, tx.Commit()
}

// registerPrivate needs inventory 29, which its callers have checked.
func registerPrivate(tx *sql.Tx, version int, serverID string, spec site.Spec, id string) (site.Site, error) {
	if !site.PreviewHost(spec.Domain) {
		return site.Site{}, errors.New("a private site needs a preview address")
	}
	if spec.Type == "proxy" && version < AppsSchemaVersion {
		return site.Site{}, tooOld(version, site.OriginUpgrade)
	}
	if spec.Type == "static" && version < StaticFilesSchemaVersion {
		return site.Site{}, tooOld(version, site.StaticUpgrade)
	}
	item, err := insertSite(tx, version, serverID, spec, "", id)
	if err != nil {
		return site.Site{}, err
	}
	item.Private = true
	return item, change(tx, "INSERT INTO private_sites VALUES(?)", item.ID)
}

func insertSite(tx *sql.Tx, version int, serverID string, spec site.Spec, parent, id string) (site.Site, error) {
	if spec.Type == "node" && version < NodeSchemaVersion {
		return site.Site{}, ErrNodeSchema
	}
	if spec.Type == "python" && version < TypesSchemaVersion {
		return site.Site{}, tooOld(version, site.PythonUpgrade)
	}
	var empty site.Site
	var err error
	if version == 1 {
		if _, err = tx.Exec(siteSchema); err != nil {
			return empty, err
		}
		version = 2
	}
	if (spec.Type != "docker" || parent != "") && version < deploymentVersion {
		if err = upgrade(tx, version); err != nil {
			return empty, err
		}
		version = deploymentVersion
	}
	lookup := func() (site.Site, error) {
		item, e := scanSite(tx.QueryRow(selectSites(version)+" WHERE s.domain=?", spec.Domain))
		if e == nil && version >= 12 {
			e = loadEnvironment(tx, &item, version)
		}
		return item, e
	}
	current, err := lookup()
	if err == nil {
		if current.Spec != spec || current.ServerID != serverID || parent != "" && current.ApplicationID != parent || parent == "" && current.EnvironmentName != "production" {
			return empty, site.ErrConflict
		}
		return current, nil
	}
	if !errors.Is(err, site.ErrMissing) {
		return empty, err
	}
	if version >= stagingVersion {
		var reserved bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM origins o JOIN environments e ON e.id=o.site_id
 WHERE e.name='staging' AND e.retired=0 AND o.url='https://'||?)`, spec.Domain).Scan(&reserved); err != nil {
			return empty, err
		}
		if reserved {
			return empty, errors.New("domain reserved by a staging upstream")
		}
	}
	if version >= SetupSchemaVersion {
		// A private site is going online under this name.
		var moving bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM address_changes a JOIN jobs j ON j.id=a.job_id
 WHERE a.domain=? AND j.finished_at IS NULL)`, spec.Domain).Scan(&moving); err != nil {
			return empty, err
		}
		if moving {
			return empty, site.ErrConflict
		}
	}
	if version >= RoutingSchemaVersion {
		taken, err := nameTaken(tx, spec.Domain, "")
		if err != nil {
			return empty, err
		}
		if taken {
			return empty, site.ErrConflict
		}
	}
	if version >= 10 {
		if _, err = tx.Exec(`INSERT INTO sites(id,server_id,domain,type,port,health,spa) VALUES(?,?,?,?,NULLIF(?,0),?,?)`, id, serverID, spec.Domain, spec.Type, spec.Port, spec.Health, spec.SPA); err != nil {
			return empty, err
		}
		if spec.Direct() {
			if _, err = tx.Exec("INSERT INTO site_policies(site_id,repository) VALUES(?,'')", id); err != nil {
				return empty, err
			}
		}
	} else if _, err = tx.Exec(`INSERT INTO sites(id,server_id,domain,type,port,health) VALUES(?,?,?,?,?,?)`,
		id, serverID, spec.Domain, "docker", spec.Port, spec.Health); err != nil {
		return empty, err
	}
	if version >= 12 {
		app, name := id, "production"
		if parent != "" {
			app, name = parent, "staging"
			var ok int
			if err = tx.QueryRow(`SELECT 1 FROM sites s JOIN environments e ON e.id=s.id WHERE s.id=? AND s.type=? AND s.server_id=? AND s.domain NOT LIKE '@%' AND e.name='production'`, parent, spec.Type, serverID).Scan(&ok); err != nil {
				return empty, err
			}
		}
		if _, err = tx.Exec("INSERT INTO environments(id,application_id,name) VALUES(?,?,?)", id, app, name); err != nil {
			return empty, err
		}
	}
	if version >= 6 && version < 10 {
		if err = change(tx, "UPDATE sites SET preset=? WHERE id=?", spec.Type, id); err != nil {
			return empty, err
		}
	}
	if _, err = tx.Exec(`INSERT INTO jobs(id,operation,target,step,finished_at)
        VALUES(?, 'site.create', ?, 'complete', CURRENT_TIMESTAMP)`, uuid.NewString(), id); err != nil {
		return empty, err
	}
	if err = startClients(tx, version, id, spec.Type, parent); err != nil {
		return empty, err
	}
	if version >= RoutingSchemaVersion && parent == "" {
		if err = startRouting(tx, id, site.NewRouting(version >= ProtectionSchemaVersion), site.DefaultRedirect); err != nil {
			return empty, err
		}
	}
	return lookup()
}

func loadEnvironment(q interface{ QueryRow(string, ...any) *sql.Row }, s *site.Site, version int) error {
	columns := "application_id,name"
	fields := []any{&s.ApplicationID, &s.EnvironmentName}
	if version >= 13 {
		columns += ",uploads"
		fields = append(fields, &s.Uploads)
	}
	if version >= 14 {
		columns += ",memory_mib"
		fields = append(fields, &s.MemoryMiB)
	}
	if version >= stagingVersion {
		columns += ",COALESCE(baseline_id,'')"
		fields = append(fields, &s.BaselineID)
	}
	if version >= ServingSchemaVersion {
		columns += ",COALESCE((SELECT grace_seconds FROM site_limits WHERE site_id=environments.id),0)"
		fields = append(fields, &s.GraceSeconds)
	}
	if version >= NodeFilesSchemaVersion {
		columns += ",EXISTS(SELECT 1 FROM node_clients WHERE site_id=environments.id)"
		fields = append(fields, &s.NodeClients)
	}
	if version >= TypesSchemaVersion {
		columns += ",EXISTS(SELECT 1 FROM go_clients WHERE site_id=environments.id)"
		fields = append(fields, &s.GoClients)
	}
	if version >= AppsSchemaVersion && s.Type == "docker" {
		columns += `,EXISTS(SELECT 1 FROM image_sites WHERE site_id=environments.id),
 EXISTS(SELECT 1 FROM image_sites WHERE site_id=environments.id AND overlap=1),EXISTS(SELECT 1 FROM image_sites WHERE site_id=environments.id AND clients=1)`
		fields = append(fields, &s.Managed, &s.Overlap, &s.OwnImage.Clients)
	}
	if err := q.QueryRow("SELECT "+columns+" FROM environments WHERE id=?", s.ID).Scan(fields...); err != nil {
		return err
	}
	if version >= AppsSchemaVersion {
		if err := loadWordPress(q, s); err != nil {
			return err
		}
	}
	// The zero value represents the same default on pre-policy inventories.
	if s.MemoryMiB == 256 {
		s.MemoryMiB = 0
	}
	return nil
}

// Record the allocation boundary before touching either directory. A
// finished intent records evidence without creating replayable work.
func (s *Store) UploadIntent(item site.Site) error {
	if s.request == "" {
		return errors.New("upload request required")
	}
	_, err := s.db.Exec(`INSERT INTO jobs(id,operation,target,step,finished_at,request_id) VALUES(?,'site.uploads.intent',?,'allocate',CURRENT_TIMESTAMP,?)`, uuid.NewString(), item.ID, s.request)
	return err
}

func (s *Store) EnableUploads(item site.Site) error {
	if item.Direct() || item.Candidate.Open() {
		return errors.New("uploads require a container site without a pending candidate")
	}
	if err := s.Upgrade(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, "UPDATE environments SET uploads=1 WHERE id=?", item.ID); err != nil {
		return err
	}
	if s.request != "" {
		if err = change(tx, `INSERT INTO jobs(id,operation,target,step,finished_at,request_id) VALUES(?,'site.uploads',?,'complete',CURRENT_TIMESTAMP,?)`, uuid.NewString(), item.ID, s.request); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SetMemory(item site.Site, n int64) error {
	if err := item.ValidateMemory(n); err != nil {
		return err
	}
	if item.Candidate.Open() {
		return errors.New("resolve pending candidate first")
	}
	if err := s.Upgrade(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, "UPDATE environments SET memory_mib=? WHERE id=?", n, item.ID); err != nil {
		return err
	}
	if s.request != "" {
		if err = change(tx, `INSERT INTO jobs(id,operation,target,step,finished_at,request_id) VALUES(?,'site.memory',?,'complete',CURRENT_TIMESTAMP,?)`, uuid.NewString(), item.ID, s.request); err != nil {
			return err
		}
	}
	return tx.Commit()
}
