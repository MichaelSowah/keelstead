// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

type RollbackGroup struct {
	Group    string `json:"group"`
	Replicas int    `json:"replicas"`
}

// Code names a version from files. Many of them have the same image, so its
// digest and release do not tell two commits apart.
type Code struct {
	// Files is the digest of the prepared files.
	Files string `json:"files"`
	// Origin is zip, github or ci, and Revision the commit if there is one.
	Origin   string `json:"origin"`
	Revision string `json:"revision,omitempty"`
	// Name is the ZIP, or the repository of the commit.
	Name string `json:"name,omitempty"`
	// PHP is empty if no release of Keelstead had this image.
	PHP string `json:"phpVersion,omitempty"`
	// Node is the same for a Node.js site.
	Node string `json:"nodeVersion,omitempty"`
	// Python is the same for a Python site.
	Python string `json:"pythonVersion,omitempty"`
	// Start is its start command.
	Start string `json:"startCommand,omitempty"`
	// Folder is the public folder that a static version was taken from. Files is
	// then the digest of what is published.
	Folder string `json:"publicFolder,omitempty"`
}
type RollbackPlan struct {
	Origin          string          `json:"origin,omitempty"`
	Address         string          `json:"address,omitempty"`
	Publish         bool            `json:"publish,omitempty"`
	Proxy           *ProxyReview    `json:"proxy,omitempty"`
	Requires        []string        `json:"requires"`
	Domain          string          `json:"domain"`
	CurrentRevision int64           `json:"currentRevision"`
	TargetRevision  int64           `json:"targetRevision"`
	CurrentRelease  string          `json:"currentRelease"`
	TargetRelease   string          `json:"targetRelease"`
	CurrentAt       string          `json:"currentAt"`
	TargetAt        string          `json:"targetAt"`
	Workers         []RollbackGroup `json:"workers"`
	Scheduler       bool            `json:"scheduler"`
	CurrentFolder   *string         `json:"currentFolder,omitempty"`
	TargetFolder    *string         `json:"targetFolder,omitempty"`
	CurrentCode     *Code           `json:"currentCode,omitempty"`
	TargetCode      *Code           `json:"targetCode,omitempty"`
	CurrentServed   *Served         `json:"currentServed,omitempty"`
	TargetServed    *Served         `json:"targetServed,omitempty"`
	// CurrentStatic is how a static site answers now, and Static how the target
	// does. Two versions can have the same files.
	CurrentStatic *StaticAnswers `json:"currentStatic,omitempty"`
	Static        *StaticAnswers `json:"static,omitempty"`
	// Running is what the version online has. Next is what the target gets:
	// its own port and health path, and the memory and grace period of today.
	// RanWith are its limits from then.
	Running *Serving `json:"running,omitempty"`
	Next    *Serving `json:"next,omitempty"`
	RanWith *Limits  `json:"ranWith,omitempty"`
	// PHP is what the target brings back, beside the memory of today.
	PHP *PHPReview `json:"php,omitempty"`
	// Variables changed since the target release. The site keeps the values
	// it runs with now.
	Changed []string `json:"changedVariables,omitempty"`
	// EmptyFolders offers a start without the commands that create files,
	// because one of them failed when the site last went back to this release.
	EmptyFolders bool `json:"emptyFolders,omitempty"`
	// Interrupts and StartChange are there for a Docker site, as in a
	// DeploymentPlan. Kept are the folders of the target. Their data stays as it
	// is now.
	Interrupts  bool         `json:"interrupts,omitempty"`
	StartChange *StartChange `json:"startChange,omitempty"`
	Kept        []string     `json:"keptFolders,omitempty"`
	Eligible    bool         `json:"eligible"`
	Refusal     string       `json:"refusal"`
	Digest      string       `json:"planDigest"`
}
type Application struct {
	Type   string `json:"type"`
	Domain string `json:"domain"`
	Port   *int   `json:"port,omitempty"`
	Health string `json:"healthPath,omitempty"`
	SPA    *bool  `json:"spa,omitempty"`
}
type RegistrationPlan struct {
	Application Application `json:"application"`
	Available   bool        `json:"available"`
	Memory      int64       `json:"memoryMiB"`
	Bridge      bool        `json:"bridge"`
	Warnings    []string    `json:"warnings"`
	Digest      string      `json:"planDigest"`
}
type ActionInput struct {
	Publish bool `json:"publish,omitempty"`
	Application
	Revision     int64  `json:"expectedRevision,omitempty"`
	EmptyFolders bool   `json:"emptyFolders,omitempty"`
	TypedDomain  string `json:"typedDomain,omitempty"`
	Digest       string `json:"planDigest,omitempty"`
}

func (a Application) Spec() site.Spec {
	s := site.Spec{Domain: a.Domain, Type: a.Type, Health: a.Health}
	if a.Port != nil {
		s.Port = *a.Port
	}
	if a.SPA != nil {
		s.SPA = *a.SPA
		s.Health = "/"
	}
	return s
}

var PlanHash = regexp.MustCompile("^[a-f0-9]{64}$")

// Use exact keys, including case, and distinguish omitted fields from zero.
func ParseAction(op string, data []byte) (in ActionInput, ok bool) {
	if len(data) > 4096 {
		return in, false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if v, e := d.Token(); e != nil || v != json.Delim('{') {
		return in, false
	}
	fields := map[string]bool{}
	for d.More() {
		k, e := d.Token()
		name, valid := k.(string)
		var raw json.RawMessage
		if e != nil || !valid || fields[name] || d.Decode(&raw) != nil || string(raw) == "null" {
			return in, false
		}
		fields[name] = true
	}
	if json.Unmarshal(data, &in) != nil {
		return in, false
	}
	needs := func(names ...string) bool {
		if len(names) != len(fields) {
			return false
		}
		for _, s := range names {
			if !fields[s] {
				return false
			}
		}
		return true
	}
	if op != "register_preview" {
		if !PlanHash.MatchString(in.Digest) || !fields["planDigest"] {
			return in, false
		}
		delete(fields, "planDigest")
	}
	if op == "rollback" {
		if fields["publish"] {
			if !in.Publish {
				return in, false
			}
			delete(fields, "publish")
		}
		if fields["emptyFolders"] {
			if !in.EmptyFolders {
				return in, false
			}
			delete(fields, "emptyFolders")
		}
		if fields["typedDomain"] {
			name, e := site.Domain(in.TypedDomain)
			if e != nil || name != in.TypedDomain {
				return in, false
			}
			delete(fields, "typedDomain")
		}
		return in, needs("expectedRevision") && in.Revision >= 2
	}
	name, e := site.Domain(in.Domain)
	if e != nil || site.CheckCustomerDomain(name) != nil || op == "register" && name != in.Domain {
		return in, false
	}
	in.Domain = name
	switch in.Type {
	case "static":
		ok = needs("domain", "type", "spa")
	case "proxy":
		if !fields["healthPath"] {
			in.Health = "/"
			fields["healthPath"] = true
		}
		ok = needs("domain", "type", "healthPath")
	default:
		ok = needs("domain", "type", "port", "healthPath")
	}
	return in, ok && in.Spec().Validate() == nil
}

// parseAction fills q for a valid action. It names the missed rule when a
// creation form, or one value, was refused.
func parseAction(r *http.Request, q *Request) (refused SetupError) {
	if r.URL.RawQuery != "" || r.URL.RawPath != "" || r.URL.ForceQuery {
		return
	}
	if path, ok := strings.CutPrefix(r.URL.Path, "/api/v1/jobs/"); ok && strings.HasSuffix(path, "/cancel") {
		target := strings.TrimSuffix(path, "/cancel")
		data, e := io.ReadAll(io.LimitReader(r.Body, 16))
		if e == nil && len(data) < 16 && strings.TrimSpace(string(data)) == "{}" && len(target) == 36 && len(r.Header.Values("Idempotency-Key")) == 0 && r.Header.Get("Content-Type") == "application/json" {
			q.Action, q.Target = "job_cancel", target
		}
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/audit/export") {
		raw, e := io.ReadAll(io.LimitReader(r.Body, 2049))
		if e != nil || len(raw) > 2048 || r.Header.Get("Content-Type") != "application/json" {
			return
		}
		var in struct {
			ID     string `json:"exportId"`
			Plan   string `json:"planDigest"`
			Cursor string `json:"cursor"`
		}
		f := exactObject(raw, &in)
		if f == nil {
			return
		}
		keys := r.Header.Values("Idempotency-Key")
		switch r.URL.Path {
		case "/api/v1/audit/export/preview":
			if len(f) == 0 && len(keys) == 0 {
				q.Action = "export_preview"
			}
		case "/api/v1/audit/export":
			if len(f) == 2 && f["exportId"] && f["planDigest"] && len(keys) == 1 {
				q.Action, q.Target, q.Key, q.Cursor = "export_start", in.ID, keys[0], in.Plan
			}
		case "/api/v1/audit/export/page":
			if len(f) == 1 && f["cursor"] && len(keys) == 0 {
				q.Action, q.Cursor = "export_page", in.Cursor
			}
		}
		return
	}
	if parseDisk(r, q) || parseTools(r, q) || parsePanel(r, q) || parseStorage(r, q) {
		return SetupError{}
	}
	if mine, refused := parseFiles(r, q); mine {
		return refused
	}
	if mine, refused := parseMessages(r, q); mine {
		return refused
	}
	const root = "/api/v1/environments"
	var op, id string
	switch r.URL.Path {
	case "/api/v1/images/lookup":
		op = "image_lookup"
	case "/api/v1/upstream/check":
		op = UpstreamCheckAction
	case root + "/address":
		op = "preview_address"
	case root + "/setup":
		op = "setup"
	case root + "/setup/preview":
		op = "setup_preview"
	case root:
		op = "register"
	case root + "/preview":
		op = "register_preview"
	default:
		tail, ok := strings.CutPrefix(r.URL.Path, root+"/")
		if !ok {
			tail = strings.TrimPrefix(r.URL.Path, "/api/v1/")
		}
		target, name, route := strings.Cut(tail, "/")
		verb, preview := strings.CutSuffix(name, "/preview")
		if verb == "setup" || verb == "setup-continue" {
			return
		}
		if verb == "setup/continue" {
			verb = "setup-continue"
		}
		if name == "env-set/lookup" || name == "env-set/cancel" {
			verb = strings.Replace(name, "/", "_", 1)
		} else if name == "open" {
			verb = "preview_open"
		} else if name == "wordpress/login" {
			verb = WordPressLogin
		} else if name == "routing/draft" {
			verb = RoutingSaveAction
		} else if logPaths[name] != "" {
			verb = logPaths[name]
		} else if name == "cache/purge" {
			verb = CachePurge
		} else if name == "cron/run" || name == "cron/stop" {
			verb = strings.Replace(name, "/", "_", 1)
		} else if ciPaths[name] != "" {
			verb = ciPaths[name]
		} else if sftpPaths[name] != "" {
			verb = sftpPaths[name]
		} else if !DeploymentAction(verb) && (verb != "rollback" || preview) {
			return
		}
		if ServerAction(verb) {
			name, allowed := strings.CutPrefix(r.URL.Path, "/api/v1/server/")
			if !allowed {
				return
			}
			verb, preview = strings.CutSuffix(name, "/preview")
			if !ServerAction(verb) {
				return
			}
			target = ""
		} else if !ok || !route || len(target) != 36 || strings.Contains(target, "/") {
			return
		}
		id, op = target, verb
		if preview {
			op += "_preview"
		}
	}
	key := r.Header.Get("Idempotency-Key")
	open := op == "preview_open" || op == "preview_address" || op == WordPressLogin
	if open || op == "image_lookup" || op == UpstreamCheckAction || op == RoutingSaveAction || op == CronStop || LogAction(op) || DirectCIAction(op) || DirectSFTPAction(op) || op == "env-set_cancel" || strings.HasSuffix(op, "_preview") {
		if len(r.Header.Values("Idempotency-Key")) != 0 {
			return
		}
	} else if len(r.Header.Values("Idempotency-Key")) != 1 || len(key) != 36 {
		return
	}
	typ, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || typ != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		return
	}
	limit := int64(4096)
	if setupAction(op) {
		limit = MaxSetup
	} else if settingAction(op) {
		limit = maxSettingBody
	} else if op == RoutingSaveAction {
		limit = maxRoutingBody
	} else if certificateAction(op) {
		limit = maxCertificateBody
	} else if NameAction(op) || NameAction(strings.TrimSuffix(op, "_preview")) {
		limit = 8192
	} else if commandsAction(op) || protectionAction(op) {
		limit = MaxSetup
	} else if tokenAction(op) {
		limit = maxTokenBody
	}
	read := io.ReadAll
	if certificateAction(op) {
		read = readOnce
	}
	data, e := read(io.LimitReader(r.Body, limit+1))
	defer func() {
		if q.Body == nil {
			clear(data)
		}
	}()
	if e != nil {
		return
	}
	if op == "preview_address" {
		if string(bytes.TrimSpace(data)) == "{}" {
			q.Action = op
		}
		return
	}
	if op == "preview_open" {
		var in struct {
			Challenge string `json:"challenge"`
		}
		if len(exactObject(data, &in)) == 1 && previewToken.MatchString(in.Challenge) {
			q.Action, q.Target, q.Challenge = op, id, in.Challenge
		}
		return
	}
	if op == WordPressLogin {
		// Only at a private address no browser is named: see ManagementWordPressLogin.
		var in struct {
			Challenge string `json:"challenge"`
			User      string `json:"user"`
		}
		got := exactObject(data, &in)
		known := len(got)
		for name, ok := range map[string]bool{"challenge": previewToken.MatchString(in.Challenge), "user": wordpress.LoginName(in.User)} {
			if got[name] {
				if known--; !ok {
					return
				}
			}
		}
		if got != nil && known == 0 {
			q.Action, q.Target, q.Challenge, q.User = op, id, in.Challenge, in.User
		}
		return
	}
	if op == "image_lookup" {
		if _, ok := LookupBody(data); !ok {
			return
		}
	} else if op == UpstreamCheckAction {
		if _, ok := UpstreamBody(data); !ok {
			return
		}
	} else if LogAction(op) {
		if _, field, ok := ParseLogs(op, data); !ok {
			if field != "" {
				refused = SetupError{Code: "invalid", Field: field}
			}
			return
		}
	} else if op == CachePurge {
		if len(exactObject(data, &struct{}{})) != 0 || !json.Valid(data) || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
			return
		}
	} else if DirectCronAction(op) {
		if _, ok := CronTarget(data); !ok {
			return
		}
	} else if DirectCIAction(op) {
		if _, ok := ParseCI(op, data); !ok {
			return
		}
	} else if DirectSFTPAction(op) {
		if _, ok := ParseSFTP(op, data); !ok {
			return
		}
	} else if op == RoutingSaveAction {
		if _, code := ParseRoutingSave(data); code != "" {
			refused.Code = code
			return
		}
	} else if setupAction(op) {
		if refused = SetupRefusal(op, data); refused.Code != "" {
			return
		}
	} else if op == "env-set_lookup" || op == "env-set_cancel" {
		if _, ok := DraftBody(op, data); !ok {
			return
		}
	} else if DeploymentAction(strings.TrimSuffix(op, "_preview")) {
		if in, ok := ParseDeployment(op, data); !ok {
			if settingAction(op) && (int64(len(data)) > limit || in.Value != nil && len(*in.Value) > MaxSetting) {
				refused.Code = "value_too_large"
				if bytes.Contains(data, []byte(`"variables"`)) {
					refused.Code = "import_too_large"
				} else if site.ValidateChanges(map[string]site.Setting{in.Name: {}}) == nil {
					refused.Variable = in.Name
				}
			}
			if settingAction(op) && refused.Code == "" && in.Name == "" {
				if _, bad := parseVariables(data); bad != badSetup {
					refused = bad
				}
			}
			if commandsAction(op) && int64(len(data)) > limit {
				refused.Code = "setup_too_large"
			}
			if certificateAction(op) && certificateTooLarge(data) {
				refused.Code = "value_too_large"
			}
			if name := strings.TrimSuffix(op, "_preview"); name != op && NameAction(name) && refused.Code == "" && !ValidNames(name, in.Selection) {
				refused = SetupError{Code: "invalid", Field: "names"}
			}
			if CredentialAction(strings.TrimSuffix(op, "_preview")) {
				if _, field, _ := parseCredential(op, data); field != "" {
					refused = SetupError{Code: "invalid", Field: field}
				}
			}
			if op == SaveSource+"_preview" {
				if _, field, _ := parseSourceSave(true, data); field != "" {
					refused = SetupError{Code: "invalid", Field: field}
				}
			}
			if op == SaveProtection+"_preview" {
				if _, field, _ := parseProtection(true, data); field != "" {
					refused = SetupError{Code: "invalid", Field: field}
				}
			}
			if op == SaveCache+"_preview" {
				if _, field, _ := parseCache(true, data); field != "" {
					refused = SetupError{Code: "invalid", Field: field}
				}
			}
			if AccessAction(strings.TrimSuffix(op, "_preview")) {
				if _, field, _ := parseAccess(op, data); field != "" {
					refused = SetupError{Code: "invalid", Field: field}
				}
			}
			if bad := passwordRefused(op, data); bad.Code != "" {
				refused = bad
			}
			if op == "database-create_preview" {
				_, err := in.NewDatabase().Complete()
				if field := site.RefusedField(err); field != "" {
					refused = SetupError{Code: "invalid", Field: field}
				}
			}
			return
		} else if in.Certificate != nil {
			in.Certificate.Clear()
		} else {
			clear(in.Secret)
		}
	} else if _, ok := ParseAction(op, data); !ok {
		return
	}
	q.Action, q.Target, q.Key, q.Body = op, id, key, data
	return
}
