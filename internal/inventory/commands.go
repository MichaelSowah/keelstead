// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// A set is saved by one job. Every command of a version is another one, so an
// open command blocks other changes and finds its request, as a migration does.
const (
	saveCommandsOp = "site.commands"
	planCommandsOp = "site.commands.plan"
	commandOp      = "site.command"
)

// States of a step. Only StepPlanned can start. A step that was started is
// never started again: another attempt is another version.
const (
	StepPlanned     = "planned"
	StepStarted     = "started"
	StepOK          = "ok"
	StepFailed      = "failed"
	StepTimedOut    = "timed_out"
	StepInterrupted = "interrupted"
	StepUnknown     = "unknown"
	StepSkipped     = "skipped"
)

// StepMissing is a failed step whose program is not in the version. It is the
// one failure that proves that nothing ran. Only the job keeps the difference.
const StepMissing = "program_missing"

// CommandOptions marks the plan of an update that runs saved commands. An
// empty object is one that migrates Laravel without a saved set.
const CommandOptions = `{"commands":true}`

var (
	ErrCommandsChanged = errors.New("the commands of this site changed; review them again")
	// ErrCommandsOpen keeps a version from its visitors.
	ErrCommandsOpen = errors.New("the commands of this version did not all finish; deploy it again")
	errStepOrder    = errors.New("this command already started or is not the next one")
	errStepOpen     = errors.New("command journal changed")
)

// SavedCommands is one numbered set. Number 0 means that none was ever saved.
type SavedCommands struct {
	Number   int64
	Approved bool
	Saved    string
	site.CommandSet
}

// CommandStep is a command of one version. Exit is nil without an exit status.
type CommandStep struct {
	Number            int
	State, Job        string
	Exit              *int
	Started, Finished string
}

// Version is what a deployment planned and how far it came.
type Version struct {
	ID, SiteID, Database string
	Set                  int64
	Steps                []CommandStep
}

func (s *Store) CommandsReady() (bool, error) {
	v, err := s.schemaVersion()
	return v >= RoutingSchemaVersion, err
}

// Commands returns the newest set of a site.
func (s *Store) Commands(siteID string) (SavedCommands, error) {
	return s.commandSet(siteID, 0)
}

// CommandSet returns the set that a version was deployed with.
func (s *Store) CommandSet(siteID string, number int64) (SavedCommands, error) {
	c, err := s.commandSet(siteID, number)
	if err == nil && c.Number != number {
		err = errors.New("missing command set")
	}
	return c, err
}

func (s *Store) commandSet(siteID string, number int64) (c SavedCommands, err error) {
	if ready, e := s.CommandsReady(); e != nil || !ready {
		return c, e
	}
	var raw string
	err = s.db.QueryRow("SELECT number,approved,saved_at,commands FROM command_sets WHERE site_id=?1 AND (?2=0 OR number=?2) ORDER BY number DESC LIMIT 1", siteID, number).
		Scan(&c.Number, &c.Approved, &c.Saved, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return SavedCommands{}, nil
	}
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal([]byte(raw), &c.CommandSet); err == nil {
		err = c.Valid()
	}
	if err == nil {
		err = s.loadFileCommands(siteID, &c)
	}
	if err != nil {
		return SavedCommands{}, fmt.Errorf("saved command set %d: %w", c.Number, err)
	}
	return c, nil
}

// SaveCommands adds a set and runs nothing. The caller has checked the password.
func (s *Store) SaveCommands(item site.Site, set site.CommandSet, expected int64) (int64, error) {
	if ready, err := s.CommandsReady(); err != nil {
		return 0, err
	} else if !ready {
		return 0, s.TooOld(site.CommandsUpgrade)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	job, err := s.insertCommands(tx, item, set, expected, true)
	if err != nil {
		return 0, err
	}
	return expected + 1, s.commitOperation(tx, job)
}

func (s *Store) insertCommands(tx *sql.Tx, item site.Site, set site.CommandSet, expected int64, approved bool) (string, error) {
	if !item.Container() {
		return "", errors.New("only a site with a container runs commands")
	}
	if err := set.Valid(); err != nil {
		return "", err
	}
	files := set.Files
	set.Files = nil // They have a table of their own.
	raw, err := json.Marshal(set)
	if err != nil {
		return "", err
	}
	var latest int64
	if err = tx.QueryRow("SELECT COALESCE(MAX(number),0) FROM command_sets WHERE site_id=?", item.ID).Scan(&latest); err != nil {
		return "", err
	}
	if latest != expected {
		return "", ErrCommandsChanged
	}
	job := uuid.NewString()
	if err = change(tx, "INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,?,?,'complete',CURRENT_TIMESTAMP)", job, saveCommandsOp, item.ID); err != nil {
		return "", err
	}
	if err = s.linkJob(tx, job); err != nil {
		return "", err
	}
	if err = change(tx, "INSERT INTO command_sets(site_id,number,job_id,commands,approved) VALUES(?,?,?,?,?)", item.ID, expected+1, job, string(raw), approved); err != nil {
		return "", err
	}
	return job, saveFileCommands(tx, item, job, files, expected+1, approved)
}

// copyCommands gives a new staging copy the set of production, once.
func (s *Store) copyCommands(tx *sql.Tx, version int, source, target site.Site) error {
	if version < RoutingSchemaVersion || !target.Container() {
		return nil
	}
	var raw string
	var approved bool
	var number int64
	err := tx.QueryRow("SELECT commands,approved,number FROM command_sets WHERE site_id=? ORDER BY number DESC LIMIT 1", source.ID).Scan(&raw, &approved, &number)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var set site.CommandSet
	if err = json.Unmarshal([]byte(raw), &set); err != nil {
		return err
	}
	if set.Files, err = savedFileCommands(tx, version, source.ID, number); err != nil || set.Empty() && len(set.Files) == 0 {
		return err
	}
	_, err = s.insertCommands(tx, target, set, 0, approved)
	return err
}

// importCommands takes the newest set of a backup. It needs the password again,
// because the archive may come from somebody else's server.
func (s *Store) importCommands(item, source site.Site, records, files []commandRecord) error {
	var newest commandRecord
	for _, r := range slices.Concat(records, files) {
		if r.Site != source.ID || r.Number < 1 {
			return errors.New("foreign command set")
		}
		if r.Number > newest.Number {
			newest = r
		}
	}
	if newest.Number == 0 {
		return nil
	}
	if ready, err := s.CommandsReady(); err != nil || !ready {
		return errors.Join(err, s.TooOld(site.CommandsUpgrade))
	}
	var set site.CommandSet
	if err := json.Unmarshal([]byte(newest.Commands), &set); err != nil {
		return errors.New("invalid command set in the backup")
	}
	// The commands that create files have the number of the same set.
	for _, r := range files {
		if r.Number == newest.Number {
			if len(set.Files) > 0 {
				return errors.New("invalid command set in the backup")
			}
			if err := json.Unmarshal([]byte(r.Commands), &set.Files); err != nil {
				return errors.New("invalid command set in the backup")
			}
		}
	}
	if set.Empty() && len(set.Files) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = s.insertCommands(tx, item, set, 0, false); err != nil {
		return err
	}
	return tx.Commit()
}

type commandRecord struct {
	Site     string `json:"site_id"`
	Number   int64
	Commands string
}

// NewVersion plans every command of a deployment before the first one runs.
// Commands that are left out are skipped from the start. The candidate is
// empty for a promotion, whose migration comes before its release.
func (s *Store) NewVersion(item site.Site, candidate string, set SavedCommands, omit []int) (string, error) {
	if set.Empty() || !set.Approved {
		return "", errors.New("only an approved set of commands can run")
	}
	list, err := set.List()
	if err != nil {
		return "", err
	}
	for _, n := range omit {
		if !slices.ContainsFunc(list, func(c site.NumberedCommand) bool { return c.Number == n }) {
			return "", errors.New("unknown command")
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	// The newest approved set or nothing: a set saved meanwhile was not reviewed.
	var current bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM command_sets WHERE site_id=?1 AND number=?2 AND approved=1 AND number=(SELECT MAX(number) FROM command_sets WHERE site_id=?1))", item.ID, set.Number).Scan(&current); err != nil {
		return "", err
	}
	if !current {
		return "", ErrCommandsChanged
	}
	id := uuid.NewString()
	// The only record that links a request to commands that never started.
	if err = change(tx, "INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,?,?,'complete',CURRENT_TIMESTAMP)", id, planCommandsOp, item.ID); err != nil {
		return "", err
	}
	if err = s.linkJob(tx, id); err != nil {
		return "", err
	}
	for _, c := range list {
		state := StepPlanned
		if slices.Contains(omit, c.Number) {
			state = StepSkipped
		}
		if err = change(tx, "INSERT INTO command_steps(version,site_id,set_number,command,database_id,state) VALUES(?,?,?,?,?,?)", id, item.ID, set.Number, c.Number, item.Database.ID, state); err != nil {
			return "", err
		}
	}
	if candidate != "" {
		if err = bindVersion(tx, id, item.ID, candidate, set.Number, omit); err != nil {
			return "", err
		}
	}
	return id, tx.Commit()
}

func bindVersion(tx *sql.Tx, version, siteID, candidate string, set int64, omit []int) error {
	if omit == nil {
		omit = []int{}
	}
	raw, err := json.Marshal(omit)
	if err != nil {
		return err
	}
	return change(tx, `INSERT INTO release_commands(job_id,version,site_id,set_number,omitted)
 SELECT job_id,?,site_id,?,? FROM candidates WHERE job_id=? AND site_id=?`, version, set, string(raw), candidate, siteID)
}

// BindVersion gives a promotion that has migrated its release.
func (s *Store) BindVersion(item site.Site, version, candidate string) error {
	v, err := s.version(version)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = bindVersion(tx, version, item.ID, candidate, v.Set, nil); err != nil {
		return err
	}
	return tx.Commit()
}

// keepVersion says that a release repeats the version of another one, so its
// commands have already run.
func keepVersion(tx *sql.Tx, from, to string) error {
	var schema int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&schema); err != nil || schema < RoutingSchemaVersion {
		return err
	}
	_, err := tx.Exec(`INSERT INTO release_commands(job_id,version,site_id,set_number,omitted)
 SELECT ?,version,site_id,set_number,omitted FROM release_commands WHERE job_id=?`, to, from)
	return err
}

// KeepVersion does this for a setup that starts its checked release anew. It
// takes the newest version of the site with the same code and folder, and
// reports false if that one did not finish.
func (s *Store) KeepVersion(item site.Site, c site.Candidate) (bool, error) {
	ready, err := s.CommandsReady()
	if err != nil || !ready {
		return false, err
	}
	if done, known, err := s.VersionDone(c.ID); err != nil || known {
		return done, err
	}
	v, err := s.schemaVersion()
	if err != nil {
		return false, err
	}
	var from string
	err = s.db.QueryRow(`SELECT r.job_id FROM release_commands r JOIN candidates c ON c.job_id=r.job_id
 LEFT JOIN release_folders f ON f.job_id=r.job_id
 WHERE r.site_id=? AND c.image=? AND COALESCE(f.folder,'')=? AND `+filesOf(v, "c")+`=? ORDER BY r.rowid DESC LIMIT 1`, item.ID, c.Image, c.Folder, c.Tree.Files).Scan(&from)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if done, _, err := s.VersionDone(from); err != nil || !done {
		return false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err = keepVersion(tx, from, c.ID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// VersionDone reports whether every command of a release finished, or was left
// out when it was reviewed. A release without a version is not known here.
func (s *Store) VersionDone(candidate string) (done, known bool, err error) {
	ready, err := s.CommandsReady()
	if err != nil || !ready {
		return false, false, err
	}
	err = s.db.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM command_steps c WHERE c.version=r.version AND c.state<>'ok'
 AND NOT (c.state='skipped' AND c.command IN (SELECT value FROM json_each(r.omitted)))) FROM release_commands r WHERE r.job_id=?`, candidate).Scan(&done)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	return done, err == nil, err
}

// VersionSet returns the number of the set a release was deployed with, or 0.
func (s *Store) VersionSet(candidate string) (number int64, err error) {
	ready, err := s.CommandsReady()
	if err != nil || !ready {
		return 0, err
	}
	err = s.db.QueryRow("SELECT set_number FROM release_commands WHERE job_id=?", candidate).Scan(&number)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

// BeginStep commits that a command starts, before its container exists. It is
// refused when the command started before, or when one before it did not end well.
func (s *Store) BeginStep(version string, number int) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	id := uuid.NewString()
	if err = change(tx, `INSERT INTO jobs(id,operation,target,step) SELECT ?,?,site_id,'running' FROM command_steps c WHERE version=? AND command=? AND state='planned'
 AND NOT EXISTS(SELECT 1 FROM command_steps o WHERE o.version=c.version AND o.command<c.command AND o.state NOT IN ('ok','skipped'))`, id, commandOp, version, number); err != nil {
		return "", errStepOrder
	}
	if err = s.linkJob(tx, id); err != nil {
		return "", err
	}
	if err = change(tx, "UPDATE command_steps SET state='started',job_id=?,started_at=CURRENT_TIMESTAMP WHERE version=? AND command=? AND state='planned'", id, version, number); err != nil {
		return "", err
	}
	if err = s.mayRunCommand(tx, version); err != nil {
		return "", err
	}
	return id, s.commitOperation(tx, id)
}

// FinishStep records the end of a command once. Exit is -1 when it is not known.
func (s *Store) FinishStep(job, state string, exit int) error {
	step := state
	if state == StepMissing {
		state = StepFailed
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	code := sql.NullInt64{Int64: int64(exit), Valid: exit >= 0}
	if err = change(tx, "UPDATE command_steps SET state=?,exit_code=?,finished_at=CURRENT_TIMESTAMP WHERE job_id=? AND state='started'", state, code, job); err != nil {
		return errors.Join(errStepOpen, err)
	}
	if err = change(tx, "UPDATE jobs SET step=?,finished_at=CURRENT_TIMESTAMP WHERE id=? AND operation=? AND finished_at IS NULL", step, job, commandOp); err != nil {
		return errors.Join(errStepOpen, err)
	}
	return tx.Commit()
}

// MissingStep records in one write that a program is not in the version, found
// before any command started. The others are skipped.
func (s *Store) MissingStep(version string, number int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := uuid.NewString()
	if err = change(tx, `INSERT INTO jobs(id,operation,target,step,finished_at) SELECT ?,?,site_id,?,CURRENT_TIMESTAMP FROM command_steps c WHERE version=? AND command=? AND state='planned'
 AND NOT EXISTS(SELECT 1 FROM command_steps o WHERE o.version=c.version AND o.state NOT IN ('planned','skipped'))`, id, commandOp, StepMissing, version, number); err != nil {
		return errStepOrder
	}
	if err = s.linkJob(tx, id); err != nil {
		return err
	}
	if err = change(tx, "UPDATE command_steps SET state='failed',job_id=?,started_at=CURRENT_TIMESTAMP,finished_at=CURRENT_TIMESTAMP WHERE version=? AND command=?", id, version, number); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE command_steps SET state='skipped' WHERE version=? AND state='planned'", version); err != nil {
		return err
	}
	return s.commitOperation(tx, id)
}

// SkipRest closes the commands that will not run any more.
func (s *Store) SkipRest(version string) error {
	_, err := s.db.Exec("UPDATE command_steps SET state='skipped' WHERE version=? AND state='planned'", version)
	return err
}

// ForgetVersion takes back the plan of a private release if none of its
// commands began, so that it can be tried again. It reports false if one did,
// and true also for a release that has no plan.
func (s *Store) ForgetVersion(candidate string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var began bool
	const version = "(SELECT version FROM release_commands WHERE job_id=?)"
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM command_steps WHERE job_id IS NOT NULL AND version="+version+")", candidate).Scan(&began); err != nil || began {
		return false, err
	}
	if _, err = tx.Exec("DELETE FROM command_steps WHERE version="+version, candidate); err != nil {
		return false, err
	}
	if _, err = tx.Exec("DELETE FROM release_commands WHERE job_id=?", candidate); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// SkipRequest does the same for every version that a request left behind.
func (s *Store) SkipRequest(request string) error {
	ready, err := s.CommandsReady()
	if err != nil || !ready {
		return err
	}
	_, err = s.db.Exec("UPDATE command_steps SET state='skipped' WHERE state='planned' AND version IN ("+requestVersions+")", request)
	return err
}

// SkipLeft does it for every version, except those of requests that still
// work. A terminal that was killed has no request that would lead to its own.
func (s *Store) SkipLeft(active ...string) error {
	ready, err := s.CommandsReady()
	if err != nil || !ready {
		return err
	}
	ids, err := json.Marshal(active)
	if err != nil {
		return err
	}
	_, err = s.db.Exec("UPDATE command_steps SET state='skipped' WHERE state='planned' AND version NOT IN (SELECT id FROM jobs WHERE operation='"+planCommandsOp+"' AND request_id IN (SELECT value FROM json_each(?)))", string(ids))
	return err
}

// requestVersions are the versions whose commands a request planned. The job
// that recorded the plan has the ID of the version.
const requestVersions = "SELECT id FROM jobs WHERE request_id=? AND operation='" + planCommandsOp + "'"

// RequestVersion returns the version whose commands a request ran, the newest
// one if a setup needed more. It is empty for any other request.
func (s *Store) RequestVersion(request string) (Version, error) {
	ready, err := s.CommandsReady()
	if err != nil || !ready {
		return Version{}, err
	}
	var id string
	err = s.db.QueryRow("SELECT version FROM command_steps WHERE version IN ("+requestVersions+") ORDER BY rowid DESC LIMIT 1", request).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Version{}, nil
	}
	if err != nil {
		return Version{}, err
	}
	return s.version(id)
}

// StepVersion returns the version that a job belongs to and its command.
func (s *Store) StepVersion(job string) (v Version, number int, err error) {
	var id string
	if err = s.db.QueryRow("SELECT version,command FROM command_steps WHERE job_id=?", job).Scan(&id, &number); err != nil {
		return
	}
	v, err = s.version(id)
	return
}

func (s *Store) version(id string) (Version, error) {
	v := Version{ID: id}
	rows, err := s.db.Query(`SELECT c.site_id,c.set_number,c.database_id,c.command,CASE WHEN j.step='program_missing' THEN j.step ELSE c.state END,
 COALESCE(c.job_id,''),c.exit_code,COALESCE(c.started_at,''),COALESCE(c.finished_at,'')
 FROM command_steps c LEFT JOIN jobs j ON j.id=c.job_id WHERE c.version=? ORDER BY c.command`, id)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var c CommandStep
		if err = rows.Scan(&v.SiteID, &v.Set, &v.Database, &c.Number, &c.State, &c.Job, &c.Exit, &c.Started, &c.Finished); err != nil {
			return v, err
		}
		v.Steps = append(v.Steps, c)
	}
	if err = rows.Err(); err == nil && len(v.Steps) == 0 {
		err = errors.New("missing version of a deployment")
	}
	return v, err
}

// CommandOutcome is the code of a request whose commands did not all end well.
// It is empty when none of them did wrong, also if some never started.
func (s *Store) CommandOutcome(request string) (string, error) {
	v, err := s.RequestVersion(request)
	if err != nil {
		return "", err
	}
	for _, c := range v.Steps {
		if code := StepCode(c.State); code != "" {
			return code, nil
		}
	}
	return "", nil
}

// CommandsStopped is the result of a request that ended among its commands or
// before its switch: the reason of the command that did not end well, or that
// nothing was switched. It is empty if the request planned no commands, and as
// long as anything of it is open.
func (s *Store) CommandsStopped(request string) (string, error) {
	v, err := s.RequestVersion(request)
	if err != nil || v.ID == "" {
		return "", err
	}
	var open, done, ready bool
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs WHERE request_id=?1 AND `+openJobs+`),
 NOT EXISTS(SELECT 1 FROM command_steps c WHERE c.version=?2 AND c.state<>'ok' AND NOT (c.state='skipped'
 AND EXISTS(SELECT 1 FROM release_commands r, json_each(r.omitted) o WHERE r.version=c.version AND o.value=c.command))),
 EXISTS(SELECT 1 FROM release_commands r JOIN jobs j ON j.id=r.job_id WHERE r.version=?2 AND j.operation='site.private' AND j.step='ready')`, request, v.ID).Scan(&open, &done, &ready)
	if err != nil || open {
		return "", err
	}
	op, err := s.RequestOperation(request)
	if err != nil {
		return "", err
	}
	promotes := op == "promote" || op == "stage-promote"
	if done && ready {
		if promotes {
			return "", nil // Only site reconcile ends a promotion that got this far.
		}
		return UpdateReady, nil
	}
	code, err := s.CommandOutcome(request)
	if err != nil || code != "" {
		return code, err
	}
	if promotes && len(v.Steps) > 0 && v.Steps[0].Number == 0 && v.Steps[0].State == StepOK {
		return MigratedNotSwitched, nil
	}
	return UpdateNotSwitched, nil
}

// StepCode is the reason a deployment shows for the end of a command. After a
// stop of the server nobody knows how much of a command took effect, also if
// its exit status says that it was ended.
func StepCode(state string) string {
	switch state {
	case StepFailed:
		return "command_failed"
	case StepTimedOut:
		return "command_timeout"
	case StepInterrupted, StepUnknown:
		return "command_unknown"
	case StepMissing:
		return StepMissing
	}
	return ""
}

// MigrationDoubt reports that the last migration of a site failed or that
// nobody knows how it ended, so its tables may be half changed. It does not
// matter who started it. One whose program was missing never ran.
func (s *Store) MigrationDoubt(siteID string) (doubt bool, err error) {
	v, err := s.schemaVersion()
	if err != nil || v < 15 {
		return false, err
	}
	steps := "SELECT NULL AS job_id,NULL AS command WHERE 0"
	if v >= RoutingSchemaVersion {
		steps = "SELECT job_id,command FROM command_steps WHERE command=0"
	}
	err = s.db.QueryRow(`SELECT j.step NOT IN ('exit-0','ok') AND NOT EXISTS(SELECT 1 FROM jobs r WHERE r.operation='site.migration.review' AND r.target=j.id AND r.finished_at IS NOT NULL)
 FROM jobs j LEFT JOIN (`+steps+`) c ON c.job_id=j.id
 WHERE j.target=? AND (j.operation='site.migrate' OR c.command=0) AND j.step<>'program_missing' ORDER BY j.rowid DESC LIMIT 1`, siteID).Scan(&doubt)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

// Tested reports whether the last time that a site migrated with the code of
// this version, it was with the same command and ended well.
func (s *Store) Tested(siteID string, c site.Candidate, migration site.Command) (bool, error) {
	ready, err := s.CommandsReady()
	if err != nil || !ready {
		return false, err
	}
	v, err := s.schemaVersion()
	if err != nil {
		return false, err
	}
	var state string
	var set int64
	err = s.db.QueryRow(`SELECT c.state,c.set_number FROM command_steps c JOIN jobs j ON j.id=c.job_id
 WHERE c.site_id=? AND c.command=0 AND EXISTS(SELECT 1 FROM release_commands r JOIN candidates k ON k.job_id=r.job_id WHERE r.version=c.version AND k.image=? AND `+filesOf(v, "k")+`=?)
 ORDER BY j.rowid DESC LIMIT 1`, siteID, c.Image, c.Tree.Files).Scan(&state, &set)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil || state != StepOK {
		return false, err
	}
	used, err := s.CommandSet(siteID, set)
	if err != nil || used.Migration == nil {
		return false, err
	}
	a, err := site.CommandWords(used.Migration.Text)
	if err != nil {
		return false, err
	}
	b, err := site.CommandWords(migration.Text)
	return err == nil && slices.Equal(a, b), err
}

// FinishedCommands returns those of the list whose newest run with the code of
// this version and the same database ended well. One that was left out or had no
// program did not run. A set can have other numbers by now, so the words decide.
// Stage is the copy that a promotion takes it from.
func (s *Store) FinishedCommands(item site.Site, c site.Candidate, stage string, list []site.NumberedCommand) (numbers []int, err error) {
	v, err := s.schemaVersion()
	if err != nil || v < RoutingSchemaVersion {
		return nil, err
	}
	code := "k.image=?3 AND " + filesOf(v, "k") + "=?4"
	// A promotion migrates before its release exists. If it got one, its request
	// knows it. Otherwise it took what the copy had online, and still has. If
	// nobody knows, a run that did not end well counts for every code.
	release := "SELECT 1 FROM release_commands r JOIN candidates k ON k.job_id=r.job_id WHERE r.version=c.version"
	request := "SELECT 1 FROM jobs p JOIN jobs j ON j.request_id=p.request_id JOIN candidates k ON k.job_id=j.id AND k.site_id=c.site_id WHERE p.id=c.version"
	rows, err := s.db.Query(`SELECT c.set_number,c.command,c.state='ok' FROM command_steps c JOIN jobs run ON run.id=c.job_id
 WHERE c.site_id=?1 AND c.database_id=?2 AND run.step<>'program_missing' AND (
 EXISTS(`+release+` AND `+code+`) OR EXISTS(`+request+` AND `+code+`)
 OR c.state<>'ok' AND NOT EXISTS(`+release+`) AND NOT EXISTS(`+request+`)
 OR ?5<>'' AND NOT EXISTS(SELECT 1 FROM release_commands r WHERE r.version=c.version)
 AND (SELECT p.rowid FROM jobs p WHERE p.id=c.version)>(SELECT MAX(j.rowid) FROM route_changes o JOIN jobs j ON j.id=o.job_id WHERE o.site_id=?5 AND o.committed=1))
 ORDER BY run.rowid DESC`,
		item.ID, item.Database.ID, c.Image, c.Tree.Files, stage)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type step struct {
		set    int64
		number int
		ok     bool
	}
	var steps []step
	for rows.Next() {
		var r step
		if err = rows.Scan(&r.set, &r.number, &r.ok); err != nil {
			return nil, err
		}
		steps = append(steps, r)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	sets := map[int64][]site.NumberedCommand{}
	open := slices.Clone(list)
	for _, r := range steps {
		if sets[r.set] == nil {
			set, err := s.CommandSet(item.ID, r.set)
			if err != nil {
				return nil, err
			}
			if sets[r.set], err = set.List(); err != nil {
				return nil, err
			}
		}
		i := slices.IndexFunc(sets[r.set], func(u site.NumberedCommand) bool { return u.Number == r.number })
		if i < 0 {
			continue
		}
		used := sets[r.set][i]
		open = slices.DeleteFunc(open, func(n site.NumberedCommand) bool {
			same := (used.Number == 0) == (n.Number == 0) && slices.Equal(used.Words, n.Words)
			if same && r.ok {
				numbers = append(numbers, n.Number)
			}
			return same
		})
	}
	return numbers, nil
}

// CISkipped reports that a release came from CI while the site had commands,
// and that no later deployment ran them for this code. CI runs none.
func (s *Store) CISkipped(candidate string) (skipped bool, err error) {
	ready, err := s.CommandsReady()
	if err != nil || !ready || candidate == "" {
		return false, err
	}
	v, err := s.schemaVersion()
	if err != nil {
		return false, err
	}
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM candidates a JOIN candidates c ON c.site_id=a.site_id AND c.image=a.image AND `+filesOf(v, "c")+`=`+filesOf(v, "a")+`
 JOIN ci_requests i ON i.job_id=c.job_id JOIN jobs j ON j.id=c.job_id
 WHERE a.job_id=?1 AND COALESCE((SELECT json_type(v.commands,'$.migration')='object' OR COALESCE(json_array_length(v.commands,'$.commands'),0)>0
  FROM command_sets v JOIN jobs k ON k.id=v.job_id WHERE v.site_id=c.site_id AND k.rowid<j.rowid ORDER BY v.number DESC LIMIT 1),0)
 AND NOT EXISTS(SELECT 1 FROM candidates l JOIN release_commands r ON r.job_id=l.job_id JOIN jobs m ON m.id=l.job_id
  WHERE l.site_id=a.site_id AND l.image=a.image AND `+filesOf(v, "l")+`=`+filesOf(v, "a")+` AND (l.job_id=?1 OR m.rowid>j.rowid)))`, candidate).Scan(&skipped)
	return
}
