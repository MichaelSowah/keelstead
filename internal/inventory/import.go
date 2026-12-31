// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
	"slices"
	"strings"
)

// Import only typed environment data. Never execute SQL or restore host
// tables from a site archive. Fresh identities get new secret scopes.
type siteRecords struct {
	Secrets []struct {
		Site, Environment, Name string
		Version                 int `json:"key_version"`
		Nonce, Ciphertext       []byte
	}
	Settings []struct {
		Site            string `json:"site_id"`
		Name            string
		Revision        int64
		Secret, Removed int
	}
	Visible []struct {
		Site     string `json:"site_id"`
		Name     string
		Revision int64
	} `json:"visible_settings"`
	Jobs []struct {
		ID, Target, Step string
		Review           *string `json:"review"`
	} `json:"migration_jobs"`
	Migrations []struct {
		ID          string `json:"job_id"`
		Database    string `json:"database_id"`
		Environment string `json:"environment_id"`
		Name, Image string
		Fingerprint []byte
	}
	Folders []struct {
		ID     string `json:"job_id"`
		Folder string
	} `json:"migration_folders"`
	Limits []struct {
		Site  string `json:"site_id"`
		Grace int    `json:"grace_seconds"`
	} `json:"site_limits"`
	Serving []struct {
		ID     string `json:"job_id"`
		Port   *int
		Health string
		Memory *int64 `json:"memory_mib"`
		Grace  *int   `json:"grace_seconds"`
	} `json:"release_serving"`
	savedRouting
	Files []struct {
		ID    string `json:"job_id"`
		Files string `json:"files"`
	} `json:"migration_files"`
	Sources []struct {
		Site                       string `json:"site_id"`
		Repository, Branch, Folder string
	} `json:"file_sources"`
	Writable     []folderRecord  `json:"site_folders"`
	Commands     []commandRecord `json:"command_sets"`
	FileCommands []commandRecord `json:"file_command_sets"`
	Cron         []cronRecord    `json:"cron_jobs"`
	Groups       []struct {
		Site  string `json:"site_id"`
		Names string
	} `json:"package_groups"`
}

// The caller owns an unpublished inventory. Credentials for managed
// PostgreSQL are always generated separately on the destination.
func (s *Store) ImportRecords(item, source site.Site, raw, oldKey, newKey []byte) error {
	var records siteRecords
	if err := json.Unmarshal(raw, &records); err != nil {
		return err
	}
	if err := s.importRouting(item, source, records.savedRouting); err != nil {
		return err
	}
	if err := s.importClients(item, source); err != nil {
		return err
	}
	values := map[string]string{}
	for _, v := range records.Secrets {
		if v.Site != source.ID || v.Environment != source.EnvironmentName {
			return errors.New("foreign secret scope")
		}
		b, e := vault.Open(oldKey, vault.Scope{Site: v.Site, Environment: v.Environment, Name: v.Name}, vault.Record{Version: v.Version, Nonce: v.Nonce, Ciphertext: v.Ciphertext})
		if e != nil {
			return errors.New("cannot recover settings using the supplied source key")
		}
		if strings.HasPrefix(v.Name, "env/") {
			values[v.Name] = string(b)
		}
		clear(b)
	}
	active := source.Config
	if source.Revision > 0 {
		active = source.Active.Config
	}
	type saved struct {
		name     string
		revision int64
	}
	visible := map[saved]bool{}
	for _, v := range records.Visible {
		if v.Site != source.ID {
			return errors.New("foreign setting revision")
		}
		visible[saved{v.Name, v.Revision}] = true
	}
	batch := map[string]site.Setting{}
	for _, v := range records.Settings {
		if v.Site != source.ID || v.Revision < 1 || v.Revision > source.Config {
			return errors.New("foreign setting revision")
		}
		if v.Revision > active {
			continue
		}
		if v.Removed == 1 {
			delete(batch, v.Name)
			continue
		}
		value, ok := values[scope(source, v.Name, v.Revision).Name]
		if !ok {
			return errors.New("missing setting value")
		}
		batch[v.Name] = site.Setting{Secret: v.Secret == 1, Visible: visible[saved{v.Name, v.Revision}]}.Unseal([]byte(value))
	}
	if len(batch) > 0 {
		rev, e := s.ChangeSettings(item, newKey, batch)
		if e != nil {
			return e
		}
		item.Config = rev
	}
	if err := s.importLimits(item, source, records); err != nil {
		return err
	}
	if err := s.importSource(item, source, records); err != nil {
		return err
	}
	if err := s.importFolders(item, source, records.Writable); err != nil {
		return err
	}
	if err := importServing(source, records); err != nil {
		return err
	}
	if err := s.importCommands(item, source, records.Commands, records.FileCommands); err != nil {
		return err
	}
	if err := s.importCron(item, source, records.Cron); err != nil {
		return err
	}
	details := map[string]Migration{}
	for _, m := range records.Migrations {
		if m.Environment != source.ID || m.Database != source.Database.ID || m.Database == "" {
			return errors.New("foreign migration")
		}
		details[m.ID] = Migration{Name: m.Name, Image: m.Image, command: hex.EncodeToString(m.Fingerprint)}
	}
	for _, f := range records.Folders {
		m, ok := details[f.ID]
		if !ok || m.Folder != "" || f.Folder == "" {
			return errors.New("foreign migration folder")
		}
		m.Folder = f.Folder
		details[f.ID] = m
	}
	for _, f := range records.Files {
		m, ok := details[f.ID]
		if !ok || m.Files != "" || !sha.MatchString(f.Files) {
			return errors.New("foreign files of a migration")
		}
		m.Files = f.Files
		details[f.ID] = m
	}
	var history []Migration
	for _, j := range records.Jobs {
		if j.Target != source.ID {
			return errors.New("foreign migration job")
		}
		m, ok := details[j.ID]
		if !ok {
			if j.Review == nil || *j.Review != "historical" {
				return errors.New("unresolved legacy migration history")
			}
			continue
		}
		delete(details, j.ID)
		m.Step = j.Step
		if j.Review != nil {
			m.Review = *j.Review
		}
		history = append(history, m)
	}
	if len(details) > 0 {
		return errors.New("missing migration job")
	}
	return s.importHistory(item, history)
}

// The grace period belongs to the site, as its memory does. An inventory
// without the table gives the site the usual one.
func (s *Store) importLimits(item, source site.Site, records siteRecords) error {
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	for _, l := range records.Limits {
		if l.Site != source.ID {
			return errors.New("foreign site limits")
		}
		if v < ServingSchemaVersion {
			continue
		}
		if _, err = s.db.Exec("INSERT INTO site_limits(site_id,grace_seconds) VALUES(?,?)", item.ID, l.Grace); err != nil {
			return err
		}
	}
	return nil
}

// importSource keeps where the next files come from. The site needs an access
// secret of this server for a private repository: a site backup has none.
func (s *Store) importSource(item, source site.Site, records siteRecords) error {
	for _, r := range records.Groups {
		var names []string
		if r.Site != source.ID || len(records.Groups) > 1 || json.Unmarshal([]byte(r.Names), &names) != nil {
			return errors.New("foreign groups of packages")
		}
		v, err := s.schemaVersion()
		if err == nil {
			err = saveGroups(s.db, v, item.ID, names)
		}
		if err != nil {
			return err
		}
	}
	for _, r := range records.Sources {
		if r.Site != source.ID || len(records.Sources) > 1 {
			return errors.New("foreign source of the files")
		}
		ready, err := s.FilesReady()
		if err != nil {
			return err
		}
		if !ready {
			return s.TooOld(site.FilesUpgrade)
		}
		if _, err = s.db.Exec("INSERT INTO file_sources(site_id,repository,branch,folder) VALUES(?,?,?,?)", item.ID, r.Repository, r.Branch, r.Folder); err != nil {
			return err
		}
	}
	return nil
}

// importServing checks the values of the release that comes back. The copy
// gets them with its first release, on its own identity and today's limits.
// Earlier releases are not restored, so their values stay in the archive.
func importServing(source site.Site, records siteRecords) error {
	want := source.Active.Serving
	found := want == site.Serving{}
	for _, r := range records.Serving {
		v := site.Serving{Health: r.Health}
		if r.Port != nil {
			v.Port = *r.Port
		}
		if r.Memory != nil {
			v.MemoryMiB = *r.Memory
		}
		if r.Grace != nil {
			v.GraceSeconds = *r.Grace
		}
		if uuid.Validate(r.ID) != nil || source.As(site.Candidate{Serving: v}).Spec.Validate() != nil {
			return errors.New("invalid values of a release")
		}
		if r.ID == source.Active.ID {
			if v != want {
				return errors.New("port, health path or limits differ from the active release")
			}
			found = true
		}
	}
	if at := source.As(source.Active); !found || at.Spec != source.Spec {
		return errors.New("missing port or health path of the active release")
	}
	return nil
}

func (s *Store) CopyHistory(source, target site.Site) error {
	history, err := s.Migrations(source.ID)
	if err != nil {
		return err
	}
	slices.Reverse(history)
	return s.importHistory(target, history)
}

func (s *Store) importHistory(item site.Site, history []Migration) error {
	if len(history) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range history {
		if m.Name == "legacy" && m.command == "" && m.Review == "historical" {
			continue
		}
		fp, e := hex.DecodeString(m.command)
		if e != nil || len(fp) != 32 || !migrationName.MatchString(m.Name) || item.Database.ID == "" || (!m.applied() && m.Review != "not-applied") {
			return errors.New("review migration history before copying data")
		}
		job := uuid.NewString()
		if err = change(tx, "INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.migrate',?,?,CURRENT_TIMESTAMP)", job, item.ID, m.Step); err != nil {
			return err
		}
		if err = change(tx, "INSERT INTO migrations(job_id,environment_id,database_id,name,image,config,fingerprint) VALUES(?,?,?,?,?,?,?)", job, item.ID, item.Database.ID, m.Name, m.Image, item.Config, fp); err != nil {
			return err
		}
		if err = saveMigrationFolder(tx, item, job, m.Folder); err != nil {
			return err
		}
		if err = saveMigrationFiles(tx, job, m.Files); err != nil {
			return err
		}
		if m.Review != "" {
			if err = change(tx, "INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'site.migration.review',?,?,CURRENT_TIMESTAMP)", uuid.NewString(), job, m.Review); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
