// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"

	"github.com/keelstead/keelstead/internal/site"
)

// PlannedChange is one approved setup or update and how far it got. Its ID
// is the request that was approved first.
type PlannedChange struct {
	ID, SiteID, Kind, Image, Options, Digest string
	Open                                     bool
	Stages                                   []PlannedStage
	// Commands are saved together with a new site.
	Commands *site.CommandSet
	// Source is where its files came from, and Access are the package hosts that
	// they needed.
	Source site.Source
	Access []string
	// Folders become its writable folders, unless they are nil.
	Folders []SiteFolder
	// Files says that a new site begins with files and not with an image, and
	// Groups are the extras and groups of its packages.
	Files  bool
	Groups []string
	// WordPress is for a new site that runs it.
	WordPress site.WordPress
}

// PlannedStage names the request that ran the stage, or will run it. For
// SetupChange, Order tells whether that request came before (-1) or after (1)
// the one that asked.
type PlannedStage struct {
	Name, State, Request string
	Order                int
}

// Next is the first stage still to do.
func (c PlannedChange) Next() string {
	for _, v := range c.Stages {
		if v.State != "done" {
			return v.Name
		}
	}
	return ""
}

func (s *Store) insertPlan(tx *sql.Tx, c PlannedChange, done string) error {
	if s.request == "" {
		return errors.New("a planned change needs its request")
	}
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v < SetupSchemaVersion {
		return site.SetupUpgrade
	}
	if err := change(tx, `INSERT INTO planned_changes(id,site_id,kind,image,options,plan_sha256) VALUES(?,?,?,?,?,?)`, s.request, c.SiteID, c.Kind, c.Image, c.Options, c.Digest); err != nil {
		return err
	}
	for i, stage := range c.Stages {
		state := "planned"
		if stage.Name == done {
			state = "done"
		}
		if err := change(tx, `INSERT INTO planned_stages VALUES(?,?,?,?,?)`, s.request, i, stage.Name, state, s.request); err != nil {
			return err
		}
	}
	return nil
}

// RegisterSetup creates the site under the ID its review reserved, together
// with the approved stages. Unlike the CLI, a site that exists is an error.
func (s *Store) RegisterSetup(server string, spec site.Spec, c PlannedChange) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var v int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v < SetupSchemaVersion {
		return site.SetupUpgrade
	}
	taken, err := domainTaken(tx, spec.Domain, "")
	if err != nil {
		return err
	}
	if taken {
		return site.ErrConflict
	}
	if site.PreviewHost(spec.Domain) {
		_, err = registerPrivate(tx, v, server, spec, c.SiteID)
	} else {
		_, err = registerWithID(tx, v, server, spec, "", c.SiteID)
	}
	if err != nil {
		return err
	}
	if err = change(tx, `UPDATE jobs SET request_id=? WHERE target=? AND operation='site.create' AND request_id IS NULL`, s.request, c.SiteID); err != nil {
		return err
	}
	if err = s.insertPlan(tx, c, "register"); err != nil {
		return err
	}
	if spec.Type == "docker" {
		if err = needsApps(tx); err != nil {
			return err
		}
		if err = manageImage(tx, c.SiteID, true); err != nil {
			return err
		}
	}
	if c.Files && spec.Type == "go" {
		if v < TypesSchemaVersion {
			return tooOld(v, site.GoUpgrade)
		}
		if err = change(tx, "INSERT INTO go_clients(site_id) VALUES(?)", c.SiteID); err != nil {
			return err
		}
	}
	if err = saveWordPress(tx, v, c.SiteID, spec.Type, c.WordPress); err != nil {
		return err
	}
	if err = saveGroups(tx, v, c.SiteID, c.Groups); err != nil {
		return err
	}
	if c.Commands != nil {
		if v < RoutingSchemaVersion {
			return tooOld(v, site.CommandsUpgrade)
		}
		item := site.Site{ID: c.SiteID, Spec: spec}
		if _, err = s.insertCommands(tx, item, *c.Commands, 0, true); err != nil {
			return err
		}
	}
	if c.Source != (site.Source{}) {
		if err = change(tx, "INSERT INTO file_sources(site_id,repository,branch,folder) VALUES(?,?,?,?)", c.SiteID, c.Source.Repository, c.Source.Branch, c.Source.Folder); err != nil {
			return err
		}
	}
	if len(c.Access) > 0 {
		if err = useAccess(tx, c.SiteID, c.Access); err != nil {
			return err
		}
	}
	if err = listFolders(tx, c.SiteID, c.Folders); err != nil {
		return err
	}
	return tx.Commit()
}

// PlanChange records the stages of an update before its first one.
func (s *Store) PlanChange(c PlannedChange) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.insertPlan(tx, c, ""); err != nil {
		return err
	}
	return tx.Commit()
}

// OpenChange returns the unfinished change of a site, or an empty one.
func (s *Store) OpenChange(siteID string) (PlannedChange, error) {
	return s.plannedChange("site_id=?2 AND finished_at IS NULL", "", siteID)
}

// RequestChange returns the change a request started or took over.
func (s *Store) RequestChange(request string) (PlannedChange, error) {
	return s.plannedChange("id=?1 OR id=(SELECT change_id FROM planned_stages WHERE request_id=?1)", request, "")
}

// SetupChange returns the one setup of a site as one of its requests sees it.
func (s *Store) SetupChange(siteID, request string) (PlannedChange, error) {
	return s.plannedChange("site_id=?2 AND kind='setup'", request, siteID)
}

// UsesNames reports whether the next release of a site gets the standard
// database variables. A setup promised them before there was any release, and a
// new site of Node.js, Python or Go from files always gets them.
func (s *Store) UsesNames(item site.Site) (bool, error) {
	if item.Active.Names || item.Revision > 0 {
		return item.Active.Names, nil
	}
	if item.Clients() != site.UsualClients {
		return true, nil
	}
	c, err := s.SetupChange(item.ID, "")
	return c.ID != "", err
}

func (s *Store) plannedChange(where, request, siteID string) (c PlannedChange, err error) {
	ready, err := s.SetupsReady()
	if err != nil || !ready {
		return c, err
	}
	err = s.db.QueryRow(`SELECT id,site_id,kind,image,options,plan_sha256,finished_at IS NULL FROM planned_changes WHERE `+where, request, siteID).
		Scan(&c.ID, &c.SiteID, &c.Kind, &c.Image, &c.Options, &c.Digest, &c.Open)
	if errors.Is(err, sql.ErrNoRows) {
		return PlannedChange{}, nil
	}
	if err != nil {
		return c, err
	}
	rows, err := s.db.Query(`SELECT stage,state,request_id,COALESCE(sign((SELECT rowid FROM request_journal WHERE id=request_id)
 -(SELECT rowid FROM request_journal WHERE id=?)),-1) FROM planned_stages WHERE change_id=? ORDER BY ordinal`, request, c.ID)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var v PlannedStage
		if err = rows.Scan(&v.Name, &v.State, &v.Request, &v.Order); err != nil {
			return c, err
		}
		c.Stages = append(c.Stages, v)
	}
	return c, rows.Err()
}

// ReplaceImage plans another release for an unfinished setup. It has to pass
// the same check and migrations as the first one before it goes online.
func (s *Store) ReplaceImage(c PlannedChange) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx, `UPDATE planned_changes SET image=?,options=? WHERE id=? AND kind='setup' AND finished_at IS NULL
 AND EXISTS(SELECT 1 FROM site_policies WHERE site_id=planned_changes.site_id AND active_revision=0)`, c.Image, c.Options, c.ID); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE planned_stages SET state='planned' WHERE change_id=? AND stage IN ('check','migrate','online')`, c.ID); err != nil {
		return err
	}
	if err = listFolders(tx, c.SiteID, c.Folders); err != nil {
		return err
	}
	return tx.Commit()
}

// SetupHolds reports that only the setup may put the site online, because
// its migrations come first. The request that does so is let through.
func (s *Store) SetupHolds(item site.Site) (bool, error) {
	if item.Revision > 0 {
		return false, nil
	}
	c, err := s.OpenChange(item.ID)
	migrates := false
	for _, v := range c.Stages {
		migrates = migrates || v.Name == "migrate"
		if v.Name == "online" && v.State == "started" && s.request != "" && v.Request == s.request {
			return false, err
		}
	}
	return migrates, err
}

// SetupDatabase reports whether a setup created the site's database, and not
// the operator with another request or the CLI.
func (s *Store) SetupDatabase(item site.Site) (own bool, err error) {
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs j JOIN request_journal r ON r.id=j.request_id
 WHERE j.id=? AND j.target=? AND j.operation='database.create' AND r.operation IN ('setup','setup-continue'))`, item.Database.ID, item.ID).Scan(&own)
	return
}

// ResumeChange hands every stage still to do to the current request.
func (s *Store) ResumeChange(id string) error {
	if s.request == "" {
		return errors.New("continuing a setup needs a request")
	}
	res, err := s.db.Exec(`UPDATE planned_stages SET state='planned',request_id=? WHERE change_id=? AND state<>'done'
 AND EXISTS(SELECT 1 FROM planned_changes WHERE id=change_id AND finished_at IS NULL)`, s.request, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.New("no unfinished setup to continue")
	}
	return nil
}

func advanceStage(tx *sql.Tx, id, stage, state string) error {
	from := "started"
	if state == "started" {
		from = "planned"
	}
	if err := change(tx, `UPDATE planned_stages SET state=? WHERE change_id=? AND stage=? AND state=?`, state, id, stage, from); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE planned_changes SET finished_at=CURRENT_TIMESTAMP WHERE id=? AND finished_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM planned_stages WHERE change_id=planned_changes.id AND state<>'done')`, id)
	return err
}

// AdvanceStage records a stage as started, done or failed. The last stage
// that is done closes its change.
func (s *Store) AdvanceStage(id, stage, state string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = advanceStage(tx, id, stage, state); err != nil {
		return err
	}
	return tx.Commit()
}

// SaveSetupVariables saves the variables of a setup and finishes their stage
// in one write, so a repeat can never replace a generated key.
func (s *Store) SaveSetupVariables(item site.Site, key []byte, batch map[string]site.Setting, id string) error {
	_, err := s.changeSettings(item, key, batch, func(tx *sql.Tx) error { return advanceStage(tx, id, "variables", "done") })
	return err
}

// MigrationFailed means that some tables may have changed.
const MigrationFailed = "migration_failed"

// SetupInterrupted is the result of a setup whose agent stopped.
const SetupInterrupted = "setup_interrupted"

// SetupOutcome reads what an interrupted setup achieved. Only its last stage
// proves success. A database half created is finished by continuing.
func (s *Store) SetupOutcome(request string) (state, result string, err error) {
	c, err := s.RequestChange(request)
	if err != nil {
		return "", "", err
	}
	op, err := s.RequestOperation(request)
	if err != nil {
		return "", "", err
	}
	if c.ID == "" && op == "setup" {
		return "failed", "unavailable", nil
	}
	var open bool
	if err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs WHERE request_id=? AND `+openJobs+` AND operation<>'database.create')`, request).Scan(&open); err != nil {
		return "", "", err
	}
	switch {
	case open:
		return "review", "interrupted request: inspect journal and site state", nil
	case c.ID != "" && !c.Open:
		return "succeeded", "complete", nil
	}
	if code, err := s.CommandOutcome(request); err != nil || code != "" {
		return "failed", code, err
	}
	return "failed", SetupInterrupted, nil
}

func (s *Store) finishSetup(request, state, result string) error {
	got, info, err := s.SetupOutcome(request)
	if err != nil {
		return err
	}
	if state != "review" && (got != state || info != result) {
		return errors.New("invalid recovery outcome")
	}
	return s.finishRequest(request, state, result)
}
