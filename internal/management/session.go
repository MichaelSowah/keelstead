// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	sessionCookie   = "__Host-keelstead"
	challengeCookie = "__Host-keelstead-login"
	// PreviewCookie opens one private site, on that site's address only.
	PreviewCookie = "__Host-keelstead-preview"
)

func rfc(seconds int64) string { return time.Unix(seconds, 0).UTC().Format(time.RFC3339) }

func setCookie(w http.ResponseWriter, name, value string) {
	c := &http.Cookie{Name: name, Value: value, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: "/"}
	if value == "" {
		c.MaxAge = -1
	}
	if (name == tunnelCookies.challenge || name == publicCookies.challenge) && value != "" {
		c.MaxAge = 300
	}
	http.SetCookie(w, c)
}

// The backup contract is a single nonnegative integer. In particular
// an absent or null revision is different from an explicit revision zero.
func parseBackup(r *http.Request, q *Request) {
	if r.Method != "POST" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" {
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/api/v1/environments/")
	if !ok {
		return
	}
	id, ok := strings.CutSuffix(path, "/backups")
	if !ok || len(id) != 36 || strings.Contains(id, "/") || len(r.Header.Values("Idempotency-Key")) != 1 {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) != 36 {
		return
	}
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 257))
	if err != nil || len(data) > 256 {
		return
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if v, e := d.Token(); e != nil || v != json.Delim('{') {
		return
	}
	if v, e := d.Token(); e != nil || v != "revision" {
		return
	}
	var revision *int64
	if d.Decode(&revision) != nil || revision == nil || *revision < 0 {
		return
	}
	if v, e := d.Token(); e != nil || v != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return
	}
	q.Action, q.Target, q.Key, q.Revision = "backup", id, key, revision
}

func sessionHTTP(call func(*Request) Response) http.Handler {
	probe := inert(func() error {
		if call(nil).Code != "inert" {
			return errors.New("unavailable")
		}
		return nil
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" && r.URL.RequestURI() == "/api/v1/" && r.Header.Get("Origin") == "" {
			probe.ServeHTTP(w, r)
			return
		}
		cookies := cookiesFor(r)
		req := Request{Host: r.Host, Origin: r.Header.Get("Origin"), Proof: r.Header.Get("X-CSRF-Token")}
		for _, c := range r.Cookies() {
			switch c.Name {
			case cookies.session:
				req.Session = c.Value
			case cookies.challenge:
				req.Challenge = c.Value
			}
		}
		var refused SetupError
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /api/v1/session":
			if r.ContentLength == 0 {
				req.Action = "session"
			}
		case "POST /api/v1/reauth":
			typ, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
			data, readErr := io.ReadAll(io.LimitReader(r.Body, 4097))
			defer clear(data)
			var in struct {
				Verification
				Password string  `json:"password"`
				Code     *string `json:"code"`
			}
			fields := exactObject(data, &in)
			if e == nil && readErr == nil && typ == "application/json" && len(r.Header.Values("Content-Type")) == 1 && len(r.Header.Values("Idempotency-Key")) == 1 && utf8.Valid(data) && (len(fields) == 4 || len(fields) == 5 && in.Code != nil && SixDigits.MatchString(*in.Code)) && fields["environmentId"] && fields["operation"] && fields["planDigest"] && fields["password"] && in.Valid() {
				req.Action = "reauth"
				req.Verification = &in.Verification
				req.Key = r.Header.Get("Idempotency-Key")
				req.Password = []byte(in.Password)
				defer clear(req.Password)
				if in.Code != nil {
					req.Code = []byte(*in.Code)
				}
			}
		case "POST /api/v1/login":
			req.Email, req.Password, req.Code = proofBody(r)
			defer clear(req.Password)
			if len(req.Password) > 0 {
				req.Action = "login"
			}
		case "POST /api/v1/two-factor/enroll", "POST /api/v1/two-factor/confirm", "POST /api/v1/two-factor/off":
			parseTwoFactor(r, &req)
			defer clear(req.Password)
		case "POST /api/v1/logout":
			if r.ContentLength == 0 {
				req.Action = "logout"
			}
		default:
			if r.Method == "POST" {
				parseBackup(r, &req)
				if req.Action == "" && !parseAccount(r, &req) {
					refused = parseAction(r, &req)
				}
				defer clear(req.Body)
				defer clear(req.Password)
			} else {
				parseRead(r, &req)
			}
		}
		if len(r.Header.Values("Origin")) > 1 || len(r.Header.Values("X-CSRF-Token")) > 1 || len(r.CookiesNamed(cookies.session)) > 1 || len(r.CookiesNamed(cookies.challenge)) > 1 || len(r.Header.Values("Origin")) == 1 && req.Origin == "" {
			req.Action = "invalid"
		}
		defer clear(req.Code)
		defer clear(req.Password)
		if req.Action == "login" || req.Action == FirstAccount {
			req.Browser = browserName(r.UserAgent())
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			req.Origin = "null"
		}
		if req.Action == "" {
			req.Action = "invalid"
		}
		if req.Action == "invalid" {
			req.Password, req.Code, req.Email = nil, nil, ""
			// Forward only the authentication context for rejected writes.
			// Login itself has no authenticated session yet.
			if r.Method == "POST" && r.URL.Path != "/api/v1/login" && r.URL.Path != "/api/v1/setup" {
				req = Request{Action: "invalid_post", Host: req.Host, Origin: req.Origin, Session: req.Session, Proof: req.Proof}
				if len(r.Header.Values("Origin")) != 1 {
					req.Origin = "null"
				}
				if len(r.CookiesNamed(cookies.session)) != 1 {
					req.Session = ""
				}
			}
		}
		describeVisitor(r, &req)
		res := call(&req)
		// The agent has checked the session. Now name the missed limit.
		if req.Action == "invalid_post" && res.Code == "invalid" && refused.Code != "" {
			res.Code, res.Variable, res.Field = refused.Code, refused.Variable, refused.Field
		}
		expiry := rfc(res.Expiry)
		enc := json.NewEncoder(w)
		switch res.Code {
		case "verified", UploadCancel, "job_cancelled", "two_factor_saved", ServiceRestart, "account_saved", "storage_saved":
			w.WriteHeader(http.StatusNoContent)
		case "audit_chunk":
			_ = enc.Encode(res.Export)
		case "image_lookup":
			_ = enc.Encode(res.Image)
		case UpstreamCheckAction:
			_ = enc.Encode(res.Upstream)
		case "preview_address", "preview_open":
			_ = enc.Encode(map[string]string{"address": res.Address})
		case WordPressLogin:
			_ = enc.Encode(map[string]string{"pass": res.Pass})
		case "deployment_preview":
			_ = enc.Encode(res.Deployment)
		case "rollback_preview":
			_ = enc.Encode(res.Rollback)
		case "register_preview":
			_ = enc.Encode(res.Registration)
		case "accepted", "replayed":
			if res.Code == "accepted" {
				w.WriteHeader(http.StatusAccepted)
			}
			_ = enc.Encode(res.Submission)
		case "environments":
			_ = enc.Encode(res.Page)
		case "environment":
			_ = enc.Encode(res.Environment)
		case "release":
			_ = enc.Encode(res.Release)
		case "sources":
			_ = enc.Encode(res.Sources)
		case "candidate":
			_ = enc.Encode(res.Candidate)
		case "ci":
			_ = enc.Encode(res.CI)
		case "releases":
			_ = enc.Encode(res.Releases)
		case "recent_releases":
			_ = enc.Encode(res.Recent)
		case "server":
			_ = enc.Encode(res.Server)
		case "server_history":
			_ = enc.Encode(res.History)
		case "services":
			_ = enc.Encode(res.Services)
		case "host_catalogue", "catalogue", "retention":
			_ = enc.Encode(res.Catalogue)
		case "backup_capacity":
			_ = enc.Encode(res.BackupCapacity)
		case "server_backups":
			_ = enc.Encode(res.ServerBackups)
		case "storage":
			_ = enc.Encode(res.Storage)
		case "audit":
			_ = enc.Encode(res.Audit)
		case "credentials":
			_ = enc.Encode(res.Registries)
		case UploadBegin, UploadPiece, UploadFinish, "upload":
			_ = enc.Encode(res.Upload)
		case DestinationsRead:
			_ = enc.Encode(res.Destinations)
		case DestinationTest:
			_ = enc.Encode(res.Trial)
		case DestinationKey:
			_ = enc.Encode(map[string]string{"fingerprint": res.Fingerprint})
		case DiskLimitsRead:
			_ = enc.Encode(res.SiteDisks)
		case Disk:
			writeDisk(w, res)
		case CheckBegin, CheckStop, "check":
			_ = enc.Encode(res.Check)
		case WordPressRead, WordPressLook:
			_ = enc.Encode(res.WordPress)
		case WordPressSearch:
			_ = enc.Encode(res.Packages)
		case CommitsLookup:
			_ = enc.Encode(res.Commits)
		case PHPInstall:
			_ = enc.Encode(res.PHP)
		case "files":
			_ = enc.Encode(res.Files)
		case "access":
			_ = enc.Encode(res.Access)
		case "server_settings":
			_ = enc.Encode(res.ServerSettings)
		case "logs":
			_ = enc.Encode(res.Logs)
		case LogSearch:
			_ = enc.Encode(res.LogRows)
		case LogExport, LogExportPage, LogExportStop:
			_ = enc.Encode(res.LogExport)
		case "domains":
			_ = enc.Encode(res.Domains)
		case "databases":
			_ = enc.Encode(res.Databases)
		case "backups":
			_ = enc.Encode(res.Backups)
		case "processes":
			_ = enc.Encode(res.Processes)
		case "settings":
			_ = enc.Encode(res.Settings)
		case "staging":
			_ = enc.Encode(res.Staging)
		case "routing":
			_ = enc.Encode(res.Routing)
		case RoutingSaveAction:
			_ = enc.Encode(res.RoutingDraft)
		case ProtectionRead:
			_ = enc.Encode(res.Protection)
		case CacheRead:
			_ = enc.Encode(res.Cache)
		case CloudflareRead:
			_ = enc.Encode(res.Cloudflare)
		case "routing_version":
			_ = enc.Encode(res.RoutingVersion)
		case "commands":
			_ = enc.Encode(res.Commands)
		case "folders":
			_ = enc.Encode(res.Folders)
		case "cron":
			_ = enc.Encode(res.Cron)
		case "cron_runs":
			_ = enc.Encode(res.CronRuns)
		case CronRunNow, CronStop, CachePurge:
			_ = enc.Encode(res.CronRun)
		case CIAccessRead:
			_ = enc.Encode(res.CIAccess)
		case CIKeysRead:
			_ = enc.Encode(res.CIKeys)
		case SFTPRead:
			_ = enc.Encode(res.SFTP)
		case MessagesRead:
			_ = enc.Encode(res.Messages)
		case SiteCheckRead:
			_ = enc.Encode(res.SiteCheck)
		case FirewallRead:
			_ = enc.Encode(res.Firewall)
		case PanelRead:
			_ = enc.Encode(res.Panel)
		case AccountRead:
			_ = enc.Encode(res.Account)
		case TeamRead:
			_ = enc.Encode(res.Team)
		case TeamResources:
			_ = enc.Encode(res.KeptAccess)
		case "job":
			_ = enc.Encode(res.Job)
		case "jobs", "activity":
			_ = enc.Encode(res.Jobs)
		case "challenge", "authenticated":
			if res.Code == "challenge" {
				setCookie(w, cookies.challenge, res.Challenge)
				if req.Session != "" {
					setCookie(w, cookies.session, "")
				}
			}
			body := map[string]any{"authenticated": res.Code == "authenticated", "csrfToken": res.Proof, "expiresAt": expiry, "twoFactor": res.TwoFactor}
			if res.Warning != nil {
				body["warning"] = res.Warning
			}
			if res.EmailLogin {
				body["emailLogin"] = true
			}
			if res.Setup {
				body["setup"] = true
			}
			if res.Person != nil {
				body["account"] = res.Person
				if fromPublic(r) {
					body["previews"] = res.Previews
				}
			}
			_ = enc.Encode(body)
		case "two_factor_key":
			_ = enc.Encode(map[string]any{"key": res.Factor.Key, "address": res.Factor.Address, "serverTime": rfc(res.ServerTime), "expiresAt": expiry})
		case "login_ok":
			if res.Known != "" {
				http.SetCookie(w, &http.Cookie{Name: browserCookie, Value: res.Known, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: "/", MaxAge: 90 * 24 * 3600})
			}
			setCookie(w, cookies.session, res.Token)
			setCookie(w, cookies.challenge, "")
			body := map[string]any{"csrfToken": res.Proof, "expiresAt": expiry}
			if res.Warning != nil {
				body["warning"] = res.Warning
			}
			_ = enc.Encode(body)
		case "logout_ok":
			setCookie(w, cookies.session, "")
			setCookie(w, cookies.challenge, "")
			w.WriteHeader(http.StatusNoContent)
		default:
			status := http.StatusServiceUnavailable
			code := res.Code
			if site.FolderCode(code) || DiskRefusal(code) || MessageRefusal(code) || ToolRefusal(code) || PanelRefusal(code) || CopyProblem(code) {
				code = "conflict"
			}
			switch code {
			case "login", "session":
				status = http.StatusUnauthorized
			case "forbidden", "reauth_denied", "reauth_required", "origin", "csrf":
				status = http.StatusForbidden
			case "review_hold", "loopback_public_cli_only", "stage_attached", "schedule_active", "candidate_pending", "removal_pending", "change_pending", "database_exists", "stage_candidate_pending", "production_candidate_pending", "site_stopped", "settings_pending", "production_changed", "deployment_required",
				"ledger_pending", "same_release", "checks_failed", "capacity", "repository_locked", "drain_pending", "network_capacity", "definition_missing", "php_missing", "artisan_missing", "image_unverified", "managed_setting", "setting_conflict", "draft_expired", "port_reserved", "port_range_overlap", "conflict", "stale_plan", "domain_taken", "migration_target", "address_expired", "database_incomplete", "user_incomplete", "dispatch_paused", "dispatch_blocked", "stale_revision":
				status = http.StatusConflict
			case "commands_unapproved", "migration_untested", "migration_needs_deployment", "job_running", "cron_unapproved", "not_online", "not_running", "cron_limit", "command_missing", "logs_slow", "export_incomplete":
				status = http.StatusConflict
			case "insufficient_storage":
				status = http.StatusInsufficientStorage
			case "throttled", "code_throttled", "busy", "backup_limit", "action_limit":
				status = http.StatusTooManyRequests
			case "not_found":
				status = http.StatusNotFound
			case "invalid", "too_many_variables", "value_too_large", "encryption_key_invalid":
				status = http.StatusBadRequest
			case "link_unavailable", "draft_changed", "route_failed", "page_outdated", "names_required", "password_missing", "cloudflare_current":
				status = http.StatusConflict
			case "rule_health", "rule_overlap", "rule_loop", "not_connected", "https_required":
				status = http.StatusBadRequest
			case "setup_too_large", "import_too_large", "routing_too_large", "export_too_large":
				status = http.StatusRequestEntityTooLarge
			case "image_not_found", "image_private", "wrong_platform", "registry_unreachable", "setup_upgrade", "database_upgrade", "engine_missing", "mysql_driver_missing", "database_limit", "user_limit", "name_taken", "name_reserved", "setup_pending", "dns_missing", "dns_unavailable",
				"code_required", "code_used", "code_wrong", "clock_wrong", "enrollment_expired", "two_factor_on", "two_factor_off", "upgrade_required",
				// Nothing sends these two since v0.4.7. The dashboard still has a text for them.
				"two_factor_required", "credentials_stored",
				"needs_32", "domain_limit", "certificate_waiting", "key_mismatch", "not_covered", "expired", "chain_broken", "key_protected", "covers_other_site", "still_listed":
				status = http.StatusConflict
			case "setup_invalid", "setup_expired", "email_taken", "last_administrator", "account_incomplete":
				status = http.StatusConflict
			case "access_exists", "token_refused", "pending_approval", "github_unreachable", "no_repository", "no_php_image", "no_node_image", "packages_missing", "helper_missing", "commit_not_on_branch", "not_ready", "prepared_changed", "piece_order", "wrong_size", "wrong_sum":
				status = http.StatusConflict
			case "too_large":
				status = http.StatusRequestEntityTooLarge
			case "disk_full":
				status = http.StatusInsufficientStorage
			case "rate_limited", "upload_limit", "check_limit", "check_running":
				status = http.StatusTooManyRequests
			case "credential_refused", "credential_exists", "backup_list_full":
				status = http.StatusConflict
			case CIUpgradeNeeded, CIAddressChanged, "stopped_key", "key_known", "key_missing", "key_not_waiting", "too_many_waiting", "too_many_keys":
				status = http.StatusConflict
			case "username_taken", "too_many_accounts", "account_missing", "no_folder", "sftp_missing", "sftp_port_taken", "sftp_failed":
				status = http.StatusConflict
			default:
				res.Code = "unavailable"
			}
			if res.ID == "" {
				res.ID = uuid.NewString()
			}
			body := map[string]any{"code": res.Code, "requestId": res.ID}
			if res.Retry > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(res.Retry))
				body["retryAfterSeconds"] = res.Retry
			}
			if refused.Code != "" && res.Code == refused.Code {
				status = http.StatusBadRequest
				if res.Code == "setup_too_large" || res.Code == "import_too_large" || res.Code == "routing_too_large" {
					status = http.StatusRequestEntityTooLarge
				}
			}
			if res.Variable != "" {
				body["variable"] = res.Variable
			}
			if res.Field != "" {
				body["field"] = res.Field
			}
			res.Problem.describe(body)
			if res.ServerTime > 0 {
				body["serverTime"] = rfc(res.ServerTime)
			}
			if len(res.Credentials) > 0 {
				body["credentials"] = res.Credentials
			}
			if res.Registry != "" {
				body["registry"] = res.Registry
			}
			if res.Credential != nil {
				body["credential"] = res.Credential
			}
			res.Refusal.describe(body)
			if res.Command != "" {
				body["command"] = res.Command
			}
			w.WriteHeader(status)
			_ = enc.Encode(body)
		}
	})
}
