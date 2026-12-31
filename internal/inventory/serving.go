// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

const ServingSchemaVersion = 31

// A credential belongs to the server and serves every site whose image is at
// its registry and path. An empty path means the whole registry. The token is
// in secrets under CredentialScope, never here. The result of the last check
// is one word, so that an answer of a registry can never be kept.
//
// A release without a row in release_serving, and a site without a row in
// site_limits, has what every site had before this schema. The upgrade fills
// nothing in. A NULL in release_serving says that the value is not known: a
// site without a container has no port, and nobody wrote down the limits of a
// release that started before this schema.
const servingSchema = `
CREATE TABLE credentials(
 id TEXT PRIMARY KEY,
 registry TEXT NOT NULL CHECK(length(registry) BETWEEN 1 AND 255),
 path TEXT NOT NULL CHECK(length(path)<=255),
 username TEXT NOT NULL CHECK(length(username) BETWEEN 1 AND 255),
 created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 changed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
 checked_at TEXT,
 result TEXT CHECK(length(result) BETWEEN 1 AND 64 AND result NOT GLOB '*[^a-z_]*'),
 UNIQUE(registry,path), CHECK((checked_at IS NULL)=(result IS NULL))
) STRICT;
CREATE TABLE release_serving(
 job_id TEXT PRIMARY KEY REFERENCES candidates(job_id),
 port INTEGER CHECK(port BETWEEN 1 AND 65535),
 health TEXT NOT NULL CHECK(health GLOB '/*' AND length(health)<=1024),
 memory_mib INTEGER CHECK(memory_mib BETWEEN 128 AND 65536),
 grace_seconds INTEGER CHECK(grace_seconds BETWEEN 1 AND 60)
) STRICT;
CREATE TABLE site_limits(
 site_id TEXT PRIMARY KEY REFERENCES sites(id),
 grace_seconds INTEGER NOT NULL CHECK(grace_seconds BETWEEN 1 AND 60)
) STRICT;
PRAGMA user_version=31;`

// UpgradeServingSchema runs under the same admission as schema 27.
func (s *Store) UpgradeServingSchema(ctx context.Context, archive string) error {
	return s.upgradeAdditive(ctx, ServingSchemaVersion, archive, nil)
}

// CredentialScope is where the token of a credential is sealed. It carries
// the ID of the credential and not of the server, so a change of the host key
// does not have to rename it. No setting of a site can have this scope.
func CredentialScope(id string) vault.Scope {
	return vault.Scope{Site: "@host", Environment: id, Name: "registry"}
}

// AccessScope is the same for an access secret of GitHub or a Composer host.
func AccessScope(id string) vault.Scope {
	return vault.Scope{Site: "@host", Environment: id, Name: "files"}
}

// RuntimeOp is a change of the port, health path or limits of a running site.
const RuntimeOp = "site.runtime"

// ServingReady reports whether this inventory can save a port, a health path
// or a grace period for one version.
func (s *Store) ServingReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= ServingSchemaVersion, err
}

// serve completes the values of a new version. An older inventory has nowhere
// to write them, so it refuses any that differ from the site's.
func (s *Store) serve(item site.Site, v site.Serving) (site.Serving, error) {
	if err := item.ValidateServing(v); err != nil {
		return v, err
	}
	ready, err := s.ServingReady()
	if err != nil {
		return v, err
	}
	next := item.Serve(v)
	if !ready {
		if next != item.Serve(site.Serving{}) {
			return v, site.ServingUpgrade
		}
		return site.Serving{}, nil
	}
	return next, nil
}

func saveServing(tx *sql.Tx, id string, v site.Serving) error {
	if v.Health == "" {
		return nil
	}
	return change(tx, "INSERT INTO release_serving(job_id,port,health,memory_mib,grace_seconds) VALUES(?,NULLIF(?,0),?,NULLIF(?,0),NULLIF(?,0))",
		id, v.Port, v.Health, v.MemoryMiB, v.GraceSeconds)
}

func (s *Store) loadServing(item site.Site, c *site.Candidate) error {
	ready, err := s.ServingReady()
	if err != nil || !ready || c.ID == "" {
		return err
	}
	v := &c.Serving
	err = s.db.QueryRow("SELECT COALESCE(port,0),health,COALESCE(memory_mib,0),COALESCE(grace_seconds,0) FROM release_serving WHERE job_id=?", c.ID).
		Scan(&v.Port, &v.Health, &v.MemoryMiB, &v.GraceSeconds)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil && (item.Container() != (v.Port != 0) || item.As(*c).Spec.Validate() != nil) {
		return errors.New("invalid record of a release's port and health path")
	}
	return err
}

// commitServing gives the site the values of the version that is online from
// now on. The first change also writes down the old values for every version
// that has none, or a rollback would look for an old version on the new port.
// Its limits stay unknown.
func commitServing(tx *sql.Tx, id, candidate string) error {
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v < ServingSchemaVersion {
		return err
	}
	var moved bool
	var memory, grace int64
	err := tx.QueryRow(`SELECT r.port IS NOT s.port OR r.health<>s.health,COALESCE(r.memory_mib,0),COALESCE(r.grace_seconds,0)
 FROM release_serving r JOIN candidates c ON c.job_id=r.job_id JOIN sites s ON s.id=c.site_id WHERE r.job_id=? AND s.id=?`, candidate, id).Scan(&moved, &memory, &grace)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // Prepared before the upgrade, with the values of the site.
	}
	if err != nil {
		return err
	}
	if moved {
		if _, err = tx.Exec(`INSERT INTO release_serving(job_id,port,health) SELECT c.job_id,s.port,s.health
 FROM candidates c JOIN sites s ON s.id=c.site_id WHERE s.id=? AND NOT EXISTS(SELECT 1 FROM release_serving r WHERE r.job_id=c.job_id)`, id); err != nil {
			return err
		}
		if err = change(tx, `UPDATE sites SET port=r.port,health=r.health FROM release_serving r WHERE r.job_id=? AND sites.id=?`, candidate, id); err != nil {
			return err
		}
	}
	return saveLimits(tx, id, memory, grace)
}

// saveLimits leaves out a value that is 0 or already the site's.
func saveLimits(tx *sql.Tx, id string, memory, grace int64) error {
	if memory != 0 {
		if _, err := tx.Exec("UPDATE environments SET memory_mib=?1 WHERE id=?2 AND memory_mib<>?1", memory, id); err != nil {
			return err
		}
	}
	if grace == 0 {
		return nil
	}
	// No row is the default. Do not write one down that nobody chose.
	_, err := tx.Exec(`INSERT INTO site_limits(site_id,grace_seconds) SELECT ?1,?2 WHERE ?2<>?3 OR EXISTS(SELECT 1 FROM site_limits WHERE site_id=?1)
 ON CONFLICT(site_id) DO UPDATE SET grace_seconds=excluded.grace_seconds`, id, grace, (site.Site{}).GraceLimit())
	return err
}

// SaveLimits keeps memory and grace period for the next start of the site.
// Before its first version is online, the port and health path can wait too:
// nobody uses the old ones.
func (s *Store) SaveLimits(item site.Site, v site.Serving) error {
	answers := v.Port != 0 || v.Health != ""
	if answers && item.Revision > 0 || v == (site.Serving{}) || !item.Container() {
		return errors.New("on a running site only memory and grace period can wait for the next restart, a port or health path needs --restart")
	}
	if item.Candidate.Open() {
		return errors.New("resolve pending candidate first")
	}
	if err := item.ValidateServing(v); err != nil {
		return err
	}
	ready, err := s.ServingReady()
	if err != nil {
		return err
	}
	if !ready {
		return site.ServingUpgrade
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = saveLimits(tx, item.ID, v.MemoryMiB, int64(v.GraceSeconds)); err != nil {
		return err
	}
	if answers {
		if err = moveFirst(tx, item, v); err != nil {
			return err
		}
	}
	job := uuid.NewString()
	if _, err = tx.Exec("INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,?,?,'complete',CURRENT_TIMESTAMP)", job, RuntimeOp+".save", item.ID); err != nil {
		return err
	}
	if err = s.linkJob(tx, job); err != nil {
		return err
	}
	return tx.Commit()
}

// MoveFirst corrects where the first version of a site will answer.
func (s *Store) MoveFirst(item site.Site, v site.Serving) error {
	if err := item.ValidateServing(v); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = moveFirst(tx, item, v); err != nil {
		return err
	}
	return tx.Commit()
}

func moveFirst(tx *sql.Tx, item site.Site, v site.Serving) error {
	next := item.Serve(v)
	return change(tx, `UPDATE sites SET port=NULLIF(?,0),health=? WHERE id=? AND EXISTS(SELECT 1 FROM site_policies WHERE site_id=sites.id AND active_revision=0)`, next.Port, next.Health, item.ID)
}

// BeginRuntime repeats the running version with other values. Nothing is
// saved for the site before CommitRoute.
func (s *Store) BeginRuntime(item site.Site, v site.Serving) (site.Candidate, error) {
	if ready, err := s.ServingReady(); err != nil || !ready {
		return site.Candidate{}, errors.Join(err, site.ServingUpgrade)
	}
	if item.Revision == 0 || item.Stopped {
		return site.Candidate{}, errors.New("expected a running site")
	}
	if item.Direct() {
		c := item.Active
		c.Serving = v
		if item.Type == "proxy" {
			c.Digest = c.ForwardDigest(item.As(c).Health)
		}
		return s.stageArtifact(item, c, RuntimeOp, nil)
	}
	r := item.Active.Release()
	r.Serving = v
	return s.beginCandidate(item, r, item.Revision, "", "", RuntimeOp, nil)
}

// BeginPHP repeats the running version from files with other settings of PHP,
// as PHPSettings.Encode writes them. The files stay the same.
func (s *Store) BeginPHP(item site.Site, settings string) (site.Candidate, error) {
	if item.Revision == 0 || item.Stopped {
		return site.Candidate{}, errors.New("expected a running site")
	}
	if !item.Active.FromFiles() {
		return site.Candidate{}, site.PHPImage
	}
	if settings == "" {
		return site.Candidate{}, errors.New("missing PHP settings")
	}
	r := item.Active.Release()
	r.Tree.PHP = settings
	return s.beginCandidate(item, r, item.Revision, "", "", RuntimeOp, nil)
}

// RuntimeOutcome reads from the journal how such a change ended. An empty
// state means that the new version is online and cleanup is still open.
func (s *Store) RuntimeOutcome(id string) (state, result string, err error) {
	jobs, err := s.RequestJobs(id)
	if err != nil {
		return "", "", err
	}
	if len(jobs) == 1 && jobs[0].Operation == RuntimeOp+".save" {
		return "succeeded", "complete", nil
	}
	return s.switchOutcome(id, jobs, RuntimeOp, RestartFailed)
}

const readinessFailure = "readiness failed"

// ReadinessFailure is the record of a health page that did not answer HTTP
// 200. The status is 0 without any answer.
func ReadinessFailure(status int) string {
	if status == 0 {
		return readinessFailure
	}
	return fmt.Sprintf(readinessFailure+": HTTP %d", status)
}

const pathFailure = "folder needed"

// PathFailure is the record of a version that failed because of one folder. The
// path can be empty.
func PathFailure(code, path string) string { return pathFailure + " (" + code + "): " + path }

// FailedPath is that folder for the last version of a request, or empty.
func (s *Store) FailedPath(id string) (path string, err error) {
	var text string
	err = s.db.QueryRow(`SELECT COALESCE(c.failure,'') FROM candidates c JOIN jobs j ON j.id=c.job_id WHERE j.request_id=? ORDER BY j.rowid DESC LIMIT 1`, id).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if _, rest, found := strings.Cut(text, pathFailure+" ("); found {
		_, path, _ = strings.Cut(rest, "): ")
	}
	return path, err
}

// SaveFailure notes why a version that waits is about to be removed.
func (s *Store) SaveFailure(c site.Candidate, text string) error {
	res, err := s.db.Exec("UPDATE candidates SET failure=? WHERE job_id=?", text, c.ID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(errors.New("missing candidate"), err)
	}
	return nil
}

// Answered is what the health page of the last version of a request said, or 0.
func (s *Store) Answered(id string) (status int, err error) {
	var text string
	err = s.db.QueryRow(`SELECT COALESCE(c.failure,'') FROM candidates c JOIN jobs j ON j.id=c.job_id WHERE j.request_id=? ORDER BY j.rowid DESC LIMIT 1`, id).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if _, e := fmt.Sscanf(text, readinessFailure+": HTTP %d", &status); e != nil || ReadinessFailure(status) != text || status < 100 || status > 999 {
		status = 0
	}
	return status, err
}

// Tried returns what the last private version of a request was given. It is
// empty if the request made none, or on an older inventory.
func (s *Store) Tried(id string) (v site.Serving, err error) {
	if ready, e := s.ServingReady(); e != nil || !ready {
		return v, e
	}
	err = s.db.QueryRow(`SELECT COALESCE(r.port,0),r.health,COALESCE(r.memory_mib,0),COALESCE(r.grace_seconds,0) FROM release_serving r
 JOIN jobs j ON j.id=r.job_id WHERE j.request_id=? ORDER BY j.rowid DESC LIMIT 1`, id).Scan(&v.Port, &v.Health, &v.MemoryMiB, &v.GraceSeconds)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}
