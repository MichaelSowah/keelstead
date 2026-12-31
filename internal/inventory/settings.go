// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

const settingsSchema = `ALTER TABLE sites ADD COLUMN config INTEGER NOT NULL DEFAULT 0;
ALTER TABLE candidates ADD COLUMN config INTEGER NOT NULL DEFAULT 0;
CREATE TABLE settings (
 site_id TEXT NOT NULL REFERENCES sites(id), revision INTEGER NOT NULL,
 name TEXT NOT NULL, secret INTEGER NOT NULL, removed INTEGER NOT NULL,
 PRIMARY KEY(site_id,name,revision)
) STRICT;
PRAGMA user_version=7;`

func (s *Store) Upgrade() error {
	v, err := s.schemaVersion()
	if err != nil || v >= deploymentVersion {
		return err
	}
	if v < 2 {
		return errors.New("site required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = upgrade(tx, v); err != nil {
		return err
	}
	return tx.Commit()
}

func scope(item site.Site, name string, revision int64) vault.Scope {
	return vault.Scope{Site: item.ID, Environment: item.EnvironmentName, Name: "env/" + strconv.FormatInt(revision, 10) + "/" + name}
}

// Metadata reads never decrypt a value. Each revision only stores changes.
func (s *Store) Settings(item site.Site, rev int64, key []byte) (map[string]site.Setting, error) {
	return s.settings(item, rev, key, func(site.Setting) bool { return true })
}

// ShownSettings decrypts only the values that a developer may read again, and
// the links to a database, which are not values.
func (s *Store) ShownSettings(item site.Site, rev int64, key []byte) (map[string]site.Setting, error) {
	return s.settings(item, rev, key, func(v site.Setting) bool { return v.Visible })
}

// showSetting records in the same write that a new value may be read again. On
// a secret the record says that it is a link.
func showSetting(tx *sql.Tx, item site.Site, name string, rev int64, v site.Setting) error {
	if v.Unset || v.Link == "" && (!v.Visible || v.Secret) {
		return nil
	}
	var schema int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&schema); err != nil || schema < DatabasesSchemaVersion {
		return err
	}
	_, err := tx.Exec("INSERT INTO visible_settings(site_id,name,revision) VALUES(?,?,?)", item.ID, name, rev)
	return err
}

// SettingChange is the revision that last set or removed one setting. It is 0
// for a name that was never used.
func (s *Store) SettingChange(item site.Site, name string) (rev int64, err error) {
	err = s.db.QueryRow("SELECT coalesce(max(revision),0) FROM settings WHERE site_id=? AND name=?", item.ID, name).Scan(&rev)
	return
}

func (s *Store) settings(item site.Site, rev int64, key []byte, read func(site.Setting) bool) (map[string]site.Setting, error) {
	values := map[string]site.Setting{}
	if rev == 0 {
		return values, nil
	}
	schema, err := s.schemaVersion()
	if err != nil {
		return nil, err
	}
	visible := "0"
	if schema >= DatabasesSchemaVersion {
		visible = "EXISTS(SELECT 1 FROM visible_settings v WHERE v.site_id=settings.site_id AND v.name=settings.name AND v.revision=settings.revision)"
	}
	rows, err := s.db.Query(`SELECT name,secret,revision,removed,`+visible+` FROM settings
 JOIN (SELECT site_id,name,max(revision) AS revision FROM settings
 WHERE site_id=? AND revision<=? GROUP BY site_id,name) USING(site_id,name,revision)`, item.ID, rev)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := map[string]int64{}
	for rows.Next() {
		var name string
		var version int64
		var secret, removed, visible bool
		if err = rows.Scan(&name, &secret, &version, &removed, &visible); err != nil {
			return nil, err
		}
		if !removed {
			values[name] = site.Setting{Secret: secret, Visible: visible}
			versions[name] = version
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if key != nil {
		for name, v := range values {
			if !read(v) {
				continue
			}
			data, err := s.environmentSecret(key, scope(item, name, versions[name]))
			if err != nil {
				return nil, errors.New("cannot decrypt application settings")
			}
			values[name] = v.Unseal(data)
		}
	}
	return values, nil
}

func (s *Store) ChangeSettings(item site.Site, key []byte, batch map[string]site.Setting) (int64, error) {
	return s.changeSettings(item, key, batch, nil)
}

// A finished job of this name, committed with the change itself, proves that
// the request also asked for a restart.
const saveRestartOp = "site.env.restart"

// RestartFailed is the result of a saved change the site could not start with.
const RestartFailed = "restart_failed"

// SaveForRestart saves a change that a restart in the same request follows.
func (s *Store) SaveForRestart(item site.Site, key []byte, batch map[string]site.Setting) error {
	_, err := s.changeSettings(item, key, batch, func(tx *sql.Tx) error {
		job := uuid.NewString()
		if _, err := tx.Exec("INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,?,?,'requested',CURRENT_TIMESTAMP)", job, saveRestartOp, item.ID); err != nil {
			return err
		}
		return s.linkJob(tx, job)
	})
	return err
}

// SaveSteps is what one request to change a variable achieved.
type SaveSteps struct {
	Saved, Restart bool
	Revision       int64
}

func (s *Store) SaveSteps(id string) (v SaveSteps, err error) {
	state, _, err := s.RequestOutcome(id)
	if err != nil || state == "" {
		return v, err
	}
	jobs, err := s.RequestJobs(id)
	if err != nil {
		return v, err
	}
	for _, j := range jobs {
		v.Saved = v.Saved || j.Operation == "site.env"
		v.Restart = v.Restart || j.Operation == saveRestartOp
	}
	v.Revision, err = s.RequestRevision(id)
	return v, err
}

// SaveOutcome reads what a request achieved that had to save and restart. An
// empty state means that it never saved anything, or was not to restart.
func (s *Store) SaveOutcome(id string) (state, result string, err error) {
	v, err := s.SaveSteps(id)
	if err != nil || !v.Restart {
		return "", "", err
	}
	jobs, err := s.RequestJobs(id)
	if err != nil {
		return "", "", err
	}
	for _, j := range jobs {
		if v.Revision > 0 || j.Open() || j.Operation == "site.private" && j.Step == "ready" {
			return "review", "interrupted request: inspect journal and site state", nil
		}
	}
	return "failed", RestartFailed, nil
}

// RestartOnly reports whether a private release was made by a request that
// saved a variable, or changed the application's password, and restarted. It
// never waits for an operator. That of another restart or of a rollback does if
// the switch was refused, but not if the request never ended.
func (s *Store) RestartOnly(candidate string) (bool, error) {
	v, err := s.schemaVersion()
	if err != nil || v < 23 {
		return false, err
	}
	var only bool
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM jobs c JOIN jobs m ON m.request_id=c.request_id AND m.operation IN (?1,'database.user') WHERE c.id=?2)"+
		" OR EXISTS(SELECT 1 FROM jobs c JOIN request_journal r ON r.id=c.request_id WHERE c.id=?2 AND r.state='started' AND r.operation IN ('restart','rollback'))", saveRestartOp, candidate).Scan(&only)
	return only, err
}

// ChangedSettings names the variables that differ between two configurations.
func (s *Store) ChangedSettings(item site.Site, from, to int64) ([]string, error) {
	from, to = min(from, to), max(from, to)
	if from == to {
		return nil, nil
	}
	before, err := s.Settings(item, from, nil)
	if err != nil {
		return nil, err
	}
	after, err := s.Settings(item, to, nil)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query("SELECT DISTINCT name FROM settings WHERE site_id=? AND revision>? AND revision<=? ORDER BY name", item.ID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		_, was := before[name]
		if _, is := after[name]; was || is {
			names = append(names, name)
		}
	}
	return names, rows.Err()
}

func (s *Store) changeSettings(item site.Site, key []byte, batch map[string]site.Setting, with func(*sql.Tx) error) (int64, error) {
	if item.Candidate.Open() {
		return 0, errors.New("resolve the private candidate before changing settings")
	}
	if err := site.ValidateChanges(batch); err != nil {
		return 0, err
	}
	if err := item.CheckIntegrations(batch); err != nil {
		return 0, err
	}
	for name, v := range batch {
		if !v.Unset && item.Reserves(item.Active, name) {
			return 0, site.SettingTaken(name)
		}
		if err := item.TakesVariables(item.Active, []string{name + "=" + v.Value}); !v.Unset && err != nil {
			return 0, err
		}
	}
	existing, err := s.Settings(item, item.Config, key)
	if err != nil {
		return 0, err
	}
	for k, v := range batch {
		prior, found := existing[k]
		if v.Unset {
			if !found {
				return 0, errors.New("setting does not exist")
			}
			delete(existing, k)
		} else {
			if prior.Secret && !v.Secret {
				return 0, errors.New("use --secret to replace a secret")
			}
			existing[k] = v
		}
	}
	if len(existing) > 0 {
		if err = site.ValidateChanges(existing); err != nil {
			return 0, err
		}
	}
	if err = s.Upgrade(); err != nil {
		return 0, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rev := item.Config + 1
	if err = change(tx, "UPDATE sites SET config=? WHERE id=? AND config=?", rev, item.ID, item.Config); err != nil {
		return 0, err
	}
	for name, v := range batch {
		if !v.Unset {
			sc := scope(item, name, rev)
			record, e := seal(tx, key, sc, v.Sealed())
			if e != nil {
				return 0, e
			}
			if e = put(tx, sc, record); e != nil {
				return 0, e
			}
		}
		if _, err = tx.Exec("INSERT INTO settings(site_id,revision,name,secret,removed) VALUES(?,?,?,?,?)", item.ID, rev, name, v.Secret, v.Unset); err != nil {
			return 0, err
		}
		if err = showSetting(tx, item, name, rev, v); err != nil {
			return 0, err
		}
	}
	job := uuid.NewString()
	if _, err = tx.Exec("INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.env',?,?,CURRENT_TIMESTAMP)", job, item.ID, fmt.Sprintf("revision-%d", rev)); err != nil {
		return 0, err
	}
	if err = s.linkJob(tx, job); err != nil {
		return 0, err
	}
	if with != nil {
		if err = with(tx); err != nil {
			return 0, err
		}
	}
	return rev, tx.Commit()
}
