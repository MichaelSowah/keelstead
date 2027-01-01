// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"github.com/keelstead/keelstead/internal/site"
	"net/http"
	"strconv"
	"strings"
)

// These are the entire public read contract. Keep the socket payloads
// separate from internal inventory records, runtime inspection and CLI jobs.
type Summary struct {
	ID       string `json:"id"`
	Domain   string `json:"domain"`
	Type     string `json:"type"`
	Revision int64  `json:"revision"`
	// Private is a site that only a signed-in operator can open. It was
	// never put online.
	Private bool `json:"private,omitempty"`
}

// SiteItem is one row of the site list. Workers is "none", "healthy",
// "below-target" or "unknown" when the container engine could not be
// inspected in time; the list never waits for a busy engine.
type SiteItem struct {
	ExpiryAlert string `json:"expiryAlert,omitempty"`
	PHPVersion  string `json:"phpVersion,omitempty"`
	Summary
	// Environment is "production" or "staging".
	Environment  string  `json:"environment"`
	State        string  `json:"state"`
	LastBackupAt *string `json:"lastBackupAt"`
	// Restored is a copy from a backup that is still private.
	Restored bool   `json:"restored,omitempty"`
	Workers  string `json:"workers"`
	// Cron jobs that are on and whose last three runs failed, by name.
	CronFailing []string `json:"cronFailing,omitempty"`
	// When the first of the site's own certificates in use ends. Automatic
	// ones renew themselves and do not count.
	CertificateExpiresAt string `json:"certificateExpiresAt,omitempty"`
	// NewAddress is what DNS gives now for the service of a proxy.
	NewAddress *FoundAddress `json:"newAddress,omitempty"`
}
type Page struct {
	Items      []SiteItem `json:"items"`
	NextCursor string     `json:"nextCursor"`
}

// Worker is one worker group. DrainSeconds is how long a stopping worker
// may finish its current job. Commands never leave the agent.
type Worker struct {
	Unknown      int    `json:"unknown,omitempty"`
	Group        string `json:"group"`
	Desired      int    `json:"desired"`
	Running      int    `json:"running"`
	DrainSeconds int    `json:"drainSeconds"`
}
type Environment struct {
	PHPVersion  string `json:"phpVersion,omitempty"`
	Environment string `json:"environment,omitempty"`
	Summary
	State          string  `json:"state"`
	SchedulerState string  `json:"schedulerState"`
	LastBackupAt   *string `json:"lastBackupAt"`
	// The newest backup of this site alone did not succeed.
	BackupFailed bool      `json:"backupFailed,omitempty"`
	Workers      []Worker  `json:"workers"`
	Recovery     *Recovery `json:"recovery"`
	// The version online came from CI, which did not run the saved commands.
	CISkipped bool `json:"ci_skipped_commands,omitempty"`
	// Disk is nil without a limit.
	Disk *DiskLimit `json:"disk,omitempty"`
}

// Recovery is what a restore left for an operator to do. It is nil for a
// site with no private recovery and no saved process to review.
//
// Private is true until public cutover; PublicName is the name the site
// returns to. Cutover is the first blocker known from stored state:
// "not_eligible" (a staging copy or no production release), "pending_change"
// (an open deployment or settings change), "stop_web" (the private web
// container still runs), "name_taken" (another site holds the public name)
// or "check" (none known; backup cutover --check decides). It is empty
// after cutover.
//
// Suspended lists the saved processes still to review, or is nil when they
// cannot be read. Commands never leave the agent.
type Recovery struct {
	Private    bool             `json:"private"`
	PublicName string           `json:"publicName"`
	Cutover    string           `json:"cutover"`
	Suspended  []SuspendedGroup `json:"suspended"`
}

// SuspendedGroup is one saved worker group or scheduler. State is
// "suspended" (a worker group that can resume after cutover), "name-in-use"
// (a running group already has its name) or "manual-enable" (a scheduler,
// enabled separately). Group and Replicas are empty for the scheduler.
// DrainSeconds is the saved stop limit.
type SuspendedGroup struct {
	Role         string `json:"role"`
	Group        string `json:"group"`
	Replicas     int    `json:"replicas"`
	DrainSeconds int    `json:"drainSeconds"`
	State        string `json:"state"`
}

// Release is one published revision of a site. Action is "deploy",
// "rollback", "promote", "cutover", "publish", "restart", "runtime" or "other"; Visibility is
// "public" or "local"; Source is "ci" or "operator". Image references and
// actor IDs never leave the agent.
type Release struct {
	Revision    int64  `json:"revision"`
	PublishedAt string `json:"publishedAt"`
	Action      string `json:"action"`
	Visibility  string `json:"visibility"`
	Source      string `json:"source"`
	Live        bool   `json:"live"`
	Folder      string `json:"folder"`
	Label       string `json:"label"`
	// Code is where a version from files came from. Kept says whether its files
	// are still here. Without them, only a new deployment brings it back.
	Code *Code `json:"code,omitempty"`
	Kept *bool `json:"kept,omitempty"`
	// Person is who published it. Request is the job of the queue that did, which the
	// agent needs to find the person.
	Person  *PersonRef `json:"person,omitempty"`
	Request string     `json:"-"`
}

// ReleaseList holds the newest published revisions, newest first.
type ReleaseList struct {
	Items []Release `json:"items"`
}

// Domain is one address of a site and the certificate local Caddy presents
// for it. Status is "issued", "expiring", "invalid", "none" (never published)
// or "unknown"; Issuer is "letsencrypt", "zerossl", "local", "other" or empty.
// A name can also be "waiting" for its first certificate. For an imported one
// Issuer is the name in it, and 30 days before its end it is "renew_by_hand".
type Domain struct {
	Domain    string  `json:"domain"`
	Status    string  `json:"status"`
	Issuer    string  `json:"issuer"`
	ExpiresAt *string `json:"expiresAt"`

	// Name is Domain again, as in the requests. Mode is "serve" or "redirect",
	// Source "automatic" or "imported", and DNS "here", "elsewhere", "missing"
	// or "unknown". Fingerprint is the SHA-256 of the certificate.
	Name        string `json:"name,omitempty"`
	Main        bool   `json:"main,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Source      string `json:"source,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	DNS         string `json:"dns,omitempty"`
}

// DomainList holds a site's names, the main one first.
type DomainList struct {
	Items []Domain `json:"items"`
}

// Database is one managed database of a site. Engine is "postgresql-16";
// Status is "ready" or "incomplete" (provisioning stopped). SizeBytes is null
// when the size could not be read in time or the database is incomplete. A
// password never leaves the agent.
type Database struct {
	Access  string `json:"access,omitempty"`
	Applied bool   `json:"applied,omitempty"`
	Name    string `json:"name"`
	// ConnectionDatabase is the name on the database server. It differs from
	// Name when it was made from an ID.
	ConnectionDatabase string `json:"connectionDatabase"`
	Engine             string `json:"engine"`
	// Migrations run in the main database only.
	Main  bool   `json:"main"`
	Owner string `json:"owner"`
	// The names of the variables the site gets, never their values.
	Variables []string `json:"variables"`
	// Every login, the owner and the application's own first.
	Users []DatabaseUser `json:"users"`
	// Status is ready, provisioning while a request makes it, or incomplete.
	// Until it is ready, every action that needs a whole database is refused
	// with database_incomplete. The same creation finishes an incomplete one.
	Status    string `json:"status"`
	SizeBytes *int64 `json:"sizeBytes"`
	// Removing means that the operator began to remove it in the terminal and
	// must finish it there. Status is then "incomplete".
	Removing bool `json:"removing,omitempty"`
	// Whether Deploy update can run Laravel migrations: empty when the active
	// image is no Laravel application, "ready", "own_connection" when the
	// site does not use the names Keelstead supplies, or "unverified".
	Migrations string `json:"migrations,omitempty"`
}

// DatabaseUser is one login of a database, never with a password. Permission
// is owner, application, read, write or migration. Keelstead itself uses the
// first two. Status is ready, or incomplete when a change must be repeated.
type DatabaseUser struct {
	Name       string `json:"name"`
	Permission string `json:"permission"`
	System     bool   `json:"system"`
	Status     string `json:"status"`
	// PendingAction is the change to repeat: adding, removing or password. It
	// is empty for a login that waits for its database.
	PendingAction string `json:"pendingAction,omitempty"`
}

// DatabaseList holds a site's managed databases; empty when it has none.
type DatabaseList struct {
	Items []Database `json:"items"`
}

// RecoveryPoint is one of a site's local encrypted backups. Check is
// "passed" or "failed" from the latest `keelstead backup verify`, or
// "unchecked". Offsite is true after a confirmed off-site copy. Checksums
// and archive contents never leave the agent.
type RecoveryPoint struct {
	ID          string `json:"id"`
	CompletedAt string `json:"completedAt"`
	SizeBytes   int64  `json:"sizeBytes"`
	Offsite     bool   `json:"offsite"`
	Check       string `json:"check"`
	// Kept has the kept folders in which something needs a look.
	KeptWarnings
}

// KeptWarnings has the first kept folders of a backup with such warnings.
// KeptMore is the number of the others.
type KeptWarnings struct {
	Kept     []KeptWarning `json:"kept,omitempty"`
	KeptMore int           `json:"keptMore,omitempty"`
}

// KeptWarning is a kept folder in a backup that lacks some of its files, or has
// them only as they were while they changed. NotSaved and Changed are the
// numbers of all, and Count is their sum. Files has the first of both kinds.
// With Uploads it is about the uploads of the site.
type KeptWarning struct {
	Site     string     `json:"site"`
	Folder   string     `json:"folder"`
	Uploads  bool       `json:"uploads,omitempty"`
	Count    int        `json:"count"`
	NotSaved int        `json:"notSaved"`
	Changed  int        `json:"changed"`
	Files    []KeptFile `json:"files"`
}

// KeptFile is one entry. Saved is true only for the Reason changed. The others
// are not in the backup: link, hard_link, special, mount, deep, name and
// replaced. Text says it for each of them. The site chose the path, so only show
// it. It is cut if it is long.
type KeptFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Text   string `json:"text"`
	Saved  bool   `json:"saved"`
}

// The states of a schedule. HealthText says why it is not only active.
const (
	ScheduleActive    = "active"
	ScheduleAttention = "attention"
	ScheduleFailed    = "failed"
	ScheduleDisabled  = "disabled"
)

// BackupSchedule is the timer of a site or the server, with all of its
// settings. Daily is HH:MM in UTC, and empty if it runs hourly or weekly.
type BackupSchedule struct {
	LastFailed   bool   `json:"lastFailed,omitempty"`
	Installed    bool   `json:"installed"`
	Enabled      bool   `json:"enabled"`
	Inconsistent bool   `json:"inconsistent"`
	Next         string `json:"next,omitempty"`
	Last         string `json:"last,omitempty"`
	Daily        string `json:"daily"`
	Offsite      bool   `json:"offsite"`
	// To is the ID of the destination of an offsite schedule.
	To         string           `json:"destinationId,omitempty"`
	Active     bool             `json:"active"`
	Settings   ScheduleSettings `json:"settings"`
	Health     string           `json:"health"`
	HealthText string           `json:"healthText"`
}

// BackupList holds a site's newest recovery points and its schedule, or
// null when it has none.
type BackupList struct {
	Items    []RecoveryPoint `json:"items"`
	Schedule *BackupSchedule `json:"schedule"`
	// Destinations are the places to choose from, only with ID and name.
	Destinations []DestinationName `json:"destinations"`
	ScheduleFacts
}

// ScheduleFacts are for the form of a schedule. Stats is null if they cannot be
// read. Upgrade is the command to run before anything but daily and Manual.
type ScheduleFacts struct {
	Stats   *ScheduleStats `json:"scheduleStats"`
	Upgrade string         `json:"scheduleUpgrade,omitempty"`
}

// SiteSettings are the settings Keelstead stores for a site. Port and
// MemoryMiB are 0 and Variables empty for static and proxy sites; SPA only
// applies to static sites. Variables carry names and the secret flag from
// the latest settings revision; values, images and proxy addresses never
// leave the agent. Pending means that revision is not live yet.
type SiteSettings struct {
	SavedConfig   int64      `json:"savedConfig"`
	ActiveConfig  int64      `json:"activeConfig"`
	Mount         string     `json:"mount"`
	ProcessMount  string     `json:"processMount"`
	Managed       []string   `json:"managed,omitempty"`
	Total         int        `json:"total"`
	Port          int        `json:"port"`
	HealthPath    string     `json:"healthPath"`
	MemoryMiB     int64      `json:"memoryMiB"`
	LiveMemoryMiB *int64     `json:"liveMemoryMiB"`
	Uploads       bool       `json:"uploads"`
	SPA           bool       `json:"spa"`
	Variables     []Variable `json:"variables"`
	Pending       bool       `json:"pending"`
	Folder        SiteFolder `json:"folder"`
	// Port, health path, memory and grace period, running and saved.
	Runtime *RuntimeSettings `json:"runtime,omitempty"`
}

// SiteFolder is what the active release serves from or starts in. Active is
// empty for the default. Base is the image's own working directory, empty
// when unknown. Ready is false until the inventory can save a choice.
type SiteFolder struct {
	Ready  bool    `json:"ready"`
	Active string  `json:"active"`
	Base   string  `json:"base"`
	Files  *Served `json:"files"`
}

// Variable is an application setting. Value is set only for one that is no
// secret. Hidden means that it was saved before values could be shown again:
// saving it once more shows it. Pending means that the running version does
// not use it yet.
type Variable struct {
	Name    string  `json:"name"`
	Secret  bool    `json:"secret"`
	Value   *string `json:"value"`
	Hidden  bool    `json:"hidden"`
	Pending bool    `json:"pending"`
	// From is the variable of the site's database that this one is filled from.
	From string `json:"from,omitempty"`
}

// ServerFacts are the host's fixed facts and readings taken for this
// request. System is "ubuntu-24.04" or "other". Hostname is a lowercase
// RFC 1123 name, or "" when the host's name is not one. A reading that
// could not be taken is null; Keelstead keeps no history.
type ServerFacts struct {
	Hostname   string   `json:"hostname"`
	System     string   `json:"system"`
	CPUs       int      `json:"cpus"`
	CPUPercent *float64 `json:"cpuPercent"`
	Memory     *Usage   `json:"memory"`
	Disk       *Usage   `json:"disk"`
	Load1      *float64 `json:"load1"`
}

// HistoryRanges are the chart ranges, each split into 60 points.
var HistoryRanges = map[string]int{"1h": 60, "6h": 360, "24h": 1440, "7d": 10080}

// MetricHistory is one chart range: Points runs oldest first, each the
// average of StepSeconds ending at End plus its offset. A point is null when
// nothing was recorded, such as while the agent was stopped. Memory and disk
// are percentages of their totals.
type MetricHistory struct {
	Range       string         `json:"range"`
	End         string         `json:"end"`
	StepSeconds int            `json:"stepSeconds"`
	Points      []*MetricPoint `json:"points"`
}
type MetricPoint struct {
	CPUPercent    *float64 `json:"cpuPercent"`
	MemoryPercent *float64 `json:"memoryPercent"`
	DiskPercent   *float64 `json:"diskPercent"`
	Load1         *float64 `json:"load1"`
}

// LogPage is one page of a site's application output for one UTC day,
// oldest line first. This is the only read that returns free text: each
// line is redacted on the server like keelstead site logs. Status is "ok",
// "container_only" (a static or proxy site), "not_deployed" or "missing"
// (no container). NextCursor reads older lines of the same day. Truncated
// is set when the byte cap left the page short of the lines asked for.
type LogPage struct {
	Status     string    `json:"status"`
	Lines      []LogLine `json:"lines"`
	NextCursor string    `json:"nextCursor"`
	Truncated  bool      `json:"truncated"`
}

// LogLine is one line: Stream is "out" or "err", or "cron" for the runs of the
// cron jobs. Those have the job in front of the text.
type LogLine struct {
	Time   string `json:"time"`
	Stream string `json:"stream"`
	Text   string `json:"text"`
}

// LogLimits are the line counts a page may ask for; LogBytes caps the
// JSON-encoded text of one page, so the reply stays within MaxReply.
var LogLimits = map[string]int{"5": 5, "10": 10, "100": 100, "500": 500, "1000": 1000, "10000": 10000}

const LogBytes = 1 << 20

// CronLogs ends the view of a page that shows the runs of the cron jobs
// instead of the application.
const CronLogs = "/cron"

// LogView splits a logs view into its day and line count.
func LogView(view string) (day string, lines int, ok bool) {
	day, count, _ := strings.Cut(strings.TrimSuffix(view, CronLogs), "/")
	lines = LogLimits[count]
	return day, lines, (day == "today" || day == "yesterday") && lines > 0
}

// ServerSettings are the running release and recovery state. Version is the
// agent's build version. The schemas are the inventory and queue database
// versions. Recovery is "confirmed" when the off-host recovery export was
// downloaded and its checksum confirmed, or "mounted" when it was written to
// mounted storage; a pending download blocks every read.
type ServerSettings struct {
	Version         string `json:"version"`
	InventorySchema int    `json:"inventorySchema"`
	QueueSchema     int    `json:"queueSchema"`
	Recovery        string `json:"recovery"`
	// Arch is what a program for this server is built for: amd64 or arm64.
	Arch string `json:"arch,omitempty"`
	// Display, Region and TimeZone are what somebody saved about this server, and
	// empty before. The others are read from the server each time. Addresses are
	// the public ones, or those that it has if none is public.
	Display   string   `json:"display"`
	Region    string   `json:"region"`
	TimeZone  string   `json:"timeZone"`
	Hostname  string   `json:"hostname"`
	System    string   `json:"system"`
	Addresses []string `json:"addresses"`
	Hardware  string   `json:"hardware"`
}

// AuditList is the newest audit events, newest first: recorded events from
// the last 90 days and refused requests from the last 24 hours, counted per
// minute and reason. Event is one of AuditEvents. Actor is operator, server
// (the local CLI) or anonymous. Target is an environment ID or "". Job is a
// request ID or "". Outcome is a lowercase code. Count is set for denials.
type AuditList struct {
	Items []AuditEvent `json:"items"`
	// People are all who did something in the part of the log that can be read.
	People []PersonRef `json:"people"`
}
type AuditEvent struct {
	Time     string `json:"time"`
	Event    string `json:"event"`
	Actor    string `json:"actor"`
	Target   string `json:"target"`
	Revision int64  `json:"revision"`
	Job      string `json:"job"`
	Outcome  string `json:"outcome"`
	Count    int    `json:"count"`
	// Fingerprint names the key of CI that the event is about.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Backup is the backup that a schedule deleted.
	Backup string `json:"backup,omitempty"`
	// Account names the SFTP account that the event is about.
	Account string `json:"account,omitempty"`
	// Person is who did it, and About whose account it is about.
	Person *PersonRef `json:"person,omitempty"`
	About  *PersonRef `json:"about,omitempty"`
}

// BackupDeleted is the event of a backup that its schedule deleted.
const BackupDeleted = "backup.deleted"

// AuditEvents are the event codes the audit read returns.
var AuditEvents = map[string]bool{
	"logs-export.all": true, "logs-export.application": true, "logs-export.access": true, "logs-export.errors": true,
	"logs-export.caddy": true, "logs-export.worker": true, "logs-export.cron": true,
	"host-backup.accepted": true, "host-backup.transition": true,
	"site-backup-offsite.accepted": true, "site-backup-offsite.transition": true,
	"host-verify.accepted": true, "host-verify.transition": true,
	"site-verify.accepted": true, "site-verify.transition": true,
	"host-push.accepted": true, "host-push.transition": true,
	"site-push.accepted": true, "site-push.transition": true,
	"site-schedule.accepted": true, "site-schedule.transition": true,
	"host-schedule.accepted": true, "host-schedule.transition": true,
	"site-unschedule.accepted": true, "site-unschedule.transition": true,
	"host-unschedule.accepted": true, "host-unschedule.transition": true,
	BackupDeleted:     true,
	"destination.add": true, "destination.replace": true, "destination.remove": true, "destination.test": true, "disk.limit": true, "server.details": true,

	"worker-scale.accepted": true, "worker-scale.transition": true,
	"worker-disable.accepted": true, "worker-disable.transition": true,
	"scheduler-disable.accepted": true, "scheduler-disable.transition": true,
	"worker-save.accepted": true, "worker-save.transition": true,
	"worker-enable.accepted": true, "worker-enable.transition": true,
	"scheduler-enable.accepted": true, "scheduler-enable.transition": true,
	"env-set.accepted": true, "env-set.transition": true,
	"env-unset.accepted": true, "env-unset.transition": true,
	"database-create.accepted": true, "database-create.transition": true,
	"database-user-add.accepted": true, "database-user-add.transition": true,
	"database-user-password.accepted": true, "database-user-password.transition": true,
	"database-user-remove.accepted": true, "database-user-remove.transition": true,
	"database-app-password.accepted": true, "database-app-password.transition": true,
	"credential-add.accepted": true, "credential-add.transition": true,
	"credential-replace.accepted": true, "credential-replace.transition": true,
	"credential-remove.accepted": true, "credential-remove.transition": true,
	"access-add.accepted": true, "access-add.transition": true,
	"access-replace.accepted": true, "access-replace.transition": true,
	"access-remove.accepted": true, "access-remove.transition": true,
	"source-save.accepted": true, "source-save.transition": true,
	"disk.create": true, "disk.rename": true, "disk.mode": true, "disk.move": true, "disk.copy": true, "disk.compress": true,
	"disk.extract": true, "disk.trash": true, "disk.restore": true, "disk.delete": true, "disk.empty": true, "disk.upload": true,
	"disk.open": true, "disk.download": true, "disk.edit": true, "disk.reset": true,
	"files.upload": true, "files.check": true, "files.stop": true, "files.cancel": true, "files.php": true,
	"domain-add.accepted": true, "domain-add.transition": true,
	"domain-edit.accepted": true, "domain-edit.transition": true,
	"domain-remove.accepted": true, "domain-remove.transition": true,
	"domain-main.accepted": true, "domain-main.transition": true,
	"certificate-install.accepted": true, "certificate-install.transition": true,
	"certificate-automatic.accepted": true, "certificate-automatic.transition": true,
	"commands-save.accepted": true, "commands-save.transition": true,
	"cron-save.accepted": true, "cron-save.transition": true,
	"cron-remove.accepted": true, "cron-remove.transition": true,
	"cron-pause.accepted": true, "cron-pause.transition": true,
	"cron-resume.accepted": true, "cron-resume.transition": true,
	"cron.run": true, "cron.stop": true, "cache.purge": true,
	"ci-allow.accepted": true, "ci-allow.transition": true,
	"ci-commands-on.accepted": true, "ci-commands-on.transition": true,
	"ci.key_add": true, "ci.key_discard": true, "ci.key_stop": true, "ci.address": true, "ci.commands_off": true,
	"ci.install": true, "ci.remove": true, "ci.key": true,
	"sftp-add.accepted": true, "sftp-add.transition": true,
	"sftp-key.accepted": true, "sftp-key.transition": true,
	"sftp-on.accepted": true, "sftp-on.transition": true,
	"messages.email_saved": true, "messages.email_removed": true, "messages.slack_connected": true, "messages.slack_removed": true,
	"alerts.save": true, "alerts.remove": true, "alerts.events": true, "site.check": true,
	"sftp.edit": true, "sftp.off": true, "sftp.remove": true,
	"firewall.on": true, "firewall.off": true, "firewall.add": true, "firewall.edit": true, "firewall.remove": true, "firewall.keep": true, "firewall.undo": true,
	"service.agent": true, "service.api": true, "service.sftp": true,
	"uploads-enable.accepted": true, "uploads-enable.transition": true,
	"routing-apply.accepted": true, "routing-apply.transition": true,
	"protection-save.accepted": true, "protection-save.transition": true,
	"cache-save.accepted": true, "cache-save.transition": true,
	"cloudflare-accept.accepted": true, "cloudflare-accept.transition": true,
	"stage-prepare.accepted": true, "stage-prepare.transition": true,
	"stage-create.accepted": true, "stage-create.transition": true,
	"stage-approve-repository.accepted": true, "stage-approve-repository.transition": true,
	"stage-approve-origin.accepted": true, "stage-approve-origin.transition": true,
	"stage-memory.accepted": true, "stage-memory.transition": true,
	"runtime.accepted": true, "runtime.transition": true,
	"stage-runtime.accepted": true, "stage-runtime.transition": true,
	"stage-launch.accepted": true, "stage-launch.transition": true,
	"stage-root.accepted": true, "stage-root.transition": true,
	"stage-discard.accepted": true, "stage-discard.transition": true,
	"stage-activate.accepted": true, "stage-activate.transition": true,
	"stage-retire.accepted": true, "stage-retire.transition": true, "retire.accepted": true, "retire.transition": true,
	"stage-promote.accepted": true, "stage-promote.transition": true,
	"stage-copy-uploads.accepted": true, "stage-copy-uploads.transition": true,
	"folders-save.accepted": true, "folders-save.transition": true,
	"folder-delete.accepted": true, "folder-delete.transition": true,
	"wordpress-password.accepted": true, "wordpress-password.transition": true,
	"wordpress-updates.accepted": true, "wordpress-updates.transition": true,
	"overlap-save.accepted": true, "overlap-save.transition": true,
	"stage-expire-7.accepted": true, "stage-expire-7.transition": true,
	"stage-expire-14.accepted": true, "stage-expire-14.transition": true,
	"stage-expire-30.accepted": true, "stage-expire-30.transition": true,
	"stage-expire-off.accepted": true, "stage-expire-off.transition": true,
	"stage-expiry.claimed": true, "stage-expiry.blocked": true,
	"stage-seed.accepted": true, "stage-seed.transition": true,
	"reauth.verified": true, "loopback.publish": true,
	"launch.accepted": true, "launch.transition": true,
	"discard.accepted": true, "discard.transition": true,
	"activate.accepted": true, "activate.transition": true,
	"approve-repository.accepted": true, "approve-repository.transition": true,
	"approve-origin.accepted": true, "approve-origin.transition": true,
	"stop.accepted": true, "stop.transition": true,
	"start.accepted": true, "start.transition": true,
	"restart.accepted": true, "restart.transition": true,
	"publish.accepted": true, "publish.transition": true,
	"update.accepted": true, "update.transition": true,
	"memory.accepted": true, "memory.transition": true,

	"setup.accepted": true, "setup.transition": true,
	"setup-continue.accepted": true, "setup-continue.transition": true,
	"register.accepted": true, "register.transition": true, "rollback.accepted": true, "rollback.transition": true,
	"session.login": true, "session.logout": true, "preview.open": true, "wordpress.login": true, "backup.accepted": true, "backup.transition": true,
	"two_factor.on": true, "two_factor.off": true, "two_factor.remove": true,
	"operator.setup_code": true, "account.first": true, "account.add": true, "account.edit": true, "account.role": true, "account.sites": true,
	"account.enable": true, "account.disable": true, "account.password": true, "account.remove": true, "account.notify": true, "sessions.end": true,
	"operator.create": true, "operator.reset": true, "operator.revoke": true, "sessions.revoke": true,
	"api.enable": true, "api.disable": true, "panel.on": true, "panel.off": true, "panel.save": true, "denial": true,
}

// ServerBackups are the whole-server recovery points and daily schedule,
// whether an off-site destination is configured, and the retired sites.
// Offsite is "configured", "missing" or "invalid"; its address and token
// never leave the agent.
type ServerBackups struct {
	Items        []RecoveryPoint   `json:"items"`
	Schedule     *BackupSchedule   `json:"schedule"`
	Offsite      string            `json:"offsite"`
	Retired      []RetiredSite     `json:"retired"`
	Destinations []DestinationName `json:"destinations"`
	ScheduleFacts
}

// RetiredSite is a retired environment kept for review. Environment is
// production or staging; PurgePending is true while a purge is unfinished. Kept
// are the paths of the kept folders that still have data of a site from files.
type RetiredSite struct {
	ID           string   `json:"id"`
	Domain       string   `json:"domain"`
	Type         string   `json:"type"`
	Environment  string   `json:"environment"`
	RetiredAt    string   `json:"retiredAt"`
	PurgePending bool     `json:"purgePending"`
	Kept         []string `json:"kept,omitempty"`
}

// DiskUsage splits the data disk into fixed categories: images, backups,
// static, uploads, postgresql, mysql once it is installed, and other. SizeBytes is null when a category
// could not be measured in time; other is then null too.
type DiskUsage struct {
	UsedBytes  int64          `json:"usedBytes"`
	TotalBytes int64          `json:"totalBytes"`
	Categories []DiskCategory `json:"categories"`
}
type DiskCategory struct {
	Name      string `json:"name"`
	SizeBytes *int64 `json:"sizeBytes"`
}

// ServiceList is the services Keelstead installs, the runtimes its sites use and
// the versions of PHP, Node.js and Python for sites from files. Name is caddy, postgresql, mysql once it is installed, docker, agent, api,
// sftp while somebody uses file transfer, or network. State is
// running, stopped, failed or unknown; for network, active or missing.
// Version is digits and dots, or "" when it could not be read.
type ServiceList struct {
	Services        []Service        `json:"services"`
	Runtimes        []RuntimeUse     `json:"runtimes"`
	PHPVersions     []PHPImage       `json:"phpVersions"`
	NodeVersions    []PHPImage       `json:"nodeVersions"`
	PythonVersions  []PHPImage       `json:"pythonVersions"`
	DatabaseEngines []DatabaseEngine `json:"databaseEngines"`
	// Restarting is the service that a restart was asked for, until it is back.
	// Running are the jobs that end first, and RestartFailed says why the last
	// restart did not happen.
	Restarting    string       `json:"restarting,omitempty"`
	RestartFailed string       `json:"restartFailed,omitempty"`
	Running       []RunningJob `json:"running,omitempty"`
}

// DatabaseEngine is a server that a new database can be on. Name is what a
// form sends, postgresql or mysql. Engine is what a database shows. When it is
// not available, Reason is not_installed, with the command for the
// administrator, or stopped.
type DatabaseEngine struct {
	Name      string `json:"name"`
	Engine    string `json:"engine"`
	Version   string `json:"version"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	Command   string `json:"command,omitempty"`
}
type Service struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	MemoryBytes *int64 `json:"memoryBytes"`
	State       string `json:"state"`
}

// RuntimeUse is a runtime major.minor version from the sites' last checked
// releases, or a version a CI template supports (Sites 0, Template true).
// Runtime is php, go, node or python.
type RuntimeUse struct {
	Runtime  string `json:"runtime"`
	Version  string `json:"version"`
	Sites    int    `json:"sites"`
	Template bool   `json:"template"`
}

// Usage is used and total bytes. Disk is the filesystem holding Keelstead's
// data.
type Usage struct {
	UsedBytes  int64 `json:"usedBytes"`
	TotalBytes int64 `json:"totalBytes"`
}

// StageCopy is a production site's private staging copy. ClonedFrom is the
// production revision it was copied from, 0 if unknown. ProductionChanged
// means production has moved on since. Database is "separate" or "none".
type StageCopy struct {
	Summary
	ClonedFrom        int64  `json:"clonedFrom"`
	ProductionChanged bool   `json:"productionChanged"`
	Database          string `json:"database"`
	Uploads           bool   `json:"uploads"`
}

// Staging describes a site's place in its application. A production site
// has Copy or null; a staging copy has Production, its source.
type MigrationFact struct {
	ID      string `json:"id"`
	Applied bool   `json:"applied"`
}
type StageFacts struct {
	Revision  int64             `json:"revision"`
	Release   *Artifact         `json:"release,omitempty"`
	Candidate *PrivateCandidate `json:"candidate,omitempty"`
	Memory    int64             `json:"memoryMiB,omitempty"`
	Config    int64             `json:"config"`
	Ledger    string            `json:"ledger"`
	Egress    string            `json:"egress"`
}
type Staging struct {
	Expiry    string `json:"expiry,omitempty"`
	Deadline  int64  `json:"deadline,omitempty"`
	CopyID    string `json:"-"`
	ParentID  string `json:"-"`
	Clone     string `json:"-"`
	Server    string `json:"-"`
	Inventory string `json:"-"`

	Facts        *StageFacts     `json:"facts,omitempty"`
	HistoryTotal int             `json:"historyTotal,omitempty"`
	History      []MigrationFact `json:"history,omitempty"`
	SourceDigest string          `json:"sourceDigest,omitempty"`

	BaselineID  string `json:"baselineId,omitempty"`
	StageDomain string `json:"stageDomain,omitempty"`
	PolicyID    string `json:"policyId,omitempty"`

	Environment string     `json:"environment"`
	Copy        *StageCopy `json:"copy"`
	Production  *Summary   `json:"production"`
}

// SiteRelease is a release in the server-wide history, with its site.
type SiteRelease struct {
	EnvironmentID string `json:"environmentId"`
	Domain        string `json:"domain"`
	Type          string `json:"type"`
	Release
}

// RecentReleases holds the newest published revisions of all active sites.
type RecentReleases struct {
	Items []SiteRelease `json:"items"`
}

// JobSummary carries only fixed codes, identifiers and times. Queue free
// text, payloads, commands and images never leave the agent.
type JobSummary struct {
	ID            string `json:"id"`
	Operation     string `json:"operation"`
	Scope         string `json:"scope"`
	EnvironmentID string `json:"environmentId"`
	Domain        string `json:"domain"`
	SiteActive    bool   `json:"siteActive"`
	Revision      int64  `json:"revision"`
	Source        string `json:"source"`
	// Person is who asked for it. CI, the terminal and Keelstead itself have none.
	Person       *PersonRef `json:"person,omitempty"`
	State        string     `json:"state"`
	ResultCode   string     `json:"resultCode"`
	Acknowledged bool       `json:"acknowledged"`
	SubmittedAt  string     `json:"submittedAt"`
	StartedAt    string     `json:"startedAt"`
	FinishedAt   string     `json:"finishedAt"`
}
type JobPage struct {
	Total      int          `json:"total"`
	Items      []JobSummary `json:"items"`
	NextCursor string       `json:"nextCursor"`
}
type JobStatus struct {
	CanCancel    bool   `json:"canCancel,omitempty"`
	Archive      string `json:"archiveId,omitempty"`
	SafetyBackup string `json:"safetyBackup,omitempty"`
	// These are about the backup that this job made, also one before an update
	// or a promotion.
	KeptWarnings
	// Push is set for a deployment of CI.
	Push              *CIPush  `json:"push,omitempty"`
	CommittedRevision int64    `json:"committedRevision,omitempty"`
	PendingFollowUps  []string `json:"pendingFollowUps,omitempty"`
	JobSummary
	// Registry is where the image is that a job could not download.
	Registry string `json:"registry,omitempty"`
	// ResultPath is the file that a copy to staging stopped at. The site chose
	// its name, so only show it.
	ResultPath         string `json:"resultPath,omitempty"`
	WaitCode           string `json:"waitCode"`
	BlocksLaterChanges bool   `json:"blocksLaterChanges"`
	HoldID             string `json:"holdId,omitempty"`
	// Only a joined request has stages. Next is what the operator can do
	// after it ended without switching: "continue" or "deploy".
	Stages []Stage `json:"stages,omitempty"`
	Next   string  `json:"next,omitempty"`
	// FilesFrom is set for a setup whose site runs files and no image of its
	// own: "zip", "github" or "ci".
	FilesFrom string `json:"filesFrom,omitempty"`
	// Failure is set if a new version did not answer or did not fit.
	Failure *Failure `json:"failure,omitempty"`
	// Cause is why a promotion stopped after its migration, if it is known.
	Cause string `json:"cause,omitempty"`
	// CandidateID is the private release "continue" is about. A dashboard
	// must act on this one, never on whichever release waits now.
	CandidateID string `json:"candidateId,omitempty"`
	// The saved commands of the version, in the order in which they run.
	Commands []CommandResult `json:"commands,omitempty"`
}

// Stage is one recorded part of a joined request: pending, running, done,
// failed, skipped, or unknown until its job is reviewed.
type Stage struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Code  string `json:"code,omitempty"`
}

// Target names the inventory binding of a queued site job.
type Target struct{ Server, Inventory, Environment, Domain string }

// JobViews are the only job history filters.
var JobViews = map[string]bool{"all": true, "active": true, "review": true, "finished": true}

// MigrationPage accepts canonical one-based page numbers only.
func MigrationPage(view string) (int, int, bool) {
	if view == "" {
		return 1, 25, true
	}
	n, s, ok := strings.Cut(view, "/")
	page, err := strconv.Atoi(n)
	if !ok || err != nil || page < 1 || page > 1000000 || strconv.Itoa(page) != n {
		return 0, 0, false
	}
	switch s {
	case "25", "50", "100":
		size, _ := strconv.Atoi(s)
		return page, size, true
	}
	return 0, 0, false
}

func parseRead(r *http.Request, req *Request) {
	if r.Method != "GET" || r.ContentLength != 0 || r.URL.RawPath != "" || r.URL.ForceQuery {
		return
	}
	if parseCatalogue(r, req) {
		return
	}
	const list = "/api/v1/environments"
	if r.URL.Path == "/api/v1/server/audit" {
		parseAudit(r.URL.RawQuery, req)
		return
	}
	if r.URL.Path == "/api/v1/jobs" {
		parseJobs(r.URL.RawQuery, req)
		return
	}
	if r.URL.Path == list {
		if raw := r.URL.RawQuery; raw != "" {
			cursor, ok := strings.CutPrefix(raw, "cursor=")
			if !ok || len(cursor) != 80 || strings.ContainsAny(cursor, "&;=%") {
				return
			}
			req.Cursor = cursor
		}
		req.Action = "environments"
		return
	}
	if rest, ok := strings.CutPrefix(r.URL.Path, list+"/"); ok {
		for _, suffix := range []string{"staging", "settings", "processes"} {
			if id, ok := strings.CutSuffix(rest, "/"+suffix); ok && len(id) == 36 && !strings.Contains(id, "/") && r.URL.RawQuery != "" {
				if group, ok := strings.CutPrefix(r.URL.RawQuery, "group="); ok && suffix == "processes" && site.ValidGroup(group) {
					req.Action, req.Target, req.View = suffix, id, "group:"+group
					return
				}
				page, sz, both := strings.Cut(r.URL.RawQuery, "&size=")
				view := strings.TrimPrefix(page, "page=") + "/" + sz
				if _, _, valid := MigrationPage(view); both && strings.HasPrefix(page, "page=") && valid {
					req.Action, req.Target, req.View = suffix, id, view
				}
				return
			}
		}
		if id, ok := strings.CutSuffix(rest, "/logs"); ok && len(id) == 36 && !strings.Contains(id, "/") {
			parseLogs(r.URL.RawQuery, id, req)
			return
		}
	}
	if r.URL.Path == "/api/v1/server/history" {
		if value, ok := strings.CutPrefix(r.URL.RawQuery, "range="); ok && HistoryRanges[value] > 0 {
			req.Action, req.View = "server_history", value
		}
		return
	}
	if r.URL.RawQuery != "" {
		return
	}
	if r.URL.Path == "/api/v1/releases" {
		req.Action = "recent_releases"
		return
	}
	if r.URL.Path == "/api/v1/server" {
		req.Action = "server"
		return
	}
	if r.URL.Path == "/api/v1/server/services" {
		req.Action = "services"
		return
	}
	if r.URL.Path == "/api/v1/server/backups" {
		req.Action = "server_backups"
		return
	}
	if r.URL.Path == "/api/v1/server/storage" {
		req.Action = "storage"
		return
	}
	if r.URL.Path == "/api/v1/server/destinations" {
		req.Action = DestinationsRead
		return
	}
	if r.URL.Path == "/api/v1/server/disk-limits" {
		req.Action = DiskLimitsRead
		return
	}
	if r.URL.Path == "/api/v1/server/credentials" {
		req.Action = "credentials"
		return
	}
	if r.URL.Path == "/api/v1/server/access" {
		req.Action = "access"
		return
	}
	if r.URL.Path == "/api/v1/server/settings" {
		req.Action = "server_settings"
		return
	}
	if r.URL.Path == "/api/v1/server/cloudflare" {
		req.Action = CloudflareRead
		return
	}
	if r.URL.Path == "/api/v1/server/messages" {
		req.Action = MessagesRead
		return
	}
	if r.URL.Path == "/api/v1/server/firewall" {
		req.Action = FirewallRead
		return
	}
	if r.URL.Path == "/api/v1/server/panel" {
		req.Action = PanelRead
		return
	}
	if r.URL.Path == "/api/v1/server/ci" {
		req.Action = CIKeysRead
		return
	}
	switch r.URL.Path {
	case "/api/v1/account":
		req.Action = AccountRead
		return
	case "/api/v1/team":
		req.Action = TeamRead
		return
	case "/api/v1/team/resources":
		req.Action = TeamResources
		return
	}
	if rest, ok := strings.CutPrefix(r.URL.Path, list+"/"); ok {
		if id, raw, ok := strings.Cut(rest, "/releases/"); ok {
			n, err := strconv.ParseInt(raw, 10, 64)
			if len(id) == 36 && !strings.Contains(id, "/") && err == nil && ValidRevision(n) && strconv.FormatInt(n, 10) == raw {
				req.Action, req.Target, req.Revision = "release", id, &n
			}
			return
		}
		if id, raw, ok := strings.Cut(rest, "/routing/versions/"); ok {
			n, err := strconv.ParseInt(raw, 10, 64)
			if len(id) == 36 && !strings.Contains(id, "/") && err == nil && ValidRevision(n) && strconv.FormatInt(n, 10) == raw {
				req.Action, req.Target, req.Revision = "routing_version", id, &n
			}
			return
		}
		if id, job, ok := strings.Cut(rest, "/cron/"); ok {
			if job, ok = strings.CutSuffix(job, "/runs"); ok && len(id) == 36 && len(job) == 36 && !strings.Contains(id+job, "/") {
				req.Action, req.Target, req.View = "cron_runs", id, job
			}
			return
		}
		for suffix, action := range map[string]string{"/routing": "routing", "/protection": ProtectionRead, "/cache": CacheRead, "/commands": "commands", "/folders": "folders", "/wordpress": WordPressRead, "/cron": "cron", "/sources": "sources", "/activity": "activity", "/candidate": "candidate", "/ci": "ci", "/ci/access": CIAccessRead, "/sftp": SFTPRead, "/check": SiteCheckRead, "/rollback/preview": "rollback_preview", "/releases": "releases", "/domains": "domains", "/databases": "databases", "/files": "files", "/backups": "backups", "/processes": "processes", "/settings": "settings", "/staging": "staging"} {
			if id, ok := strings.CutSuffix(rest, suffix); ok && len(id) == 36 && !strings.Contains(id, "/") {
				req.Action, req.Target = action, id
				return
			}
		}
	}
	for prefix, action := range map[string]string{list + "/": "environment", "/api/v1/jobs/": "job", "/api/v1/files/uploads/": "upload", "/api/v1/files/checks/": "check"} {
		if id, ok := strings.CutPrefix(r.URL.Path, prefix); ok && len(id) == 36 && !strings.Contains(id, "/") {
			req.Action, req.Target = action, id
			return
		}
	}
}

// Accept day=D and lines=N, both required, and optional source=cron and
// cursor=C, each at most once, in any order, without percent-encoding.
func parseLogs(raw, id string, req *Request) {
	values := map[string]string{}
	for _, part := range strings.Split(raw, "&") {
		key, value, ok := strings.Cut(part, "=")
		if _, seen := values[key]; !ok || seen || strings.ContainsAny(value, "&;=%+/") || key != "day" && key != "lines" && key != "cursor" && key != "source" {
			return
		}
		values[key] = value
	}
	view := values["day"] + "/" + values["lines"]
	if _, _, ok := LogView(view); !ok || strings.HasSuffix(view, CronLogs) {
		return
	}
	if source, ok := values["source"]; ok {
		if source != "cron" {
			return
		}
		view += CronLogs
	}
	if c, ok := values["cursor"]; ok && len(c) != LogCursorSize {
		return
	}
	req.Action, req.Target, req.View, req.Cursor = "logs", id, view, values["cursor"]
}

// LogCursorSize is a 19-digit Unix nanosecond time, a dot and a MAC.
const LogCursorSize = 19 + 1 + 43

// JobView validates the same fixed view/size choices on both sides of the
// management socket. As for LogView, the whole key is bound into the cursor.
func JobView(key string) (view string, size int, ok bool) {
	view, n, sized := strings.Cut(key, "/")
	if !JobViews[view] {
		return "", 0, false
	}
	if !sized {
		return view, 25, true
	}
	switch n {
	case "25":
		return view, 25, true
	case "50":
		return view, 50, true
	case "100":
		return view, 100, true
	}
	return "", 0, false
}

// Accept only view, size and cursor, each at most once, in any order,
// without percent-encoding. Anything else leaves the request invalid.
func parseJobs(raw string, req *Request) {
	view, size, cursor := "all", "", ""
	if raw != "" {
		seen := map[string]bool{}
		for _, part := range strings.Split(raw, "&") {
			key, value, ok := strings.Cut(part, "=")
			if !ok || seen[key] || strings.ContainsAny(value, "&;=%+") {
				return
			}
			seen[key] = true
			switch key {
			case "view":
				if !JobViews[value] {
					return
				}
				view = value
			case "size":
				size = "/" + value
			case "cursor":
				if len(value) != 80 {
					return
				}
				cursor = value
			default:
				return
			}
		}
	}
	if _, _, ok := JobView(view + size); ok {
		req.Action, req.View, req.Cursor = "jobs", view+size, cursor
	}
}
