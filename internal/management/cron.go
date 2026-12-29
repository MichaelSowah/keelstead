// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"slices"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
)

// The queued changes of scheduled jobs. Pause and resume turn one job off and
// on. Saving approves a command, so it always asks for the password.
const (
	SaveCron   = "cron-save"
	RemoveCron = "cron-remove"
	PauseCron  = "cron-pause"
	ResumeCron = "cron-resume"
)

// CronRunNow and CronStop act at once, also while a deployment waits for a job.
// They are not in the queue.
const (
	CronRunNow = "cron_run"
	CronStop   = "cron_stop"
)

// CronAction reports a queued change of a scheduled job.
func CronAction(op string) bool {
	return slices.Contains([]string{SaveCron, RemoveCron, PauseCron, ResumeCron}, op)
}

// DirectCronAction reports one that the agent does at once.
func DirectCronAction(action string) bool {
	return action == CronRunNow || action == CronStop || action == CachePurge
}

// CronRead reports a read of the jobs of a site or of the runs of one job.
func CronRead(action string) bool { return action == "cron" || action == "cron_runs" }

// The fields of a job that a refusal can name.
const (
	FieldCronName     = "name"
	FieldCronSchedule = "schedule"
)

// CronInput is a job as a person enters it. A new one has no ID.
type CronInput struct {
	ID       string       `json:"id,omitempty"`
	Name     string       `json:"name"`
	Schedule string       `json:"schedule"`
	Command  site.Command `json:"command"`
	On       bool         `json:"on"`
}

// CronReview is the part of a review about one job. Next are its next three
// runs. RunsTwice warns that the scheduler of the application does the same.
type CronReview struct {
	ID        string   `json:"id,omitempty"`
	Name      string   `json:"name"`
	Schedule  string   `json:"schedule"`
	Template  string   `json:"template"`
	On        bool     `json:"on"`
	Next      []string `json:"next"`
	RunsTwice bool     `json:"runsTwice,omitempty"`
}

// CronState are the jobs of a site. Paused means that its version changes now,
// and no job starts. Upgrade is the command that makes room for jobs on an
// older server, and then nothing else is set. ClockBackUntil is set while no
// job starts because the clock of the server went back: it is the first minute
// in which jobs start again.
type CronState struct {
	Jobs      []CronJob `json:"jobs"`
	Max       int       `json:"max"`
	Paused    bool      `json:"paused"`
	Scheduler bool      `json:"scheduler"`
	Upgrade   string    `json:"upgrade,omitempty"`

	ClockBackUntil string `json:"clockBackUntil,omitempty"`
}

// CronJob is one job. Approved is false after a restore, until somebody saves
// it with the password. Failing means that its last three runs failed.
type CronJob struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Schedule  string      `json:"schedule"`
	Template  string      `json:"template"`
	Command   CommandLine `json:"command"`
	On        bool        `json:"on"`
	Approved  bool        `json:"approved"`
	Next      []string    `json:"next"`
	Running   bool        `json:"running"`
	Failing   bool        `json:"failing,omitempty"`
	RunsTwice bool        `json:"runsTwice,omitempty"`
	Last      *CronRun    `json:"last"`
}

// CronRun is one run. State is running, ok, failed, timed_out, skipped,
// stopped or interrupted. The answer to Run now can also be waiting: the server
// has no free place yet, and there is no record before it has one. Reason is a
// code: overlap, busy, offline, clock_back or deployment for a skipped run, program_missing or start_failed for one that
// failed before it began, operator or rollback for a stopped one. Duration is
// in seconds. Output is only set in the read of one job, and Cut says that its
// beginning is missing.
type CronRun struct {
	ID       string `json:"id"`
	Start    string `json:"start"`
	Manual   bool   `json:"manual,omitempty"`
	State    string `json:"state"`
	Reason   string `json:"reason,omitempty"`
	ExitCode *int   `json:"exitCode"`
	Duration *int64 `json:"duration"`
	Output   string `json:"output,omitempty"`
	Cut      bool   `json:"outputCut,omitempty"`
}

// CronRuns are the kept runs of one job, the latest first.
type CronRuns struct {
	Runs []CronRun `json:"runs"`
}

// parseCron reads a job as strictly as every other body. What the values mean
// is checked by the review, which can name the field.
func parseCron(raw []byte) (*CronInput, bool) {
	var outer struct {
		Cron json.RawMessage `json:"cron"`
	}
	if json.Unmarshal(raw, &outer) != nil {
		return nil, false
	}
	var in CronInput
	var wire struct {
		Command json.RawMessage `json:"command"`
	}
	f := exactFields(outer.Cron, MaxSetup, &in)
	need := 4
	if f["id"] {
		need++
	}
	if len(f) != need || !f["name"] || !f["schedule"] || !f["command"] || !f["on"] || f["id"] && !backup.ValidID(in.ID) || json.Unmarshal(outer.Cron, &wire) != nil {
		return nil, false
	}
	k := exactFields(wire.Command, MaxSetup, &in.Command)
	return &in, len(k) == 2 && k["text"] && k["limit"]
}

// CronTarget returns the job of a direct action.
func CronTarget(raw []byte) (string, bool) {
	var in struct {
		Job string `json:"jobId"`
	}
	f := exactObject(raw, &in)
	return in.Job, len(f) == 1 && f["jobId"] && backup.ValidID(in.Job)
}
