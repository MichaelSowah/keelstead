// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const pageSize = 25

// No mutation, raw inventory, CLI job or arbitrary database interface.
type managementReader interface {
	ManagementList(context.Context, string, int) ([]management.SiteItem, error)
	ManagementEnvironment(context.Context, string) (management.Environment, error)
	ManagementRelease(context.Context, string, int64) (management.ReleaseDetail, error)
	ManagementSources(context.Context, string) (management.ApprovedSources, error)
	ManagementCandidate(context.Context, string) (management.CandidateStatus, error)
	ManagementCI(context.Context, string) (management.CIHistory, error)
	ManagementReleases(context.Context, string, int) ([]management.Release, error)
	ManagementRecentReleases(context.Context, int) ([]management.SiteRelease, error)
	ManagementDomains(context.Context, string) ([]management.Domain, error)
	ManagementDatabases(context.Context, string) ([]management.Database, error)
	ManagementBackups(context.Context, string) (management.BackupList, error)
	ManagementSettings(context.Context, string) (management.SiteSettings, error)
	ManagementStagingPage(context.Context, string, int, int) (management.Staging, error)
	ManagementServer(context.Context) (management.ServerFacts, error)
	ManagementServerSettings(context.Context) (management.ServerSettings, error)
	// ManagementLogs reads up to limit lines from since up to, not
	// including, until. Before is the oldest line's time when older lines
	// remain in the window, otherwise zero.
	ManagementLogs(ctx context.Context, id string, since, until time.Time, limit int) (page management.LogPage, before time.Time, err error)
	ManagementHistory(context.Context, string) (management.MetricHistory, error)
	ManagementServices(context.Context) (management.ServiceList, error)
	ManagementServerBackups(context.Context) (management.ServerBackups, error)
	ManagementStorage(context.Context) (management.DiskUsage, error)
	ManagementTarget(context.Context, string, string, string, string) error
}

// wordpressReason is what stopped a job that works in WordPress.
var wordpressReason = regexp.MustCompile(`^wordpress_[a-z_]+$`)

func (a *authenticator) cursor(actor, id string) string {
	return id + "." + base64.RawURLEncoding.EncodeToString(a.s.mac("cursor/"+actor, []byte(id)))
}

func (a *authenticator) read(ctx context.Context, r management.Request) (management.Response, error) {
	var res management.Response
	d := digest(r.Session)
	actor, _, err := a.authenticated(ctx, d, true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return res, err
	}
	if !backup.ValidID(actor) {
		return a.deny(ctx, "session"), nil
	}
	reader, ok := a.queue.host.(managementReader)
	if !ok {
		return res, errors.New("inventory unavailable")
	}
	v, known := visiting(ctx)
	if !known {
		return res, errors.New("no account")
	}
	catalogue := management.CatalogueRead(r.Action)
	list := r.Action == "environments" || r.Action == "jobs"
	// The catalogue validates its own scope, keep count and cursor.
	history := r.Action == "server_history"
	accounts := r.Action == management.AccountRead || r.Action == management.TeamRead || r.Action == management.TeamResources
	bare := accounts || r.Action == "access" || r.Action == "credentials" || r.Action == "recent_releases" || r.Action == "server" || r.Action == "services" || r.Action == "server_backups" || r.Action == "storage" || r.Action == "audit" || r.Action == "server_settings" || r.Action == management.CIKeysRead || r.Action == management.CloudflareRead || r.Action == management.FirewallRead || r.Action == management.PanelRead || management.StorageRead(r.Action) || history
	logs := r.Action == "logs"
	if len(r.Password) != 0 || !catalogue && (!list && !logs && r.Cursor != "" || (list || bare) && r.Target != "" ||
		(r.Action != "staging" && r.Action != "processes" && r.Action != "settings" && r.Action != "audit" && (r.Action == "jobs" || history || logs || r.Action == "cron_runs") != (r.View != "")) ||
		history && management.HistoryRanges[r.View] == 0) {
		return a.deny(ctx, "invalid"), nil
	}
	if !catalogue && !list && !bare && !backup.ValidID(r.Target) {
		return a.deny(ctx, "invalid"), nil
	}
	if r.Action == "settings" || r.Action == "processes" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
	}
	switch r.Action {
	case "catalogue", "host_catalogue", "retention", "backup_capacity":
		res, err = a.catalogueRead(ctx, r, reader, d)
		if errors.Is(err, errCatalogueInput) {
			return a.deny(ctx, "invalid"), nil
		}
	case "environments":
		var after string
		if r.Cursor != "" {
			after, _, _ = strings.Cut(r.Cursor, ".")
			if !backup.ValidID(after) || !hmac.Equal([]byte(r.Cursor), []byte(a.cursor(actor, after))) {
				return a.deny(ctx, "invalid"), nil
			}
		}
		var page management.Page
		page.Items, err = ownSites(ctx, reader, v, after, pageSize+1)
		if len(page.Items) > pageSize {
			page.Items = page.Items[:pageSize]
			page.NextCursor = a.cursor(actor, page.Items[pageSize-1].ID)
		}
		if page.Items == nil {
			page.Items = []management.SiteItem{}
		}
		if err == nil {
			err = a.s.policyAlerts(ctx, page.Items, a.now().Unix())
		}
		res.Page = &page
	case "environment":
		var env management.Environment
		env, err = reader.ManagementEnvironment(ctx, r.Target)
		if err == nil && env.ID != r.Target {
			err = site.ErrMissing
		}
		res.Environment = &env
	case "release", "candidate", "ci", "sources":
		if r.Action == "release" && (r.Revision == nil || !management.ValidRevision(*r.Revision)) {
			return a.deny(ctx, "invalid"), nil
		}
		res, err = deploymentResponse(ctx, reader, r)
	case management.ProtectionRead, management.CloudflareRead, management.CacheRead:
		res, err = a.protectionRead(ctx, r)
	case "routing", "routing_version":
		if (r.Action == "routing_version") != (r.Revision != nil) || r.Revision != nil && !management.ValidRevision(*r.Revision) {
			return a.deny(ctx, "invalid"), nil
		}
		res, err = a.routingRead(ctx, r)
	case "releases":
		var list management.ReleaseList
		list.Items, err = reader.ManagementReleases(ctx, r.Target, pageSize)
		if list.Items == nil {
			list.Items = []management.Release{}
		}
		if err == nil {
			err = a.s.nameReleases(ctx, pointers(list.Items, func(r *management.Release) *management.Release { return r }))
		}
		res.Releases = &list
	case "staging":
		var staging management.Staging
		page, size, ok := management.MigrationPage(r.View)
		if !ok {
			return a.deny(ctx, "invalid"), nil
		}
		staging, err = reader.ManagementStagingPage(ctx, r.Target, page, size)
		if err == nil && staging.CopyID != "" {
			err = a.s.describeExpiry(ctx, &staging, a.now().Unix())
		}
		res.Staging = &staging
	case "processes":
		reader, ok := a.queue.host.(interface {
			ManagementProcesses(context.Context, string, int, int, string) (management.Processes, error)
		})
		if !ok {
			return res, errors.New("process inspection unavailable")
		}
		page, size, valid := management.MigrationPage(r.View)
		group, detail := strings.CutPrefix(r.View, "group:")
		if !valid && !(detail && site.ValidGroup(group)) {
			return a.deny(ctx, "invalid"), nil
		}
		if !detail {
			group = ""
		}
		var procs management.Processes
		procs, err = reader.ManagementProcesses(ctx, r.Target, page, size, group)
		res.Processes = &procs
	case "settings":
		page, size, valid := management.MigrationPage(r.View)
		if !valid {
			return a.deny(ctx, "invalid"), nil
		}
		var settings management.SiteSettings
		settings, err = reader.ManagementSettings(ctx, r.Target)
		if settings.Variables == nil {
			settings.Variables = []management.Variable{}
		}
		settings.Total = len(settings.Variables)
		offset := min((page-1)*size, settings.Total)
		settings.Variables = settings.Variables[offset:min(offset+size, settings.Total)]
		res.Settings = &settings
	case "backups":
		var list management.BackupList
		list, err = reader.ManagementBackups(ctx, r.Target)
		if list.Items == nil {
			list.Items = []management.RecoveryPoint{}
		}
		res.Backups = &list
	case "cron", "cron_runs":
		if res, err = a.cronRead(ctx, r); err == nil && res.Code != "" && res.Code != r.Action {
			return res, nil
		}
		res.Code = r.Action
	case management.CIAccessRead, management.CIKeysRead:
		res, err = a.ciRead(ctx, r)
		if res.CIKeys != nil {
			res.CIKeys.Items = slices.DeleteFunc(res.CIKeys.Items, func(k management.SiteCIKey) bool { return !v.sees(k.EnvironmentID) })
		}
	case management.SFTPRead:
		res, err = a.sftpRead(ctx, r.Target)
	case "commands":
		res.Commands, err = commandState(ctx, reader, r.Target)
	case "folders":
		res.Folders, err = folderState(ctx, reader, r.Target)
	case "databases":
		var list management.DatabaseList
		list.Items, err = reader.ManagementDatabases(ctx, r.Target)
		if list.Items == nil {
			list.Items = []management.Database{}
		}
		res.Databases = &list
	case "domains":
		var list management.DomainList
		list.Items, err = reader.ManagementDomains(ctx, r.Target)
		if list.Items == nil {
			list.Items = []management.Domain{}
		}
		res.Domains = &list
	case "server_history":
		var h management.MetricHistory
		h, err = reader.ManagementHistory(ctx, r.View)
		res.History = &h
	case "logs":
		var reason string
		res.Logs, reason, err = a.logs(ctx, reader, d, r)
		if reason != "" {
			return a.deny(ctx, reason), nil
		}
	case management.WordPressRead, "access", "files", "upload", "check":
		res, err = a.filesRead(ctx, r)
	case "credentials":
		host, ok := a.queue.host.(loginHost)
		if !ok {
			return res, errors.New("credentials unavailable")
		}
		var list management.CredentialList
		list, err = host.ManagementCredentials(ctx)
		if planError(err) == "upgrade_required" {
			return a.upgradeRequired(ctx), nil
		}
		if list.Items == nil {
			list.Items = []management.SavedCredential{}
		}
		res.Registries = &list
	case management.DestinationsRead, management.DiskLimitsRead:
		res, err = a.storageRead(ctx, actor, r)
	case "server_settings":
		var settings management.ServerSettings
		settings, err = reader.ManagementServerSettings(ctx)
		if err == nil {
			settings.QueueSchema, err = a.s.version(ctx, a.s.db)
		}
		settings.Version = Version
		res.ServerSettings = &settings
	case "audit":
		var list management.AuditList
		filter, valid := readAuditFilter(r.View)
		if !valid {
			return a.deny(ctx, "invalid"), nil
		}
		if list.Items, err = a.queue.store.auditEvents(ctx, v, filter, auditPage); err == nil {
			list.People, err = a.queue.store.auditPeople(ctx, v)
		}
		res.Audit = &list
	case management.AccountRead, management.TeamRead, management.TeamResources:
		res, err = a.accountsRead(ctx, r, v)
	case "server_backups":
		var list management.ServerBackups
		list, err = reader.ManagementServerBackups(ctx)
		res.ServerBackups = &list
	case "storage":
		var usage management.DiskUsage
		usage, err = reader.ManagementStorage(ctx)
		res.Storage = &usage
	case "services":
		var list management.ServiceList
		if list, err = reader.ManagementServices(ctx); err == nil {
			err = a.restarting(&list)
		}
		res.Services = &list
	case "server":
		var facts management.ServerFacts
		facts, err = reader.ManagementServer(ctx)
		res.Server = &facts
	case management.FirewallRead:
		res, err = a.firewallRead(ctx)
	case management.PanelRead:
		res, err = a.panelRead(ctx, r)
	case "recent_releases":
		var list management.RecentReleases
		if v.administrator() {
			list.Items, err = reader.ManagementRecentReleases(ctx, pageSize)
		} else if own, ok := reader.(ownReleases); ok {
			list.Items, err = own.ManagementOwnReleases(ctx, slices.Collect(maps.Keys(v.own)), pageSize)
		} else {
			err = errors.New("the releases of one person are unavailable")
		}
		if list.Items == nil {
			list.Items = []management.SiteRelease{}
		}
		if err == nil {
			err = a.s.nameReleases(ctx, pointers(list.Items, func(r *management.SiteRelease) *management.Release { return &r.Release }))
		}
		res.Recent = &list
	case "jobs":
		view, size, valid := management.JobView(r.View)
		if !valid {
			return a.deny(ctx, "invalid"), nil
		}
		key := view + "/" + strconv.Itoa(size)
		before := int64(math.MaxInt64)
		if r.Cursor != "" {
			after, _, _ := strings.Cut(r.Cursor, ".")
			if !backup.ValidID(after) || !hmac.Equal([]byte(r.Cursor), []byte(a.jobCursor(d, key, after))) {
				return a.deny(ctx, "invalid"), nil
			}
			err = a.queue.store.db.QueryRowContext(ctx, "SELECT rowid FROM requests WHERE id=?", after).Scan(&before)
			if errors.Is(err, sql.ErrNoRows) {
				return a.deny(ctx, "invalid"), nil
			}
			if err != nil {
				return res, err
			}
		}
		scan, cancel := context.WithTimeout(ctx, historyBudget)
		res.Jobs, err = a.queue.jobHistory(scan, reader, v, view, size, before, func(id string) string { return a.jobCursor(d, key, id) })
		cancel()
	case "activity":
		scan, cancel := context.WithTimeout(ctx, historyBudget)
		res.Jobs, err = a.queue.siteActivity(scan, reader, r.Target)
		cancel()
	case "job":
		res.Job, err = a.queue.managementJob(ctx, reader, v, r.Target)
	}
	if errors.Is(err, site.ErrMissing) {
		return a.deny(ctx, "not_found"), nil
	}
	if err != nil {
		return management.Response{}, err
	}
	if res.Processes != nil || res.Settings != nil {
		if raw, e := json.Marshal(res); e != nil || len(raw) > 64<<10 {
			return management.Response{}, errors.New("runtime read exceeds budget")
		}
	}
	// Drop a result if the operator logged out, reset access or disabled
	// management while Docker or the inventory was being inspected.
	current, _, err := a.authenticated(ctx, d, false)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (current != actor || !a.serves(r.Host)) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return management.Response{}, err
	}
	res.Code = r.Action
	return res, nil
}

func resultCodes(state string) (string, string) {
	switch state {
	case background:
		return "running", "pending"
	case "queued", "waiting", "running":
		return state, "pending"
	case Success:
		return state, "completed"
	case Failed:
		return state, "failed"
	case Cancelled:
		return state, "cancelled"
	case Review, Switched, "incompatible":
		return state, "review_required"
	default:
		return "unknown", "unknown"
	}
}

func (q *Queue) lockForRead(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	for !q.mu.TryLock() {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
	}
	return true
}

// UpdateReader and SetupReader read the stages of the longer requests from
// the records of the host.
type UpdateReader interface {
	ManagementUpdate(ctx context.Context, id string, planned management.Selection, state, code string) ([]management.Stage, string, string, error)
}
type SetupReader interface {
	ManagementSetup(ctx context.Context, id, environment string, form *management.Setup, state, code string) ([]management.Stage, string, string, error)
}

// SaveReader reads the stages of a request that saves a variable and restarts.
type SaveReader interface {
	ManagementSave(ctx context.Context, id string, restart bool, state, code string) ([]management.Stage, int64, error)
}

// RuntimeReader reads which revision a change of the runtime settings put
// online, and where or why a new version of any request failed.
type RuntimeReader interface {
	ManagementRuntime(ctx context.Context, id string) (revision int64, tried management.Failure, err error)
}

// PushReader tells what CI sent for a job and why it did not go online.
type PushReader interface {
	ManagementPush(ctx context.Context, id string) (*management.CIPush, error)
}

// migratedNotSwitched is what the host reports for a promotion that ended
// after its migration, with the reason behind it if that is known.
const migratedNotSwitched = "migrated_not_switched"

// safetyBackup names the verified backup a request made before it changed a
// database, or is empty.
func safetyBackup(ctx context.Context, reader managementReader, id string) string {
	lookup, ok := reader.(interface {
		ManagementSafety(context.Context, string) (string, error)
	})
	if !ok {
		return ""
	}
	receipt, err := lookup.ManagementSafety(ctx, id)
	if err != nil || !backup.ValidID(receipt) {
		return ""
	}
	return receipt
}

func runtimeAction(op string) bool { return management.StageVerb(op) == "runtime" }

// startsVersion reports a request that may name another port or health path.
func startsVersion(op string) bool {
	return op == "update" || op == "setup" || op == "setup-continue" || management.StageVerb(op) == "launch"
}

// ownReleases lists the newest releases of some sites.
type ownReleases interface {
	ManagementOwnReleases(ctx context.Context, sites []string, limit int) ([]management.SiteRelease, error)
}

// ownSites reads pages of the list until it has enough sites of this person.
func ownSites(ctx context.Context, reader managementReader, v visitor, after string, limit int) ([]management.SiteItem, error) {
	if v.administrator() {
		return reader.ManagementList(ctx, after, limit)
	}
	var out []management.SiteItem
	for {
		items, err := reader.ManagementList(ctx, after, limit)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if v.sees(item.ID) {
				out = append(out, item)
			}
		}
		if len(items) < limit || len(out) >= limit {
			return out[:min(len(out), limit)], nil
		}
		after = items[len(items)-1].ID
	}
}

// folderResult reads what a job says about a folder. Only a copy to staging also
// names the file that it stopped at.
func folderResult(op, result string) (code, path string) {
	if op == copyUploads {
		result, path, _ = strings.Cut(result, ": ")
	}
	if !site.FolderCode(result) {
		return "", ""
	}
	return result, path
}

// managementJob reads a job that the person may see. A dashboard backup whose queue
// row is gone falls back to its own attribution record.
func (q *Queue) managementJob(ctx context.Context, reader managementReader, v visitor, id string) (*management.JobStatus, error) {
	var h historyRow
	err := q.store.db.QueryRowContext(ctx, historySelect+` WHERE r.id=?`, BackupStorageFailure, id).Scan(h.dest()...)
	if errors.Is(err, sql.ErrNoRows) {
		err = q.store.db.QueryRowContext(ctx, `SELECT 0,job,'backup',actor,domain,revision,state,'','','',0,0,
 server,inventory,environment FROM api_backups WHERE job=?1 UNION ALL SELECT 0,job,operation,actor,domain,revision,state,'','','',0,0,server,inventory,coalesce(environment,'') FROM api_actions WHERE job=?1`, id).Scan(h.dest()...)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, site.ErrMissing
	}
	if err != nil {
		return nil, err
	}
	active := false
	if t, ok := h.target(); ok {
		err = reader.ManagementTarget(ctx, t.Server, t.Inventory, t.Environment, t.Domain)
		active = err == nil
		if err != nil && !errors.Is(err, site.ErrMissing) {
			return nil, err
		}
	}
	b := Binding{Server: h.server, Inventory: h.inventory, Environment: h.environment}
	who, err := q.store.people(ctx)
	if err != nil {
		return nil, err
	}
	out := management.JobStatus{JobSummary: h.summary(active, who), WaitCode: "none"}
	if h.state == "queued" || h.state == "waiting" {
		if e := q.store.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM requests WHERE id=? AND actor=? AND `+withdrawable+`)`, id, v.id).Scan(&out.CanCancel); e != nil {
			return nil, e
		}
	}
	if lookup, ok := reader.(PushReader); ok && active && h.actor == CIActor {
		if out.Push, err = lookup.ManagementPush(ctx, id); err != nil {
			return nil, err
		}
	}
	if h.actor != localActor && runnableAction(h.operation) {
		var result string
		if err = q.store.db.QueryRowContext(ctx, "SELECT outcome FROM api_actions WHERE job=?", id).Scan(&result); err != nil {
			return nil, err
		}
		if management.BackupAction(h.operation) && h.state == Success && backup.ValidID(result) {
			out.Archive = result
		}
		if (h.operation == "stop" || h.operation == "activate" || h.operation == "restart" || h.operation == "update" || h.operation == "publish" || h.operation == management.ChangeMainName || runtimeAction(h.operation) || management.VariableAction(h.operation)) && (h.state == Review || h.state == Failed) && (result == "scheduler_drain_pending" || result == "scheduler_legacy") {
			out.ResultCode = result
		}
		if h.state == Success && result == "drain_pending" {
			out.ResultCode = result
		}
		if h.state == Failed {
			// The migration of a promotion comes first, then a known reason.
			reason, migrated := strings.CutPrefix(result, migratedNotSwitched+": ")
			migrated = migrated || result == migratedNotSwitched
			if code, path := folderResult(h.operation, reason); code != "" {
				out.ResultCode, out.ResultPath = code, path
			}
			if wordpressReason.MatchString(reason) || management.ImageResult(reason) {
				out.ResultCode = reason
			}
			if f := management.ParseCapacity(result); f != nil && runtimeAction(h.operation) {
				out.ResultCode, out.Failure = "capacity", f
			}
			switch reason {
			case "image_private", "credential_refused", "credential_exists", "registry_unreachable", "not_found":
				out.ResultCode = reason
				if host, ok := reader.(loginHost); ok && !management.CredentialAction(h.operation) {
					// Without the name the page still says what happened.
					use, _ := host.SiteCredential(ctx, h.environment)
					out.Registry = use.Registry
				}
			case "access_exists", "token_refused", "pending_approval", "rate_limited", "github_unreachable", "prepared_changed":
				out.ResultCode = reason
			case "ready_to_continue", CopyFailed, "transfer_failed", "verification_failed", "backup_failed", "partial_backup", "database_incomplete", "retirement_pending", "domain_taken", "stale_plan", "image_pull_failed", "readiness_failed", "capacity", "storage", "start_failed", "settings_limit", "drain_pending", "worker_drain_pending", "network_capacity", "definition_missing", "php_missing", "artisan_missing", "image_unverified", "managed_setting", "setting_conflict", "draft_expired", "port_reserved", "port_range_overlap", "unavailable", "files_changing",
				"migration_failed", "migration_target", "database_not_empty", "switch_failed", "schedule_failed", "setup_interrupted", "setup_upgrade", "site_stopped", "candidate_pending", "removal_pending", "pdo_pgsql_missing", "php_unsupported",
				"publish_failed", "https_failed", "dns_missing", "dns_unavailable", "settings_pending", "setup_pending",
				"restart_failed", "checks_failed", "upgrade_required", "deployment_required", "user_incomplete", "user_limit", "name_taken", "name_reserved", "database_upgrade", "engine_missing", "mysql_driver_missing",
				"command_failed", "command_timeout", "command_unknown", "program_missing", "commands_unapproved", "commands_finished", "stopped_key", "commands_off", "backup_missing", "copy_not_ready", "migration_doubt", "migration_untested", "migration_needs_deployment", "job_running", "cron_unapproved", "cron_limit",
				"domain_failed", "needs_32", "domain_limit", "certificate_waiting", "key_mismatch", "not_covered", "expired", "chain_broken", "key_protected", "covers_other_site", "still_listed", "draft_changed", "route_failed", "rule_health":
				out.ResultCode = reason
			}
			if migrated {
				if out.ResultCode != "failed" {
					out.Cause = out.ResultCode
				}
				out.ResultCode = migratedNotSwitched
			}
			if h.operation == "stage-promote" {
				out.SafetyBackup = safetyBackup(ctx, reader, id)
			}
		}
		if (h.operation == "rollback" || h.operation == "activate" || h.operation == "stage-promote" || h.operation == "stage-activate" || h.operation == "restart" || h.operation == "update" || h.operation == "publish" || h.operation == management.ChangeMainName) && (h.state == Success || h.state == Switched) {
			out.CommittedRevision = h.revision + 1
			if h.operation == "stage-promote" {
				out.SafetyBackup = safetyBackup(ctx, reader, id)
			}
			if h.state == Switched {
				out.PendingFollowUps = []string{"workers", "scheduler", "cleanup"}
			}
		}
	}
	if lookup, ok := reader.(RuntimeReader); ok && active && h.finished != "" && (runtimeAction(h.operation) || startsVersion(h.operation) || management.NamesFolder(out.ResultCode) || management.NamesFolder(out.Cause)) {
		revision, tried, err := lookup.ManagementRuntime(ctx, id)
		if err != nil {
			return nil, err
		}
		if runtimeAction(h.operation) {
			out.CommittedRevision = revision
			if h.state == Switched {
				out.PendingFollowUps = []string{"workers", "scheduler", "cleanup"}
			}
		}
		if out.ResultCode == "checks_failed" || out.ResultCode == string(site.OriginStatus) || management.HasFailure(out.ResultCode) || management.HasFailure(out.Cause) {
			out.Failure = &tried
		}
	}
	if lookup, ok := reader.(interface {
		ManagementJobBackup(string) (management.KeptWarnings, error)
	}); ok && (active || h.operation == "host-backup") && (h.operation == "backup" || h.operation == "update" || h.operation == "stage-promote" || h.operation == "setup-continue" || management.BackupAction(h.operation)) {
		if out.KeptWarnings, err = lookup.ManagementJobBackup(id); err != nil {
			return nil, err
		}
	}
	if lookup, ok := reader.(UpdateReader); ok && active && h.operation == "update" {
		// The sealed choices are erased when the job ends. By then the host's
		// own records answer for them.
		var planned management.Selection
		if h.finished == "" {
			if j, e := q.store.lookup(id); e == nil {
				r, e := q.store.decodeRequest(&j)
				if e == nil && r.Selection != nil {
					planned = *r.Selection
				}
			}
		}
		code := out.ResultCode
		if code == "failed" {
			code = ""
		}
		if out.Stages, out.Next, out.CandidateID, err = lookup.ManagementUpdate(ctx, id, planned, h.state, code); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(out.Stages, func(v management.Stage) bool { return v.ID == "migrate" }) {
			out.SafetyBackup = safetyBackup(ctx, reader, id)
		}
	}
	if lookup, ok := reader.(SaveReader); ok && active && management.VariableAction(h.operation) {
		restart := false
		if h.finished == "" {
			if j, e := q.store.lookup(id); e == nil {
				r, e := q.store.decodeRequest(&j)
				restart = e == nil && r.Selection != nil && r.Selection.Restart
			}
		}
		code := out.ResultCode
		if code == "failed" {
			code = ""
		}
		if out.Stages, out.CommittedRevision, err = lookup.ManagementSave(ctx, id, restart, h.state, code); err != nil {
			return nil, err
		}
		if h.state == Switched {
			out.PendingFollowUps = []string{"workers", "scheduler", "cleanup"}
		}
	}
	if lookup, ok := reader.(SetupReader); ok && setupAction(h.operation) {
		// Its site may not be registered yet. The host gets the choices, to
		// list the stages ahead, but never a value.
		var form *management.Setup
		if h.operation == "setup" && h.finished == "" {
			if j, e := q.store.lookup(id); e == nil {
				if r, e := q.store.decodeRequest(&j); e == nil && r.Selection != nil && r.Selection.Setup != nil {
					f := r.Selection.Setup.WithoutValues()
					form = &f
				}
			}
		}
		code := out.ResultCode
		if code == "failed" {
			code = ""
		}
		if out.Stages, out.Next, out.FilesFrom, err = lookup.ManagementSetup(ctx, id, h.environment, form, h.state, code); err != nil {
			return nil, err
		}
		if h.operation == "setup-continue" {
			out.SafetyBackup = safetyBackup(ctx, reader, id)
		}
		if h.revision == 0 && slices.ContainsFunc(out.Stages, func(v management.Stage) bool { return v.ID == "online" && v.State == "done" }) {
			out.CommittedRevision = 1
		}
	}
	if active && v.may(rightLogs) { // Commands print what an application logs.
		if out.Commands, err = commandResults(ctx, reader, id, h.operation); err != nil {
			return nil, err
		}
	}
	state := h.state
	err = nil
	switch state {
	case "queued":
		out.BlocksLaterChanges = true
		err = q.queuedRead(ctx, reader, b, &out)
		// An update polls for the host instead of queueing for it.
		if err == nil && out.WaitCode == "none" && claimPhase(h.operation) == "update" {
			var other bool
			err = q.store.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM requests WHERE state IN ('running','background') AND id<>?)", id).Scan(&other)
			if other {
				out.WaitCode = "another_site"
			}
		}
	case "waiting":
		out.BlocksLaterChanges = true
		if !q.lockForRead(ctx) {
			return nil, errors.New("dispatcher busy")
		}
		out.WaitCode = "unknown"
		if q.capture != nil && q.capture.ID == id {
			switch q.captureWait {
			case "writer", "backup_slot":
				out.WaitCode = q.captureWait
			}
		}
		q.mu.Unlock()
	case "running", background:
		_, out.BlocksLaterChanges = q.reservations()[b.Environment]
		out.BlocksLaterChanges = out.BlocksLaterChanges || claimPhase(h.operation) == "update"
	case Review, Switched:
		err = q.store.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM review_holds WHERE id=?)", id).Scan(&out.BlocksLaterChanges)
		if out.BlocksLaterChanges {
			out.HoldID = id
			out.WaitCode = "review_hold"
		}
	case "incompatible":
		out.WaitCode = "unknown"
	case Success, Failed, Cancelled:
	default:
		out.BlocksLaterChanges = true
		out.WaitCode = "unknown"
	}
	return &out, err
}

func (q *Queue) queuedRead(ctx context.Context, reader managementReader, b Binding, out *management.JobStatus) error {
	state := q.blockers()
	var hold, holdName string
	var held, earlier, siteBusy, executor, change bool
	// The main administrator may see any hold on the same binding. It can be
	// older than the public name of the site.
	err := q.store.db.QueryRowContext(ctx, dispatchSQL+`SELECT held,coalesce(hold,''),
 coalesce((SELECT h.domain FROM requests h WHERE h.id=c.hold
 AND json_extract(h.binding,'$.Server')=? AND json_extract(h.binding,'$.Inventory')=?
 AND json_extract(h.binding,'$.Environment')=?),''),
 earlier IS NOT NULL,reserved IS NOT NULL,executor IS NOT NULL,
 EXISTS(SELECT 1 FROM requests e WHERE e.id=c.executor AND e.operation NOT IN ('backup',`+captureOps+`,`+ioOps+`))
 FROM candidates c WHERE id=?`, state.json(), b.Server, b.Inventory, b.Environment, out.ID).Scan(&held, &hold, &holdName, &earlier, &siteBusy, &executor, &change)
	if errors.Is(err, sql.ErrNoRows) {
		out.WaitCode = "unknown"
		return nil
	}
	if err != nil {
		return err
	}
	own := holdName != "" && reader.ManagementTarget(ctx, b.Server, b.Inventory, b.Environment, holdName) == nil
	if !q.lockForRead(ctx) {
		return errors.New("dispatcher busy")
	}
	defer q.mu.Unlock()
	switch {
	case hold != "":
		out.WaitCode = "review_hold"
		if own && backup.ValidID(hold) {
			out.HoldID = hold
		}
	case held:
		out.WaitCode, out.BlocksLaterChanges = "deployment", false
	case earlier:
		out.WaitCode = "older_job"
	case siteBusy:
		out.WaitCode = "site_reserved"
	case change:
		out.WaitCode = "writer"
	case executor:
		out.WaitCode = "backup_slot"
	case q.stopping, q.resting && !q.paused:
		out.WaitCode = "unknown"
	case q.paused:
		out.WaitCode = "paused"
	case q.reason != "":
		out.WaitCode = "dispatch_blocked"
	}
	return nil
}

// The coordinator reports the resource directly. The CLI's human-readable
// admission message is neither persisted here nor used to infer a wait code.
type captureWaitKey struct{}

func ReportCaptureWait(ctx context.Context, slotAcquired bool) {
	if fn, ok := ctx.Value(captureWaitKey{}).(func(bool)); ok {
		fn(slotAcquired)
	}
}

// logs reads one page of a site's output. A cursor is bound to the session,
// site and view and carries the time the next page ends before; the day it
// belongs to stays fixed even after midnight passes. A refusal returns its
// reason.
func (a *authenticator) logs(ctx context.Context, reader managementReader, d [32]byte, r management.Request) (*management.LogPage, string, error) {
	day, limit, ok := management.LogView(r.View)
	if !ok {
		return nil, "invalid", nil
	}
	start := a.now().UTC().Truncate(24 * time.Hour)
	since, until := start, a.now().UTC()
	if day == "yesterday" {
		since, until = start.Add(-24*time.Hour), start
	}
	if r.Cursor != "" {
		stamp, _, _ := strings.Cut(r.Cursor, ".")
		nanos, err := strconv.ParseInt(stamp, 10, 64)
		if err != nil || len(stamp) != 19 || !hmac.Equal([]byte(r.Cursor), []byte(a.logCursor(d, r.Target, r.View, nanos))) {
			return nil, "invalid", nil
		}
		until = time.Unix(0, nanos).UTC()
		since = until.Truncate(24 * time.Hour)
		if until.Equal(since) || until.Before(start.Add(-24*time.Hour)) {
			return nil, "invalid", nil
		}
	}
	if !a.logReads.TryLock() {
		return nil, "busy", nil
	}
	defer a.logReads.Unlock()
	read := reader.ManagementLogs
	if strings.HasSuffix(r.View, management.CronLogs) {
		host, err := a.cronHost()
		if err != nil {
			return nil, "", err
		}
		read = host.ManagementCronLogs
	}
	page, before, err := read(ctx, r.Target, since, until, limit)
	if err != nil {
		return nil, "", err
	}
	if page.Lines == nil {
		page.Lines = []management.LogLine{}
	}
	if !before.IsZero() {
		page.NextCursor = a.logCursor(d, r.Target, r.View, before.UnixNano())
	}
	return &page, "", nil
}

func (a *authenticator) logCursor(session [32]byte, target, view string, nanos int64) string {
	stamp := fmt.Sprintf("%019d", nanos)
	msg := append(append(append([]byte(nil), session[:]...), target+"/"+view+"/"...), stamp...)
	return stamp + "." + base64.RawURLEncoding.EncodeToString(a.s.mac("logs", msg))
}

// Inventory open and SQLite busy waits can outlast a context. Bound the
// response time and keep the slot occupied until the actual work ends.
var deploymentSlots = make(chan struct{}, 4)

func deploymentResponse(ctx context.Context, reader managementReader, r management.Request) (management.Response, error) {
	scan, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	select {
	case deploymentSlots <- struct{}{}:
	default:
		return management.Response{}, errors.New("deployment inspection busy")
	}
	type result struct {
		response management.Response
		err      error
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-deploymentSlots }()
		res, err := readDeployment(scan, reader, r)
		done <- result{res, err}
	}()
	select {
	case <-scan.Done():
		return management.Response{}, scan.Err()
	case v := <-done:
		if scan.Err() != nil {
			return management.Response{}, scan.Err()
		}
		return v.response, v.err
	}
}

func readDeployment(scan context.Context, reader managementReader, r management.Request) (management.Response, error) {
	var res management.Response
	var err error
	var id string
	switch r.Action {
	case "release":
		var detail management.ReleaseDetail
		detail, err = reader.ManagementRelease(scan, r.Target, *r.Revision)
		if err == nil && detail.Revision != *r.Revision {
			err = site.ErrMissing
		}
		id, res.Release = detail.EnvironmentID, &detail
	case "sources":
		var sources management.ApprovedSources
		sources, err = reader.ManagementSources(scan, r.Target)
		if len(sources.Origins) > pageSize {
			return management.Response{}, errors.New("origin list exceeds limit")
		}
		id, res.Sources = sources.EnvironmentID, &sources
	case "candidate":
		var status management.CandidateStatus
		status, err = reader.ManagementCandidate(scan, r.Target)
		id, res.Candidate = status.EnvironmentID, &status
	case "ci":
		var history management.CIHistory
		history, err = reader.ManagementCI(scan, r.Target)
		if len(history.Items) > pageSize {
			return management.Response{}, errors.New("CI history exceeds limit")
		}
		if history.Items == nil {
			history.Items = []management.CIRequest{}
		}
		id, res.CI = history.EnvironmentID, &history
	}
	if err == nil && id != r.Target {
		err = site.ErrMissing
	}

	if err != nil {
		return management.Response{}, err
	}
	data, err := json.Marshal(res)
	if err != nil || len(data) > 64<<10 {
		return management.Response{}, errors.New("deployment read exceeds budget")
	}
	return res, nil
}
