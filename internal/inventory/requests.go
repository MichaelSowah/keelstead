// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
)

const requestVersion = 24

// Only evidence belongs in the inventory. Restoring it never creates work.
// Keep the request distinct from unfinished jobs (which block host backups).
const requestSchema = `CREATE TABLE request_journal (
 id TEXT PRIMARY KEY, operation TEXT NOT NULL, target TEXT NOT NULL,
 state TEXT NOT NULL DEFAULT 'started', result TEXT NOT NULL DEFAULT '',
 started_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, finished_at TEXT
) STRICT;
ALTER TABLE jobs ADD COLUMN request_id TEXT REFERENCES request_journal(id);
CREATE INDEX jobs_by_request ON jobs(request_id) WHERE request_id IS NOT NULL;
PRAGMA user_version=23;`

func upgradeRequests(tx *sql.Tx, v int) error {
	var err error
	if v < 23 {
		if v == 1 {
			if _, err = tx.Exec(siteSchema); err != nil {
				return err
			}
			v = 2
		}
		if err = upgradeRecovery(tx, v); err != nil {
			return err
		}
		if _, err = tx.Exec(requestSchema); err != nil {
			return err
		}
	}
	if v < requestVersion {
		if _, err = tx.Exec("ALTER TABLE request_journal ADD COLUMN fingerprint BLOB; PRAGMA user_version=24;"); err != nil {
			return err
		}
	}
	return nil
}

// BeginRequest binds this short-lived writer to exactly one queue dispatch.
// A duplicate must fail even if the queue was rolled back independently.
func (s *Store) BeginRequest(id, operation, target string, fingerprint [32]byte) error {
	if s.request != "" || uuid.Validate(id) != nil || target == "" || operation == "" {
		return errors.New("invalid request binding")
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
	if err = upgradeRequests(tx, v); err != nil {
		return err
	}
	if err = change(tx, "INSERT INTO request_journal(id,operation,target,fingerprint) VALUES(?,?,?,?)", id, operation, target, fingerprint[:]); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.request = id
	return nil
}

func (s *Store) RequestID() string { return s.request }

// Link inside the transaction creating the job, before its first commit.
// The same statements still work for direct callers on older inventories.
func (s *Store) linkJob(tx *sql.Tx, job string) error {
	if s.request == "" {
		return nil
	}
	return change(tx, "UPDATE jobs SET request_id=? WHERE id=? AND request_id IS NULL", s.request, job)
}

func (s *Store) FinishRequest(state, result string) error {
	if s.request == "" {
		return errors.New("no request bound")
	}
	return s.finishRequest(s.request, state, result)
}

// InterruptedRequests is only for exclusive recovery. Queued work owns
// the host writer from BeginRequest until its final journal commit.
func (s *Store) InterruptedRequests() ([]string, error) {
	v, err := s.schemaVersion()
	if err != nil || v < 23 {
		return nil, err
	}
	rows, err := s.db.Query("SELECT id FROM request_journal WHERE state='started' AND id<>?", s.request)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) FinishInterrupted(id, state, result string) error {
	if id != s.request && (state == "succeeded" || state == "failed") {
		op, e := s.RequestOperation(id)
		if e != nil {
			return e
		}
		if op == "database-create" && state == "failed" && result == "database_incomplete" {
			return s.finishRequest(id, state, result)
		}
		if op == "database-user-add" || op == "database-user-password" || op == "database-user-remove" {
			done, e := s.AccountComplete(id)
			if e != nil {
				return e
			}
			if done && state == "succeeded" && result == "complete" || !done && state == "failed" && result == "user_incomplete" {
				return s.finishRequest(id, state, result)
			}
		}
		if op == "database-app-password" {
			done, e := s.ApplicationChanged(id)
			if e != nil {
				return e
			}
			if done && state == "succeeded" && result == "complete" || !done && state == "failed" && result == "user_incomplete" {
				return s.finishRequest(id, state, result)
			}
		}
		if op == "routing-apply" || op == "protection-save" || op == "cache-save" {
			st, info, e := s.RoutingOutcome(id)
			if e != nil {
				return e
			}
			if st == state && info == result {
				return s.finishRequest(id, state, result)
			}
		}
		if op == "retire" || op == "stage-retire" {
			st, info := s.RetirementOutcome(id)
			if st == state && info == result {
				return s.finishRequest(id, state, result)
			}
		}
		if (strings.HasPrefix(op, "credential-") || strings.HasPrefix(op, "access-") || op == "cloudflare-accept") && state == "failed" && result == "refused before changes" {
			return s.finishRequest(id, state, result)
		}
		if op == "setup" || op == "setup-continue" {
			return s.finishSetup(id, state, result)
		}
		if op == "wordpress-password" && state == "failed" && result == "wordpress_command_failed" {
			if done, e := s.commandsEnded(id); e != nil {
				return e
			} else if done {
				return s.finishRequest(id, state, result)
			}
		}
		if op == "update" || op == "publish" || op == "runtime" || op == "stage-runtime" {
			outcome := s.UpdateOutcome
			switch op {
			case "publish":
				outcome = s.PublishOutcome
			case "runtime", "stage-runtime":
				outcome = s.RuntimeOutcome
			}
			st, info, e := outcome(id)
			if e != nil {
				return e
			}
			if st == state && info == result {
				return s.finishRequest(id, state, result)
			}
		}
		if op == "restart" || op == "rollback" || op == "stage-promote" || op == "stage-launch" || op == "stage-root" {
			st, info, e := s.RestartOutcome(id)
			if e != nil {
				return e
			}
			if st == state && info == result {
				return s.finishRequest(id, state, result)
			}
		}
		if nameOperation(op) {
			st, info, e := s.DomainOutcome(op, id)
			if e != nil {
				return e
			}
			if st == state && info == result {
				return s.finishRequest(id, state, result)
			}
		}
		if op == "env-set" || op == "env-unset" {
			st, info, e := s.SaveOutcome(id)
			if e != nil {
				return e
			}
			if st != "" {
				if st != state || info != result {
					return errors.New("invalid recovery outcome")
				}
				return s.finishRequest(id, state, result)
			}
		}
		if state == "failed" && (op == "activate" || op == "stage-activate" || op == "stage-promote" || op == "promote") {
			// Its commands stopped it, and nothing of it is open.
			if code, e := s.CommandsStopped(id); e != nil {
				return e
			} else if code != "" && code == result {
				return s.finishRequest(id, state, result)
			}
		}
		switch strings.TrimPrefix(op, "stage-") {
		case "worker-save", "worker-scale", "worker-disable", "scheduler-disable", "worker-enable", "scheduler-enable", "env-set", "env-unset", "uploads-enable", "commands-save", "folders-save", "folder-delete", "overlap-save", "source-save", "wordpress-password", "wordpress-updates", "cron-save", "cron-remove", "cron-pause", "cron-resume", "ci-allow", "ci-commands-on", "sftp-add", "sftp-key", "sftp-on", "approve-repository", "approve-origin", "memory", "discard", "launch", "root", "activate", "restart", "stop", "start":
			jobs, e := s.RequestJobs(id)
			if e != nil {
				return e
			}
			if len(jobs) == 0 && state == "failed" && !strings.HasSuffix(op, "discard") && result == "refused before changes" {
				return s.finishRequest(id, state, result)
			}
			if op == "wordpress-password" && state == "failed" && len(jobs) == 0 {
				return s.finishRequest(id, state, result) // See WordPressPasswordOp.
			}
			if state == "succeeded" && result == "complete" {
				for _, j := range jobs {
					if (op == "env-set" || op == "env-unset") && j.Operation == "site.env" || op == "uploads-enable" && j.Operation == "site.uploads" && j.Step == "complete" {
						return s.finishRequest(id, state, result)
					}
				}
			}
			if state == "succeeded" && len(jobs) == 1 {
				j := jobs[0]
				switch strings.TrimPrefix(op, "stage-") {
				case "approve-repository", "approve-origin":
					if j.Operation == "site.authorize" && j.Step == "complete" && result == "complete" {
						return s.finishRequest(id, state, result)
					}
				case "commands-save":
					if j.Operation == saveCommandsOp && j.Step == "complete" && result == "complete" {
						return s.finishRequest(id, state, result)
					}
				case "folders-save", "folder-delete", "overlap-save", "wordpress-password", "wordpress-updates":
					want := map[string]string{"folders-save": SaveFoldersOp, "folder-delete": DeleteFolderOp, "overlap-save": OverlapOp, "wordpress-password": WordPressPasswordOp, "wordpress-updates": WordPressUpdatesOp}[op]
					if j.Operation == want && j.Step == "complete" && result == "complete" {
						return s.finishRequest(id, state, result)
					}
				case "source-save":
					if j.Operation == SaveSourceOp && j.Step == "complete" && result == "complete" {
						return s.finishRequest(id, state, result)
					}
				case "cron-save", "cron-remove", "cron-pause", "cron-resume":
					if j.Operation == CronOperation && j.Step == "complete" && result == "complete" {
						return s.finishRequest(id, state, result)
					}
				case "ci-allow", "ci-commands-on":
					if j.Operation == CIOperation && j.Step == "complete" && result == "complete" {
						return s.finishRequest(id, state, result)
					}
				case "sftp-add", "sftp-key", "sftp-on":
					if j.Operation == SFTPOperation && j.Step == "complete" && result == "complete" {
						return s.finishRequest(id, state, result)
					}
				case "memory":
					if j.Operation == "site.memory" && j.Step == "complete" && result == "complete" {
						return s.finishRequest(id, state, result)
					}
				case "discard":
					if j.Operation == "site.discard" && j.Step == "discarded" && result == "complete" {
						return s.finishRequest(id, state, result)
					}
				case "launch", "root":
					if j.Operation == "site.private" && j.Step == "ready" && j.ID == result {
						return s.finishRequest(id, state, result)
					}
				}
			}
		}
		if op == "stage-create" || op == "stage-prepare" {
			jobs, e := s.RequestJobs(id)
			if e != nil {
				return e
			}
			if state == "failed" && len(jobs) == 0 {
				return s.finishRequest(id, state, result)
			}
			if state == "succeeded" && len(jobs) > 0 && result == "complete" {
				last := jobs[len(jobs)-1]
				if last.Finished != "" && last.Step == "complete" && (op == "stage-create" && last.Operation == "site.clone.ready" || op == "stage-prepare" && last.Operation == "site.clone.prepare") {
					return s.finishRequest(id, state, result)
				}
			}
		}
	}
	if state == "succeeded" && id != s.request {
		env, e := s.RegisteredRequest(id)
		if e == nil && env == result {
			return s.finishRequest(id, state, result)
		}
	}
	if state == "failed" && id != s.request && s.RegistrationUncommitted(id) {
		return s.finishRequest(id, state, result)
	}
	if id == s.request || (state != "review" && state != "switched") {
		return errors.New("invalid recovery outcome")
	}
	return s.finishRequest(id, state, result)
}

func (s *Store) finishRequest(id, state, result string) error {
	ready, err := s.SetupsReady()
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if ready {
		// An update is never continued as a whole, so its plan ends with it.
		if _, err = tx.Exec("UPDATE planned_stages SET state='failed' WHERE request_id=? AND state='started'", id); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE planned_changes SET finished_at=CURRENT_TIMESTAMP WHERE id=? AND kind='update' AND finished_at IS NULL", id); err != nil {
			return err
		}
	}
	res, err := tx.Exec("UPDATE request_journal SET state=?,result=?,finished_at=CURRENT_TIMESTAMP WHERE id=? AND state='started'", state, result, id)
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return errors.New("request journal changed")
	}
	return tx.Commit()
}

func (s *Store) RequestOutcome(id string) (state, result string, err error) {
	v, err := s.schemaVersion()
	if err != nil || v < 23 {
		return
	}
	err = s.db.QueryRow("SELECT state,result FROM request_journal WHERE id=?", id).Scan(&state, &result)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

// JournalEntry exposes only generated operation metadata, never arguments.
type JournalEntry struct{ ID, Operation, Step, Started, Finished string }

// Open reports a step that can still change what its request achieved. A private
// release that is being removed never goes online, whenever that ends.
func (j JournalEntry) Open() bool { return j.Finished == "" && !j.removing() }

func (j JournalEntry) removing() bool {
	return j.Step == "removing" && (j.Operation == "site.private" || strings.HasSuffix(j.Operation, prepareSuffix))
}

// openJobs is the same in the terms of the database.
const openJobs = "finished_at IS NULL AND NOT (step='removing' AND (operation='site.private' OR operation LIKE '%" + prepareSuffix + "'))"

func (s *Store) RequestJobs(id string) ([]JournalEntry, error) {
	state, _, err := s.RequestOutcome(id)
	if err != nil {
		return nil, err
	}
	if state == "" {
		return nil, errors.New("no committed inventory request")
	}
	rows, err := s.db.Query("SELECT id,operation,step,started_at,COALESCE(finished_at,'') FROM jobs WHERE request_id=? ORDER BY rowid", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []JournalEntry
	for rows.Next() {
		var j JournalEntry
		if err = rows.Scan(&j.ID, &j.Operation, &j.Step, &j.Started, &j.Finished); err != nil {
			return nil, err
		}
		entries = append(entries, j)
	}
	return entries, rows.Err()
}

// commandsEnded reports that a request did nothing but run commands, and that none
// of them still runs.
func (s *Store) commandsEnded(id string) (bool, error) {
	jobs, err := s.RequestJobs(id)
	return err == nil && !slices.ContainsFunc(jobs, func(j JournalEntry) bool { return j.Operation != "site.run" || j.Open() }), err
}

// A crash before BeginRequest has no linked steps, even on a pre-23 host.
func (s *Store) CheckRequestSettled(id string) error {
	v, err := s.schemaVersion()
	if err != nil || v < 23 {
		return err
	}
	var open bool
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs j WHERE j.request_id=? AND
 (j.finished_at IS NULL OR (j.operation='site.migrate' AND j.step='uncertain'
 AND NOT EXISTS (SELECT 1 FROM jobs r WHERE r.target=j.id AND r.operation='site.migration.review' AND r.finished_at IS NOT NULL))))`, id).Scan(&open)
	if err != nil {
		return err
	}
	if open {
		return errors.New("request has unsettled steps, inspect job journal, reconcile the site and review any uncertain migration before acknowledgement")
	}
	return nil
}

func (s *Store) RequestRevision(id string) (int64, error) {
	var rev int64
	err := s.db.QueryRow(`SELECT COALESCE(MAX(r.revision),0) FROM route_changes r
 JOIN jobs j ON j.id=r.job_id WHERE j.request_id=? AND r.committed=1`, id).Scan(&rev)
	return rev, err
}

// Single-site imports extend the existing host. Only a fresh initialization
// or a whole-host restore starts a new inventory identity.
func (s *Store) InventoryID() (string, error) {
	var id string
	err := s.db.QueryRow(`SELECT id FROM jobs WHERE operation IN ('init','host.restore') ORDER BY rowid DESC LIMIT 1`).Scan(&id)
	if err == nil {
		err = uuid.Validate(id)
	}
	return id, err
}

// Older agents bound jobs to the last site import. Accept that UUID only
// when the import belongs to the current host inventory's journal.
func (s *Store) MatchesInventory(bound string) (bool, error) {
	current, err := s.InventoryID()
	if err != nil || bound == current {
		return err == nil, err
	}
	var legacy bool
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs WHERE id=? AND operation='site.restore'
 AND rowid > (SELECT rowid FROM jobs WHERE id=?))`, bound, current).Scan(&legacy)
	return legacy, err
}

type PriorRequest struct {
	Target, State, Result, Started, Finished string
	Fingerprint                              []byte
}

func (s *Store) PriorRequest(id string) (p PriorRequest, err error) {
	v, err := s.schemaVersion()
	if err != nil || v < 23 {
		return p, err
	}
	digest := "fingerprint"
	if v == 23 {
		digest = "NULL"
	}
	err = s.db.QueryRow(`SELECT target,state,result,started_at,COALESCE(finished_at,''),`+digest+` FROM request_journal WHERE id=?`, id).Scan(&p.Target, &p.State, &p.Result, &p.Started, &p.Finished, &p.Fingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

// Keep the original candidate's request ID. Commit a separate receipt in
// the same transaction that records the discard.
func (s *Store) recordDiscard(tx *sql.Tx, candidate string) error {
	if s.request == "" {
		return nil
	}
	return change(tx, `INSERT INTO jobs(id,operation,target,step,finished_at,request_id)
 VALUES(?,'site.discard',?,'discarded',CURRENT_TIMESTAMP,?)`, uuid.NewString(), candidate, s.request)
}

func (s *Store) RequestOperation(id string) (string, error) {
	var op string
	err := s.db.QueryRow("SELECT operation FROM request_journal WHERE id=?", id).Scan(&op)
	return op, err
}

// Record the drain decision before signalling the first process. A crash
// here needs reconciliation, even if no power intent was committed yet.
func (s *Store) RecordDrain(id string) error {
	_, err := s.db.Exec(`INSERT INTO jobs(id,operation,target,step,finished_at,request_id) VALUES(?,'site.drain',?,'intent',CURRENT_TIMESTAMP,?)`, uuid.NewString(), id, s.request)
	return err
}

// Results of an update that did not switch. The first leaves a checked
// private release for the operator to activate or discard.
const (
	UpdateReady       = "ready_to_continue"
	UpdateNotSwitched = "nothing switched"
)

// MigratedNotSwitched is the result of a promotion that ended after its saved
// migration ran in production: the old version still serves, with the changed
// database. A known reason may follow it.
const MigratedNotSwitched = "migrated_not_switched"

// UpdateSteps names the open or finished step of each recorded part.
type UpdateSteps struct {
	Candidate, Step string
	Pulled          bool
	Switched        bool
}

func (s *Store) UpdateSteps(id string) (u UpdateSteps, err error) {
	// The version of a static site has its files as soon as it is recorded.
	err = s.db.QueryRow(`SELECT id,step,EXISTS(SELECT 1 FROM local_images WHERE job_id=jobs.id) OR EXISTS(SELECT 1 FROM route_artifacts WHERE job_id=jobs.id) FROM jobs
 WHERE request_id=? AND operation='site.private' ORDER BY rowid DESC LIMIT 1`, id).Scan(&u.Candidate, &u.Step, &u.Pulled)
	if errors.Is(err, sql.ErrNoRows) {
		return u, nil
	}
	if err != nil {
		return u, err
	}
	rev, err := s.RequestRevision(id)
	u.Switched = rev > 0
	return u, err
}

// stoppedStage names what the commands of an update did when it stopped there.
// Without a saved set it was a migration of Laravel.
func (s *Store) stoppedStage(request string) (string, error) {
	v, err := s.RequestVersion(request)
	if err != nil {
		return "", err
	}
	if v.ID == "" {
		c, err := s.RequestChange(request)
		if err == nil && c.Options == CommandOptions {
			return UpdateNotSwitched, nil
		}
		return MigrationFailed, err
	}
	code, err := s.CommandOutcome(request)
	if err == nil && code == "" {
		code = UpdateNotSwitched
	}
	return code, err
}

// RestartOutcome reads the end of a restart, a rollback or a promotion that did
// not switch. Only its commands can have changed data, and they say so.
func (s *Store) RestartOutcome(id string) (state, result string, err error) {
	jobs, err := s.RequestJobs(id)
	if err != nil {
		return "", "", err
	}
	for _, j := range jobs {
		if j.Open() || j.Operation == "site.private" && j.Step == "ready" {
			return "review", "interrupted request: inspect journal and site state", nil
		}
	}
	if len(jobs) == 0 {
		return "failed", "refused before changes", nil
	}
	return "failed", UpdateNotSwitched, nil
}

// UpdateOutcome reads what an update achieved from its own steps. It knows
// no more than they prove, so an open step always needs a review.
func (s *Store) UpdateOutcome(id string) (state, result string, err error) {
	jobs, err := s.RequestJobs(id)
	if err != nil {
		return "", "", err
	}
	rev, err := s.RequestRevision(id)
	if err != nil {
		return "", "", err
	}
	review := func() (string, string, error) {
		return "review", "interrupted request: inspect journal and site state", nil
	}
	if rev > 0 {
		return review()
	}
	c, err := s.RequestChange(id)
	if err != nil {
		return "", "", err
	}
	stage := func(name string) string {
		for _, v := range c.Stages {
			if v.Name == name {
				return v.State
			}
		}
		return ""
	}
	// Plugins and themes that changed in the folders of the site have no version.
	direct := stage("wordpress") != "" && stage("check") == ""
	if direct && stage("wordpress") == "done" {
		return "succeeded", "complete", nil
	}
	releases, quiet := 0, 0
	result = UpdateNotSwitched
	for _, j := range jobs {
		if j.Open() {
			return review()
		}
		switch {
		case j.Operation == "site.private":
			releases++
			if j.Step == "ready" {
				result = UpdateReady
			} else if j.Step != "failed" && j.Step != "discarded" && !j.removing() {
				return review()
			}
		case j.Operation == "site.migrate", j.Operation == "site.run", j.Operation == DeleteFolderOp, j.Operation == commandOp, j.Operation == planCommandsOp, j.Operation == filesOp, j.Operation == "site.discard" && j.Step == "discarded":
			// The planned stage below tells whether the migration finished.
			if j.Operation == "site.run" || j.Operation == DeleteFolderOp {
				quiet++ // These also come before a version.
			}
		case j.Operation != "site.activate" || j.Step != "failed":
			return review()
		}
	}
	if releases > 1 || releases == 0 && len(jobs) > quiet && !direct {
		return review()
	}
	if state := stage("wordpress"); state != "" && state != "done" && !direct {
		if result == UpdateReady {
			return review()
		}
		if state != "planned" {
			result = WordPressDatabaseFailed
		}
	}
	for _, v := range c.Stages {
		if v.Name == "migrate" && v.State != "done" {
			if result == UpdateReady {
				return review() // Its release must not stay behind.
			}
			if v.State != "planned" {
				if result, err = s.stoppedStage(id); err != nil {
					return "", "", err
				}
			}
		}
	}
	return "failed", result, nil
}
