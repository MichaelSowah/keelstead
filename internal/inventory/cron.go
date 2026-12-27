// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// CronOperation is the journal entry of every change to a scheduled job.
const CronOperation = "site.cron"

const (
	MaxCronJobs = 20
	// MaxCronMinutes is the longest time limit of a run.
	MaxCronMinutes = 24 * 60
)

var (
	ErrCronLimit = errors.New("a site can have at most 20 cron jobs")
	ErrCronName  = errors.New("another cron job of this site has this name")
	// ErrCronUnapproved protects a server from the commands of a backup.
	ErrCronUnapproved = errors.New("save this cron job with your password once before you turn it on")

	errCronBackup = errors.New("invalid cron job in the backup")
	errCronJob    = errors.New("a cron job needs a name of 1 to 64 visible characters, a valid schedule, a command and a time limit of 1 minute to 24 hours")
)

// CronJob is one scheduled command of a site. Approved is false after a
// restore: the archive may come from somebody else's server.
type CronJob struct {
	ID, SiteID, Name, Schedule string
	site.Command
	Enabled, Approved bool
}

// Valid checks what a person entered and returns the schedule and the words.
func (j CronJob) Valid() (site.Schedule, []string, error) {
	schedule, err := site.ParseSchedule(j.Schedule)
	if err != nil {
		return schedule, nil, err
	}
	// The name follows the rule of a command: a character that is invisible or
	// turns the text around is refused.
	if j.Name == "" || j.Name != strings.TrimSpace(j.Name) || !utf8.ValidString(j.Name) || utf8.RuneCountInString(j.Name) > 64 ||
		strings.ContainsFunc(j.Name, func(r rune) bool { return !unicode.IsPrint(r) }) || j.Limit < 1 || j.Limit > MaxCronMinutes {
		return schedule, nil, errCronJob
	}
	words, err := site.CommandWords(j.Text)
	return schedule, words, err
}

const cronColumns = "SELECT id,site_id,name,schedule,command,(seconds+59)/60,enabled,approved FROM cron_jobs"

// CronJobs lists the jobs of a site by name, or of all sites if it is empty.
// An older inventory has none.
func (s *Store) CronJobs(siteID string) ([]CronJob, error) {
	if ready, err := s.CommandsReady(); err != nil || !ready {
		return nil, err
	}
	return cronRows(s.db, siteID)
}

func cronRows(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, siteID string) ([]CronJob, error) {
	rows, err := q.Query(cronColumns+" WHERE ?1='' OR site_id=?1 ORDER BY site_id,name", siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CronJob
	for rows.Next() {
		var j CronJob
		if err = rows.Scan(&j.ID, &j.SiteID, &j.Name, &j.Schedule, &j.Text, &j.Limit, &j.Enabled, &j.Approved); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// CronJob returns one job of a site.
func (s *Store) CronJob(siteID, id string) (CronJob, error) {
	jobs, err := s.CronJobs(siteID)
	if err != nil {
		return CronJob{}, err
	}
	i := slices.IndexFunc(jobs, func(j CronJob) bool { return j.ID == id })
	if i < 0 {
		return CronJob{}, site.ErrMissing
	}
	return jobs[i], nil
}

// SaveCron adds a job, or changes the one with this ID. The caller has checked
// the password, so the job is approved.
func (s *Store) SaveCron(item site.Site, j CronJob) (string, error) {
	added := j.ID == ""
	if added {
		j.ID = uuid.NewString()
	}
	j.Approved = true
	return j.ID, s.changeCron(item, func(tx *sql.Tx) error { return putCron(tx, item, j, added) })
}

func putCron(tx *sql.Tx, item site.Site, j CronJob, added bool) error {
	if !item.Container() {
		return errors.New("only a site with a container runs cron jobs")
	}
	schedule, _, err := j.Valid()
	if err != nil {
		return err
	}
	var count int
	var taken bool
	if err = tx.QueryRow("SELECT count(*),coalesce(max(name=? AND id<>?),0) FROM cron_jobs WHERE site_id=?", j.Name, j.ID, item.ID).Scan(&count, &taken); err != nil {
		return err
	}
	if taken {
		return ErrCronName
	}
	if !added {
		return change(tx, "UPDATE cron_jobs SET name=?,schedule=?,command=?,seconds=?,enabled=?,approved=? WHERE id=? AND site_id=?",
			j.Name, schedule.String(), j.Text, 60*j.Limit, j.Enabled, j.Approved, j.ID, item.ID)
	}
	if count >= MaxCronJobs {
		return ErrCronLimit
	}
	return change(tx, "INSERT INTO cron_jobs(id,site_id,name,schedule,command,seconds,enabled,approved) VALUES(?,?,?,?,?,?,?,?)",
		j.ID, item.ID, j.Name, schedule.String(), j.Text, 60*j.Limit, j.Enabled, j.Approved)
}

// EnableCron turns a job on or off.
func (s *Store) EnableCron(item site.Site, id string, on bool) error {
	j, err := s.CronJob(item.ID, id)
	if err != nil {
		return err
	}
	if on && !j.Approved {
		return ErrCronUnapproved
	}
	return s.changeCron(item, func(tx *sql.Tx) error {
		return change(tx, "UPDATE cron_jobs SET enabled=? WHERE id=? AND site_id=?", on, id, item.ID)
	})
}

// RemoveCron removes a job. Its history is in another file.
func (s *Store) RemoveCron(item site.Site, id string) error {
	return s.changeCron(item, func(tx *sql.Tx) error {
		return change(tx, "DELETE FROM cron_jobs WHERE id=? AND site_id=?", id, item.ID)
	})
}

// changeCron commits a change together with its journal entry.
func (s *Store) changeCron(item site.Site, fn func(*sql.Tx) error) error {
	if ready, err := s.CommandsReady(); err != nil {
		return err
	} else if !ready {
		return s.TooOld(site.CommandsUpgrade)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	job := uuid.NewString()
	if err = change(tx, "INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,?,?,'complete',CURRENT_TIMESTAMP)", job, CronOperation, item.ID); err != nil {
		return err
	}
	if err = s.linkJob(tx, job); err != nil {
		return err
	}
	return s.commitOperation(tx, job)
}

// copyCron gives a new staging copy the jobs of production, turned off.
func copyCron(tx *sql.Tx, version int, source, target site.Site) error {
	if version < RoutingSchemaVersion || !target.Container() {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO cron_jobs(id,site_id,name,schedule,command,seconds,enabled,approved)
 SELECT `+newUUID+`,?,name,schedule,command,seconds,0,approved FROM cron_jobs WHERE site_id=?`, target.ID, source.ID)
	return err
}

// newUUID makes a version 4 ID in SQL.
const newUUID = `lower(hex(randomblob(4))||'-'||hex(randomblob(2))||'-4'||substr(hex(randomblob(2)),2)||'-'||
 substr('89ab',1+(abs(random())%4),1)||substr(hex(randomblob(2)),2)||'-'||hex(randomblob(6)))`

type cronRecord struct {
	Site                    string `json:"site_id"`
	Name, Schedule, Command string
	Seconds                 int
}

// importCron takes the jobs of a backup. They stay off, and need the password
// before they can run.
func (s *Store) importCron(item, source site.Site, records []cronRecord) error {
	if len(records) == 0 {
		return nil
	}
	if ready, err := s.CommandsReady(); err != nil || !ready {
		return errors.Join(err, s.TooOld(site.CommandsUpgrade))
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range records {
		if r.Site != source.ID {
			return errors.New("foreign cron job")
		}
		j := CronJob{ID: uuid.NewString(), Name: r.Name, Schedule: r.Schedule, Command: site.Command{Text: r.Command, Limit: (r.Seconds + 59) / 60}}
		if err = putCron(tx, item, j, true); err != nil {
			return errors.Join(errCronBackup, err)
		}
	}
	return tx.Commit()
}

// PauseCron keeps new runs of a site from starting while its version changes.
// The holder is this program: a later one can tell what a killed one left.
func (s *Store) PauseCron(siteID string) error {
	if ready, err := s.CommandsReady(); err != nil || !ready {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO cron_pauses(site_id,source,holder) VALUES(?,'change',?)
 ON CONFLICT(site_id,source) DO UPDATE SET holder=excluded.holder`, siteID, s.cronHolder())
	return err
}

func (s *Store) cronHolder() string {
	if s.holder == "" {
		s.holder = uuid.NewString()
	}
	return s.holder
}

// ResumeCron ends the pause of a site, whoever began it, unless a command of a
// deployment still runs.
func (s *Store) ResumeCron(siteID string) error {
	if ready, err := s.CommandsReady(); err != nil || !ready {
		return err
	}
	_, err := s.db.Exec("DELETE FROM cron_pauses WHERE site_id=? AND source='change' AND NOT EXISTS(SELECT 1 FROM command_steps WHERE state='started')", siteID)
	return err
}

// ReleaseCron ends the pauses of this program, or with all those of any other
// one. The caller holds the host and has no unfinished change. The command of a
// deployment can outlive its agent, and then nothing starts beside it.
func (s *Store) ReleaseCron(all bool) error {
	if ready, err := s.CommandsReady(); err != nil || !ready || !all && s.holder == "" {
		return err
	}
	_, err := s.db.Exec("DELETE FROM cron_pauses WHERE source='change' AND (?1 OR holder=?2) AND NOT EXISTS(SELECT 1 FROM command_steps WHERE state='started')", all, s.holder)
	return err
}

// CronPaused reports a site whose version changes, or any site if it is empty.
func (s *Store) CronPaused(siteID string) (paused bool, err error) {
	if ready, e := s.CommandsReady(); e != nil || !ready {
		return false, e
	}
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM cron_pauses WHERE source='change' AND (?1='' OR site_id=?1))", siteID).Scan(&paused)
	return
}

// RollingBack reports an open switch of a site to its previous version.
func (s *Store) RollingBack(siteID string) (found bool, err error) {
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM route_changes r JOIN jobs j ON j.id=r.job_id
 WHERE r.site_id=? AND j.operation='site.rollback' AND j.finished_at IS NULL)`, siteID).Scan(&found)
	return
}
