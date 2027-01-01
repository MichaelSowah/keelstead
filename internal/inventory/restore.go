// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

const restoreVersion = 22
const restoreSchema = `CREATE TABLE restored_sites(
 site_id TEXT PRIMARY KEY REFERENCES sites(id), original_domain TEXT NOT NULL,
 source_server TEXT NOT NULL, backup_id TEXT NOT NULL
) STRICT;
CREATE TABLE suspended_processes AS SELECT * FROM processes WHERE 0;
PRAGMA user_version=22;`

// Check current names and names retained for future public cutover. A
// retired site's history cannot acquire a route and remains recoverable.
func (s *Store) CheckManagementNames() error {
	v, err := s.schemaVersion()
	if err != nil || v < 2 {
		return err
	}
	private := "0"
	if v >= SetupSchemaVersion {
		private = "EXISTS(SELECT 1 FROM private_sites p WHERE p.site_id=sites.id)"
	}
	query := `SELECT domain,` + private + ` FROM sites WHERE domain NOT LIKE '@%'`
	if v >= restoreVersion {
		// Cutover checks an original name again before it uses it.
		query += ` UNION ALL SELECT r.original_domain,r.original_domain GLOB 'site-*.localhost' FROM restored_sites r JOIN sites s ON s.id=r.site_id WHERE s.domain NOT LIKE '@%'`
	}
	if v >= RoutingSchemaVersion {
		query += ` UNION ALL SELECT n.name,0 FROM site_names n JOIN sites s ON s.id=n.site_id WHERE s.domain NOT LIKE '@%'`
	}
	rows, err := s.db.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var private bool
		if err = rows.Scan(&name, &private); err != nil {
			return err
		}
		if err = checkName(name, private); err != nil {
			return err
		}
	}
	return rows.Err()
}

// checkName keeps preview addresses and private sites together.
func checkName(name string, private bool) error {
	if !private {
		return site.CheckCustomerDomain(name)
	}
	if !site.PreviewHost(name) {
		return errors.New("a private site needs a preview address")
	}
	return nil
}

func (s *Store) CheckSnapshot() error {
	if err := s.checkPurgeIdle(""); err != nil {
		return err
	}
	var quick string
	if err := s.db.QueryRow("PRAGMA quick_check").Scan(&quick); err != nil || quick != "ok" {
		return errors.New("invalid inventory snapshot")
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM pragma_foreign_key_check").Scan(&n); err != nil || n != 0 {
		return errors.New("invalid inventory references")
	}
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	if err = CheckVisitors(context.Background(), inspect.Queries(s.db), v); err != nil {
		return err
	}
	if err := s.db.QueryRow("SELECT count(*) FROM jobs WHERE finished_at IS NULL").Scan(&n); err != nil || n != 0 {
		return errors.New("incomplete jobs in snapshot")
	}
	return nil
}

// Rebind runs only on an unpublished copy. Keep application and release IDs,
// replace server trust, and suspend every process. The databases keep their
// passwords, because the new server takes the place of the old one.
// Old migrations retain their name reservations and opaque fingerprints.
func (s *Store) Rebind(target Server, version int, oldKey, newKey []byte, backupID string) error {
	if err := s.CheckManagementNames(); err != nil {
		return err
	}
	src, err := s.Server()
	if err != nil {
		return err
	}
	if target.ID == src.ID || target.Step != "complete" || src.Step != "complete" || target.Architecture != src.Architecture || target.OS != src.OS {
		return errors.New("expected a different initialized host on the source platform")
	}
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = upgradeRecovery(tx, v); err != nil {
		return err
	}
	if err = rekey(tx, src.ID, target.ID, version, oldKey, newKey); err != nil {
		return err
	}
	if _, err = tx.Exec("PRAGMA defer_foreign_keys=ON"); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'init',?,'complete',CURRENT_TIMESTAMP)`, target.Job, target.ID); err != nil {
		return err
	}
	if err = change(tx, `UPDATE server SET id=?,init_job=?,recipient=?,recovery_dir=? WHERE id=? AND pending_export IS NULL`, target.ID, target.Job, target.Recipient, target.RecoveryDir, src.ID); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE sites SET server_id=? WHERE server_id=?", target.ID, src.ID); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT OR IGNORE INTO restored_sites SELECT id,domain,?,? FROM sites`, src.ID, backupID); err != nil {
		return err
	}
	if err = suspendProcesses(tx, v); err != nil {
		return err
	}
	if err = suspendRouting(tx, v); err != nil {
		return err
	}
	if err = suspendFiles(tx, v); err != nil {
		return err
	}
	if err = suspendCI(tx, v); err != nil {
		return err
	}
	if err = suspendProtection(tx, v); err != nil {
		return err
	}
	if err = suspendServer(tx, v); err != nil {
		return err
	}
	// A private site keeps its address. Nobody else can reach it there, and
	// only the tunnel decides which server a browser asks.
	private := "0"
	if v >= SetupSchemaVersion {
		private = "EXISTS(SELECT 1 FROM private_sites p WHERE p.site_id=sites.id)"
	}
	if _, err = tx.Exec(`UPDATE sites SET domain=id||'.restore.test' WHERE domain NOT LIKE '@%' AND domain NOT LIKE '%.test' AND NOT ` + private + `;
 UPDATE route_changes SET mode='local' WHERE committed=1 AND revision=(SELECT active_revision FROM site_policies WHERE site_id=route_changes.site_id);`); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'host.restore',?,'complete',CURRENT_TIMESTAMP)`, uuid.NewString(), backupID); err != nil {
		return err
	}
	return tx.Commit()
}

// suspendRouting turns off what would act on another server before anyone has
// looked. Other names and imported certificates wait until the site has its real
// name again, and saved commands and scheduled jobs until a password confirms
// them.
func suspendRouting(tx *sql.Tx, version int) error {
	if version < RoutingSchemaVersion {
		return nil
	}
	jobs, err := cronRows(tx, "")
	for _, j := range jobs {
		if _, _, e := j.Valid(); e != nil {
			err = errors.Join(errCronBackup, e)
		}
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE site_names SET enabled=0; UPDATE certificates SET state='new' WHERE state='active';
 UPDATE command_sets SET approved=0;
 UPDATE cron_jobs SET enabled=0,approved=0; DELETE FROM cron_pauses;
 UPDATE routing_versions SET document=json_remove(document,'$.clear.approved') WHERE json_extract(document,'$.clear.approved') IS NOT NULL;`)
	return err
}

// suspendFiles forgets what exists only on the old server: files that wait, and
// where the folders of each version are. The saved commands that create files need
// their password again before a new version gets them. Those of the version that
// is restored do not: they belong to it like its code, which runs anyway, whoever
// restores has the key of the backup, and its folders must be made again here.
func suspendFiles(tx *sql.Tx, version int) error {
	if version < FilesSchemaVersion {
		return nil
	}
	_, err := tx.Exec("UPDATE file_command_sets SET approved=0; DELETE FROM prepared_files; DELETE FROM file_command_runs; UPDATE release_files SET key='',contents=''")
	if err == nil && version >= AppsSchemaVersion {
		_, err = tx.Exec("UPDATE release_image SET key='',contents=''")
	}
	return err
}

func rekey(tx *sql.Tx, source, target string, version int, oldKey, newKey []byte) error {
	credentials, err := credentialScopes(tx)
	if err != nil {
		return err
	}
	rows, err := tx.Query("SELECT site,environment,name,key_version,nonce,ciphertext FROM secrets")
	if err != nil {
		return err
	}
	defer rows.Close()
	records := map[vault.Scope]vault.Record{}
	for rows.Next() {
		var sc vault.Scope
		var r vault.Record
		if err = rows.Scan(&sc.Site, &sc.Environment, &sc.Name, &r.Version, &r.Nonce, &r.Ciphertext); err != nil {
			return err
		}
		b, e := vault.Open(oldKey, sc, r)
		if e != nil {
			return errors.New("cannot authenticate retained record")
		}
		if sc.Site == "@host" && !credentials[sc] {
			if sc != Proof(source) || string(b) != source {
				return errors.New("unexpected host proof")
			}
			sc = Proof(target)
			b = []byte(target)
		}
		r, e = vault.SealVersion(newKey, sc, b, version)
		clear(b)
		if e != nil {
			return e
		}
		records[sc] = r
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM secrets"); err != nil {
		return err
	}
	for sc, r := range records {
		if err = put(tx, sc, r); err != nil {
			return err
		}
	}
	return nil
}

// credentialScopes are the only reserved records besides the host proof.
func credentialScopes(tx *sql.Tx) (map[vault.Scope]bool, error) {
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v < ServingSchemaVersion {
		return nil, err
	}
	query := "SELECT id,0 FROM credentials"
	if v >= FilesSchemaVersion {
		query += " UNION ALL SELECT id,1 FROM access_secrets"
	}
	rows, err := tx.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	scopes := map[vault.Scope]bool{}
	for rows.Next() {
		var id string
		var access bool
		if err = rows.Scan(&id, &access); err != nil {
			return nil, err
		}
		if access {
			scopes[AccessScope(id)] = true
		} else {
			scopes[CredentialScope(id)] = true
		}
	}
	if err = rows.Err(); err != nil || v < ServerSchemaVersion {
		return scopes, err
	}
	scopes[PanelScope()], scopes[MessageScope("email")], scopes[MessageScope("slack")] = true, true, true
	places, err := tx.Query("SELECT id FROM destinations")
	if err != nil {
		return nil, err
	}
	defer places.Close()
	for places.Next() {
		var id string
		if err = places.Scan(&id); err != nil {
			return nil, err
		}
		scopes[DestinationScope(id)] = true
	}
	return scopes, places.Err()
}

func (s *Store) RestoreBinding(item site.Site, c site.Candidate) error {
	if !item.Recovery || item.Active.ID != c.ID || !item.Active.SameCode(c) || c.ImageID == "" || c.ContainerID == "" || c.Port == 0 {
		return errors.New("invalid recovery binding")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, "UPDATE candidates SET container_id=?,port=? WHERE job_id=? AND site_id=?", c.ContainerID, c.Port, c.ID, item.ID); err != nil {
		return err
	}
	if err = change(tx, "UPDATE local_images SET image_id=? WHERE job_id=?", c.ImageID, c.ID); err != nil {
		return err
	}
	if c.HasContents() {
		if _, err = c.SavedContents(); err != nil {
			return err
		}
		table := "release_files"
		if c.Listed() {
			table = "release_image"
		}
		if err = change(tx, "UPDATE "+table+" SET key=?,contents=? WHERE job_id=?", c.Tree.Key, c.Tree.Contents, c.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) CutoverTarget(item site.Site) (site.Site, error) {
	if item.Private {
		return site.Site{}, site.ErrPrivate
	}
	if !item.Recovery || item.EnvironmentName != "production" || item.Mode != "local" || item.Revision == 0 || !item.Direct() && !item.Stopped {
		return site.Site{}, errors.New("expected a recovered production site; stop the web container first")
	}
	var original string
	err := s.db.QueryRow(`SELECT original_domain FROM restored_sites WHERE site_id=? AND NOT EXISTS(SELECT 1 FROM sites WHERE domain=original_domain)`, item.ID).Scan(&original)
	if err == nil {
		var other bool
		if other, err = s.otherName(original); err == nil && other {
			err = site.ErrConflict
		}
	}
	if err != nil {
		return site.Site{}, errors.New("original production hostname unavailable")
	}
	item.Stopped = false
	item.Recovery = false
	if err := site.CheckCustomerDomain(original); err != nil {
		return site.Site{}, err
	}
	item.Domain = original
	item.Mode = "public"
	return item, item.Spec.Validate()
}

// RestoredName returns the public name a recovered site returns to at
// cutover and whether another site holds that name now.
func (s *Store) RestoredName(id string) (name string, taken bool, err error) {
	err = s.db.QueryRow(`SELECT original_domain,EXISTS(SELECT 1 FROM sites WHERE domain=original_domain)
 FROM restored_sites WHERE site_id=?`, id).Scan(&name, &taken)
	if err == nil && !taken {
		taken, err = s.otherName(name)
	}
	return
}

// otherName reports whether a site uses this name beside its main one,
// or has it in a certificate.
func (s *Store) otherName(name string) (taken bool, err error) {
	v, err := s.schemaVersion()
	if err != nil || v < RoutingSchemaVersion {
		return false, err
	}
	return nameTaken(s.db, name, "")
}

func (s *Store) BeginCutover(item site.Site) (site.Candidate, error) {
	if _, err := s.CutoverTarget(item); err != nil {
		return site.Candidate{}, err
	}
	return s.beginCandidate(item, item.Active.Release(), item.Revision, "", "", cutoverOp, nil)
}

func upgradeRecovery(tx *sql.Tx, v int) error {
	var err error
	if err = upgrade(tx, v); err != nil {
		return err
	}
	for _, step := range []struct {
		version int
		schema  string
	}{{cloneVersion, cloneSchema}, {stagingVersion, stagingSchema}, {promotionVersion, promotionSchema}, {processVersion, processSchema}, {schedulerVersion, schedulerSchema}, {restoreVersion, restoreSchema}} {
		if v < step.version {
			if _, err = tx.Exec(step.schema); err != nil {
				return err
			}
		}
	}

	return nil
}

func (s *Store) MarkRecovered(item site.Site, source site.Site, backupID string) error {
	// The copy is private from its first record. See RegisterPrivate.
	if item.Private != source.Private {
		return errors.New("a private site must be restored as a private site")
	}
	for _, name := range []string{item.Domain, source.Domain} {
		if err := checkName(name, source.Private); err != nil {
			return err
		}
	}
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = upgradeRecovery(tx, v); err != nil {
		return err
	}
	if err = change(tx, "INSERT INTO restored_sites(site_id,original_domain,source_server,backup_id) VALUES(?,?,?,?)", item.ID, source.Domain, source.ServerID, backupID); err != nil {
		return err
	}
	if v >= ServerSchemaVersion {
		// Only on the server of the original does its ID mean anything.
		if _, err = tx.Exec("INSERT INTO restored_from(site_id,original) SELECT ?,? FROM server WHERE id=?", item.ID, source.ID, source.ServerID); err != nil {
			return err
		}
	}
	if err = change(tx, "INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.restore',?,'complete',CURRENT_TIMESTAMP)", uuid.NewString(), item.ID); err != nil {
		return err
	}
	return tx.Commit()
}
