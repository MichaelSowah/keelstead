// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// The four roles, and the order between them: each can do all that the one before
// it can. docs/milestones/v0.8.1-plan.md has the table this file follows.
const (
	RoleViewer        = "viewer"
	RoleUser          = "user"
	RoleManager       = "manager"
	RoleAdministrator = "administrator"
)

var ranks = map[string]int{RoleViewer: 1, RoleUser: 2, RoleManager: 3, RoleAdministrator: 4}

// The rights are the rows of that table. The dashboard gets the ones of the person
// who is signed in, and shows the rest as not available.
const (
	rightSee       = "sites.see"       // Sites, deployments, jobs, status and backup age.
	rightLogs      = "logs.read"       // Logs, which can name visitors.
	rightOperate   = "sites.operate"   // Deploy, roll back, start, stop, restart, run a cron job, empty the cache.
	rightFiles     = "files.change"    // Files and folders, and a backup.
	rightLook      = "staging.look"    // Look at a staging copy and try it.
	rightStaging   = "staging.change"  // Everything else with a staging copy.
	rightPublish   = "sites.publish"   // Publish staging, domains, certificates, routing, protection.
	rightConfigure = "sites.configure" // Variables, databases, SFTP, CI keys, workers, schedules.
	rightWordPress = "wordpress.manage"
	rightAudit     = "audit.read"
	rightAdd       = "sites.add"    // Also needs All sites.
	rightSource    = "sites.source" // Retire a site, change a proxy address, choose the repository or image.
	rightServer    = "server.manage"
	rightSignedIn  = "signed-in" // What concerns only the own sign-in.
	rightEverybody = "everybody" // Before anybody is signed in.
)

// needs is the lowest role with a right.
var needs = map[string]string{
	rightSee: RoleViewer, rightLogs: RoleUser, rightOperate: RoleUser, rightFiles: RoleUser, rightLook: RoleUser,
	rightStaging: RoleManager, rightPublish: RoleManager, rightConfigure: RoleManager, rightWordPress: RoleManager,
	rightAudit: RoleManager, rightAdd: RoleManager, rightSource: RoleAdministrator, rightServer: RoleAdministrator,
}

// place says where the site of a request comes from.
type place int

const (
	// whole has no site: the server, or the own sign-in.
	whole place = iota
	// listed mixes sites. The read itself leaves out those of others, with
	// visitor.own.
	listed
	// targeted is a site or a copy, by its ID.
	targeted
	// jobbed is a job, and through it its site.
	jobbed
	// uploaded and checked are files on their way, which have an owner or a site.
	uploaded
	checked
	// unmade is a site that does not exist yet.
	unmade
	// either is a check: of a site, or for a new one.
	either
)

type rule struct {
	right string
	place place
	// changes says that the action does more than look. A person who may only look
	// at staging copies can then use it on no copy.
	changes bool
}

// rules has every action of the dashboard, each preview and each read. What is
// not here is refused, and a test walks over all actions that exist.
var rules = map[string]rule{}

func allow(right string, where place, changes bool, actions ...string) {
	for _, action := range actions {
		if _, twice := rules[action]; twice {
			panic("two rules for " + action)
		}
		rules[action] = rule{right, where, changes}
	}
}

// reviewed actions have a preview, which asks for the same right.
func allowReviewed(right string, where place, actions ...string) {
	for _, action := range actions {
		allow(right, where, true, action, action+"_preview")
	}
}

// diskRule is the entry of a request about files: one for looking and one for
// everything else, because all of them share one action.
func diskRule(reads bool) string {
	if reads {
		return management.Disk + ":read"
	}
	return management.Disk + ":change"
}

func init() {
	// FirstAccount works only with the code from the terminal, and only until there is
	// an account.
	allow(rightEverybody, whole, false, "session", "login", "preview_check", management.PanelCheck, management.FirstAccount)
	allow(rightSignedIn, whole, false, "logout", "invalid_post", "two_factor_enroll", "two_factor_confirm", "two_factor_off")
	allow(rightSignedIn, whole, false, management.AccountRead, management.AccountComplete, management.AccountProfile, management.AccountPassword,
		management.AccountNotify, management.SessionEnd, management.SessionsEnd)
	// It confirms another action, whose own entry counts too. See admit.
	allow(rightSignedIn, whole, false, "reauth")

	allow(rightSee, listed, false, "environments", "recent_releases", "jobs")
	allow(rightSee, targeted, false, "environment", "releases", "release", "candidate", "ci", "activity")
	allow(rightSee, jobbed, false, "job")
	allow(rightLogs, targeted, false, "logs", management.LogSearch, management.LogExport, management.LogExportPage, management.LogExportStop, "cron_runs")

	// What somebody needs to see for a deployment.
	allow(rightOperate, targeted, false, "sources", "files", "commands", "folders", "cron", management.CacheRead)
	allow(rightOperate, targeted, true, management.CommitsLookup, management.CronRunNow, management.CronStop, management.CachePurge)
	allow(rightOperate, either, true, management.CheckBegin)
	allow(rightOperate, checked, false, "check")
	allow(rightOperate, checked, true, management.CheckStop)
	// The version of the server says what the pages for a deployment can do.
	allow(rightOperate, whole, false, "server_settings")
	allow(rightOperate, whole, true, management.UploadBegin)
	allow(rightOperate, uploaded, false, "upload")
	allow(rightOperate, uploaded, true, management.UploadPiece, management.UploadFinish, management.UploadCancel)
	allow(rightOperate, listed, true, "image_lookup")
	allow(rightOperate, jobbed, true, "job_cancel")
	allowReviewed(rightOperate, targeted, "start", "stop", "restart", "update", "launch", "activate", "discard", "rollback")

	allow(rightFiles, targeted, false, diskRule(true), "backups", "catalogue")
	allow(rightFiles, targeted, true, diskRule(false), "backup")
	allowReviewed(rightFiles, targeted, "site-backup-offsite")

	allow(rightLook, targeted, false, "staging", "preview_open")
	allowReviewed(rightStaging, targeted, "stage-prepare", "stage-create", "stage-seed", "stage-retire", "stage-memory", "stage-runtime", "stage-launch", "stage-root", "stage-discard", "stage-activate",
		copyUploads, "stage-expire-7", "stage-expire-14", "stage-expire-30", "stage-expire-off")

	allow(rightPublish, targeted, false, "domains", "routing", "routing_version", management.ProtectionRead)
	allow(rightPublish, targeted, true, management.RoutingSaveAction)
	allowReviewed(rightPublish, targeted, "publish", "stage-promote", management.AddNames, management.EditNames, management.RemoveNames, management.ChangeMainName,
		management.InstallCertificate, management.AutomaticCertificate, management.RoutingApply, management.SaveProtection, management.SaveCache)

	allow(rightConfigure, targeted, false, "settings", "databases", "processes", management.CIAccessRead, management.SFTPRead, management.SiteCheckRead)
	allow(rightConfigure, listed, false, management.CIKeysRead)
	allow(rightConfigure, targeted, true, management.CIAddKey, management.CIDiscardKey, management.CIStopKey, management.CICommandsOff,
		management.EditSFTP, management.StopSFTP, management.RemoveSFTP, management.SiteCheckSave, "env-set_lookup", "env-set_cancel")
	allowReviewed(rightConfigure, targeted, "env-set", "env-unset", "uploads-enable", "memory", "runtime",
		"database-create", "database-user-add", "database-user-password", "database-user-remove", management.ApplicationPassword,
		management.SaveWorker, "worker-scale", "worker-disable", "worker-enable", "scheduler-disable", "scheduler-enable",
		management.SaveCron, management.RemoveCron, management.PauseCron, management.ResumeCron,
		"site-schedule", "site-unschedule", "site-verify", "site-push",
		management.SaveCommands, management.SaveFolders, management.DeleteFolder, management.SaveOverlap,
		management.AllowCI, management.CICommandsOn, management.AddSFTP, management.ChangeSFTP, management.StartSFTP)

	allow(rightWordPress, targeted, false, management.WordPressRead)
	allow(rightWordPress, targeted, true, management.WordPressLook, management.WordPressSearch, management.WordPressLogin)
	allowReviewed(rightWordPress, targeted, management.WordPressPassword, management.WordPressUpdates)

	allow(rightAudit, listed, false, "audit", "export_preview", "export_start", "export_page")

	allow(rightAdd, unmade, true, "preview_address")
	allowReviewed(rightAdd, unmade, "setup")
	allowReviewed(rightAdd, targeted, "setup-continue")

	allowReviewed(rightSource, targeted, "retire", "approve-repository", "approve-origin", "stage-approve-repository", "stage-approve-origin", management.SaveSource)
	// An address on this server or in its network, which only a proxy needs.
	allow(rightSource, whole, true, management.UpstreamCheckAction)

	allow(rightServer, whole, false, "server", "server_history", "services", "server_backups", "storage", "host_catalogue", "retention", "backup_capacity",
		"credentials", "access", management.CloudflareRead, management.MessagesRead, management.FirewallRead, management.PanelRead)
	allow(rightServer, whole, false, management.TeamRead, management.TeamResources)
	allow(rightServer, whole, true, management.TeamAdd, management.TeamChange, management.TeamPassword, management.TeamDisable, management.TeamEnable,
		management.TeamFactorOff, management.TeamRemove, management.DestinationsRead, management.DiskLimitsRead)
	allow(rightServer, whole, true, management.DestinationKey, management.DestinationSave, management.DestinationTest, management.DestinationRemove,
		management.SetDiskLimit, management.SaveServerDetails)
	// Every site shows the one address of CI and SFTP.
	allow(rightServer, whole, true, management.PHPInstall, management.CISetAddress, management.FirewallChange, management.FirewallSettle, management.ServiceRestart,
		management.PanelOn, management.PanelOff, management.PanelSave)
	// Where messages go, and what they are about.
	allow(rightServer, whole, true, management.EmailTest, management.EmailSave, management.EmailRemove, management.SlackConnect, management.SlackRemove, management.SlackTest,
		management.AlertSave, management.AlertRemove, management.EventSave)
	allowReviewed(rightServer, whole, "register", "host-backup", "host-verify", "host-push", "host-schedule", "host-unschedule",
		"credential-add", "credential-replace", "credential-remove", management.AddAccess, management.ReplaceAccess, management.RemoveAccess, management.AcceptCloudflare)
}

// visitor is the person behind a request, as the account was when the request
// began. Every later check in the same request asks for the same generation, so a
// change of the account ends what began before it.
type visitor struct {
	id         string
	generation int64
	role       string
	all        bool
	// own has the sites and copies this person may see, each with its production
	// site. known has all of this server. Both are nil for an administrator, who
	// needs neither.
	own, known map[string]string
}

func (v visitor) administrator() bool { return v.role == RoleAdministrator }

func (v visitor) may(right string) bool {
	switch right {
	case rightEverybody, rightSignedIn:
		return true
	case rightAdd:
		if !v.all {
			return false
		}
	}
	lowest, ok := needs[right]
	return ok && ranks[v.role] > 0 && ranks[v.role] >= ranks[lowest]
}

func (v visitor) sees(environment string) bool {
	_, ok := v.own[environment]
	return ok || v.administrator()
}

// isCopy says whether an environment belongs to another one.
func (v visitor) isCopy(environment string) bool { return v.own[environment] != environment }

// ownList and knownList go into SQL as one parameter.
func (v visitor) ownList() string   { return keysJSON(v.own) }
func (v visitor) knownList() string { return keysJSON(v.known) }

func keysJSON(of map[string]string) string {
	out := make([]string, 0, len(of))
	for id := range of {
		out = append(out, id)
	}
	data, _ := json.Marshal(out)
	return string(data)
}

// Rights lists what a role can do, in the order of the table.
func Rights(role string, all bool) []string {
	out := []string{}
	v := visitor{role: role, all: all}
	for _, right := range []string{rightSee, rightLogs, rightOperate, rightFiles, rightLook, rightStaging, rightPublish, rightConfigure, rightWordPress, rightAudit, rightAdd, rightSource, rightServer} {
		if v.may(right) {
			out = append(out, right)
		}
	}
	return out
}

type visitorKey struct{}

func visiting(ctx context.Context) (visitor, bool) {
	v, ok := ctx.Value(visitorKey{}).(visitor)
	return v, ok
}

// ownersHost knows which site each environment belongs to: a copy to its
// production site, and a production site to itself. It includes copies that are
// gone, whose history still belongs to the site.
type ownersHost interface {
	ManagementOwners(context.Context) (map[string]string, error)
}

// visitor finds the person of a session. It returns sql.ErrNoRows without one.
func (a *authenticator) visitor(ctx context.Context, d [32]byte) (v visitor, err error) {
	actor, _, err := a.authenticated(ctx, d, false)
	if err != nil {
		return v, err
	}
	v.id = actor
	if err = a.s.db.QueryRowContext(ctx, "SELECT generation,role,all_sites FROM active_accounts WHERE id=?", actor).Scan(&v.generation, &v.role, &v.all); err != nil || v.administrator() {
		return v, err
	}
	host, ok := a.queue.host.(ownersHost)
	if !ok {
		return v, errors.New("the owners of the sites are unknown")
	}
	if v.known, err = host.ManagementOwners(ctx); err != nil {
		return v, err
	}
	sites, err := a.s.accountSites(ctx, a.s.db, actor)
	if err != nil {
		return v, err
	}
	v.own = map[string]string{}
	for id, production := range v.known {
		if v.all || sites[production] {
			v.own[id] = production
		}
	}
	return v, nil
}

// admit is the one check in front of every action, before any of its code runs.
// A code in the answer means refused. A role that lacks the right learns only
// that, whatever the request names. A site of others looks like a missing one.
func (a *authenticator) admit(ctx context.Context, r management.Request) (context.Context, management.Response, error) {
	name := r.Action
	if name == management.Disk {
		name = diskRule(management.DiskReads(r.View))
	}
	rule, ok := rules[name]
	if !ok {
		return ctx, a.deny(ctx, "invalid"), nil
	}
	if rule.right == rightEverybody {
		return ctx, management.Response{}, nil
	}
	v, err := a.visitor(ctx, digest(r.Session))
	if errors.Is(err, sql.ErrNoRows) {
		return ctx, a.deny(ctx, "session"), nil
	}
	if err != nil {
		return ctx, management.Response{}, err
	}
	a.noticeChange(digest(r.Session), v.generation)
	ctx = context.WithValue(ctx, visitorKey{}, v)
	code, err := a.permitted(ctx, v, rule, r)
	if err != nil || code == "" {
		return ctx, management.Response{}, err
	}
	return ctx, a.deny(ctx, code), nil
}

// noticeChange forgets what a session prepared before its account changed: a review,
// a confirmed password, an open preview. They were for the old role and sites.
func (a *authenticator) noticeChange(d [32]byte, generation int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if before, ok := a.known[d]; ok && before == generation {
		return
	} else if ok {
		a.endSessionLocked(d, a.now())
	}
	if a.known == nil || len(a.known) >= 10000 {
		// Forgetting too much only costs somebody a second review.
		for other := range a.known {
			a.endSessionLocked(other, a.now())
		}
		a.known = map[[32]byte]int64{}
	}
	a.known[d] = generation
}

func (a *authenticator) permitted(ctx context.Context, v visitor, rule rule, r management.Request) (string, error) {
	if r.Action == "reauth" && r.Verification != nil {
		// The password confirms an action, so the same answer as for the action.
		next, ok := rules[r.Verification.Operation]
		if r.Verification.Operation == "audit-export" {
			next, ok = rules["export_start"]
		}
		if !ok {
			return "invalid", nil
		}
		rule, r.Target = next, r.Verification.Environment
	}
	where := rule.place
	if where == either {
		where = targeted
		if r.Target == "" {
			where, rule.right = unmade, rightAdd
		}
	}
	if !v.may(rule.right) {
		return "forbidden", nil
	}
	if v.administrator() {
		return "", nil
	}
	switch where {
	case targeted:
		if !v.sees(r.Target) {
			return "not_found", nil
		}
		if rule.changes && v.isCopy(r.Target) && !v.may(rightStaging) {
			return "forbidden", nil
		}
	case jobbed:
		return a.ownJob(ctx, v, r.Target)
	case uploaded:
		return a.ownFiles(ctx, v, "files.upload", r.Target)
	case checked:
		return a.ownCheck(ctx, v, r.Target)
	}
	return a.allowedInput(ctx, v, r)
}

// ownJob finds the site of a job. One that made no site yet belongs to the person
// who asked for it.
func (a *authenticator) ownJob(ctx context.Context, v visitor, id string) (string, error) {
	var found bool
	err := a.s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM (
 SELECT r.actor,r.operation,`+jobSite+` AS environment FROM requests r WHERE r.id=?1
 UNION ALL SELECT actor,'backup',environment FROM api_backups WHERE job=?1 AND NOT EXISTS(SELECT 1 FROM requests WHERE id=?1)
 UNION ALL SELECT actor,operation,coalesce(environment,'') FROM api_actions WHERE job=?1 AND NOT EXISTS(SELECT 1 FROM requests WHERE id=?1)
 ) r WHERE `+ownJobs("environment", "?2", "?3", "?4")+`)`, id, v.ownList(), v.id, v.knownList()).Scan(&found)
	if err != nil {
		return "", err
	}
	if !found {
		return "not_found", nil
	}
	return "", nil
}

// ownJobs selects the jobs r that a person may see. The parameters are the SQL of
// the site of a job, and of the own sites, the person and all sites of the server.
func ownJobs(environment, own, id, known string) string {
	return `(` + environment + ` IN (SELECT value FROM json_each(` + own + `)) OR (r.actor=` + id + `
 AND ` + environment + ` NOT IN (SELECT value FROM json_each(` + known + `)) AND r.operation NOT IN (` + serverVerbs + `)))`
}

// ownFiles asks the audit log who sent or checked some files. They belong to
// nobody else, and after 90 days to nobody.
func (a *authenticator) ownFiles(ctx context.Context, v visitor, event, id string) (string, error) {
	if !backup.ValidID(id) {
		return "not_found", nil
	}
	a.mu.Lock()
	known := a.senders[id] == v.id
	a.mu.Unlock()
	if known {
		return "", nil
	}
	var mine bool
	if err := a.s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM audit WHERE actor=? AND event=? AND target=?)", v.id, event, id).Scan(&mine); err != nil {
		return "", err
	}
	if !mine {
		return "not_found", nil
	}
	// A large file comes in many pieces. Do not search the log for each.
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.senders == nil || len(a.senders) >= 1000 {
		a.senders = map[string]string{}
	}
	a.senders[id] = v.id
	return "", nil
}

func (a *authenticator) ownCheck(ctx context.Context, v visitor, id string) (string, error) {
	if !backup.ValidID(id) {
		return "not_found", nil
	}
	host, err := a.filesHost()
	if err != nil {
		return "", err
	}
	c, err := host.ManagementCheck(ctx, id)
	switch {
	case errors.Is(err, site.ErrMissing) || err != nil && planError(err) == "not_found":
		return "not_found", nil
	case err != nil:
		return "", err
	case c.Site == "":
		return a.ownFiles(ctx, v, "files.check", id)
	case !v.sees(c.Site):
		return "not_found", nil
	}
	return "", nil
}

// allowedInput looks at what a request names besides its target. A body that
// cannot be read passes: the action refuses it.
func (a *authenticator) allowedInput(ctx context.Context, v visitor, r management.Request) (string, error) {
	switch r.Action {
	case management.CheckBegin:
		in, _, ok := management.ParseCheck(r.Body, r.Target != "")
		if !ok {
			return "", nil
		}
		if r.Target == "" && in.Source == "git" {
			return "forbidden", nil // Only an administrator chooses a repository.
		}
		if in.Upload != "" {
			return a.ownFiles(ctx, v, "files.upload", in.Upload)
		}
	case "setup_preview", "setup-continue_preview":
		in, ok := management.ParseDeployment(r.Action, r.Body)
		if !ok || in.Setup == nil {
			return "", nil
		}
		if in.Setup.Image != "" || in.Setup.Upstream != "" {
			return "forbidden", nil // The same for an image and for an address.
		}
		if in.Setup.Prepared != "" {
			return a.ownCheck(ctx, v, in.Setup.Prepared)
		}
	case "runtime", "runtime_preview", "stage-runtime", "stage-runtime_preview":
		in, ok := management.ParseDeployment(r.Action, r.Body)
		if ok && in.Proxy != nil && (in.Proxy.Upstream != "" || in.Proxy.Address != "") {
			return "forbidden", nil // Only an administrator changes where a proxy leads.
		}
	case "image_lookup":
		image, ok := management.LookupBody(r.Body)
		if !ok {
			return "", nil
		}
		return a.ownImage(ctx, v, image)
	}
	return "", nil
}

// ownImage allows a lookup only in the repository of an own site. The lookup uses
// the logins that an administrator saved.
func (a *authenticator) ownImage(ctx context.Context, v visitor, image string) (string, error) {
	reader, ok := a.queue.host.(managementReader)
	if !ok {
		return "", errors.New("inventory unavailable")
	}
	want := repositoryOf(image)
	for id := range v.own {
		approved, err := reader.ManagementSources(ctx, id)
		if errors.Is(err, site.ErrMissing) || err == nil && approved.Repository == "" {
			continue
		}
		if err != nil {
			return "", err
		}
		if approved.Repository == want && (!v.isCopy(id) || v.may(rightStaging)) {
			return "", nil
		}
	}
	return "forbidden", nil
}

// repositoryOf takes the tag and the digest off the reference of an image.
func repositoryOf(image string) string {
	image, _, _ = strings.Cut(image, "@")
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		image = image[:i]
	}
	return image
}
