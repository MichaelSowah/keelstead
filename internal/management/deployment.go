// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
)

// Only the per-verb inputs survive admission. No password or confirmation text.
type Selection struct {
	Archive     string  `json:"archiveId,omitempty"`
	Name        string  `json:"name,omitempty"`
	Kind        string  `json:"kind,omitempty"`
	Mode        string  `json:"mode,omitempty"`
	Value       *string `json:"value,omitempty"`
	Draft       string  `json:"draftId,omitempty"`
	Group       string  `json:"group,omitempty"`
	Definition  string  `json:"definitionId,omitempty"`
	Replicas    int     `json:"replicas,omitempty"`
	Drain       int     `json:"drainSeconds,omitempty"`
	Queues      string  `json:"queues,omitempty"`
	StageDomain string  `json:"stageDomain,omitempty"`
	Baseline    string  `json:"baselineId,omitempty"`
	Policy      string  `json:"policyId,omitempty"`

	// Set internally for plan revalidation. Never part of the input or journal.
	ReviewedPlan string `json:"-"`
	Digest       string `json:"digest,omitempty"`
	Candidate    string `json:"candidateId,omitempty"`
	Visibility   string `json:"visibility,omitempty"`
	Repository   string `json:"repository,omitempty"`
	Origin       string `json:"origin,omitempty"`
	Memory       int64  `json:"memoryMiB,omitempty"`
}
type Confirmation struct {
	Consent         bool `json:"consent,omitempty"`
	SchemaUnchanged bool `json:"schemaUnchanged,omitempty"`
	Selection
	Expected        int64  `json:"expectedRevision"`
	Plan            string `json:"planDigest"`
	Domain          string `json:"typedDomain,omitempty"`
	RepositoryCheck string `json:"typedRepository,omitempty"`
	Publish         bool   `json:"publish,omitempty"`
}
type DeploymentPlan struct {
	ServerID             string   `json:"serverId,omitempty"`
	Draft                string   `json:"draftId,omitempty"`
	Scope                string   `json:"scope,omitempty"`
	OnlyStage            []string `json:"onlyStage,omitempty"`
	OnlyProduction       []string `json:"onlyProduction,omitempty"`
	Current              int      `json:"currentReplicas,omitempty"`
	Draining             int      `json:"draining,omitempty"`
	Timeout              int      `json:"drainSeconds,omitempty"`
	Definition           string   `json:"definitionId,omitempty"`
	Command              []string `json:"command,omitempty"`
	Headroom             *int     `json:"headroom,omitempty"`
	Delta                int64    `json:"memoryDeltaMiB,omitempty"`
	Continuing           bool     `json:"continuing,omitempty"`
	StageRevision        int64    `json:"stageRevision,omitempty"`
	Runtime              string   `json:"runtime,omitempty"`
	CheckedAt            string   `json:"checkedAt,omitempty"`
	InternalConfirmation string   `json:"-"`

	StageDomain string `json:"stageDomain,omitempty"`
	Baseline    string `json:"baselineId,omitempty"`
	Database    string `json:"database,omitempty"`
	Uploads     bool   `json:"uploads,omitempty"`

	Action     string `json:"action"`
	Domain     string `json:"domain"`
	Type       string `json:"type"`
	Revision   int64  `json:"revision"`
	Config     int64  `json:"config"`
	Health     string `json:"healthPath"`
	Visibility string `json:"visibility"`
	Candidate  string `json:"candidateId"`
	Release    string `json:"release"`
	Repository string `json:"repository"`
	Origin     string `json:"origin"`
	Address    string `json:"address"`
	Previous   string `json:"previousAddress,omitempty"`
	Memory     int64  `json:"memoryMiB"`
	Workers    int    `json:"workers"`
	Scheduler  bool   `json:"scheduler"`
	Protected  bool   `json:"protected"`
	Publish    bool   `json:"publish"`
	Plan       string `json:"planDigest"`
}

// StageVerb maps only explicitly permitted staging operations.
func StageVerb(op string) string {
	switch op {
	case "stage-approve-repository", "stage-approve-origin", "stage-memory", "stage-launch", "stage-discard", "stage-activate":
		return strings.TrimPrefix(op, "stage-")
	}
	return op
}
func ProcessAction(op string) bool {
	switch op {
	case "worker-scale", "worker-disable", "scheduler-disable", "worker-enable", "scheduler-enable":
		return true
	}
	return false
}
func ConfigAction(op string) bool {
	return op == "env-set" || op == "env-unset" || op == "uploads-enable"
}
func BackupAction(op string) bool {
	switch op {
	case "host-backup", "site-backup-offsite", "site-verify", "host-verify", "site-push", "host-push":
		return true
	}
	return false
}
func ServerAction(op string) bool { return BackupAction(op) && strings.HasPrefix(op, "host-") }
func RuntimeProtected(op string) bool {
	if BackupAction(op) {
		return op != "site-verify" && op != "host-verify"
	}
	return op == "database-create" || ConfigAction(op) || ProcessAction(op) && op != "worker-scale"
}
func DeploymentAction(op string) bool {
	if BackupAction(op) || op == "database-create" || ConfigAction(op) || ProcessAction(op) {
		return true
	}
	if StageVerb(op) != op {
		return true
	}
	switch op {
	case "retire", "stage-retire", "stage-promote", "stage-prepare", "stage-create", "stage-seed", "start", "stop", "restart", "memory", "approve-origin", "approve-repository", "launch", "discard", "activate":
		return true
	}
	return false
}
func Typed(op string) bool {
	if BackupAction(op) {
		return RuntimeProtected(op)
	}
	return op == "database-create" || ConfigAction(op) || ProcessAction(op) || op == "retire" || strings.HasPrefix(op, "stage-") || op == "activate" || op == "approve-origin" || op == "approve-repository" || op == "stop" || op == "restart"
}

// encoding/json substitutes U+FFFD for unpaired UTF-16 escapes.
// Reject those before decoding without banning a literal replacement character.
func validEscapes(b []byte) bool {
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' {
			continue
		}
		i++
		if i >= len(b) || b[i] != 'u' {
			continue
		}
		if i+5 > len(b) {
			return false
		}
		n, e := strconv.ParseUint(string(b[i+1:i+5]), 16, 16)
		if e != nil {
			return false
		}
		i += 4
		if n < 0xd800 || n > 0xdfff {
			continue
		}
		if n >= 0xdc00 || i+7 > len(b) || string(b[i+1:i+3]) != `\u` {
			return false
		}
		low, e := strconv.ParseUint(string(b[i+3:i+7]), 16, 16)
		if e != nil || low < 0xdc00 || low > 0xdfff {
			return false
		}
		i += 6
	}
	return true
}

// Reject duplicates, unknown keys (including case variants), nulls and
// extra JSON values on both sides of the API socket.
func exactObject(raw []byte, value any) map[string]bool {
	if !utf8.Valid(raw) || len(raw) > 4096 || !validEscapes(raw) || json.Unmarshal(raw, value) != nil {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if first, e := d.Token(); e != nil || first != json.Delim('{') {
		return nil
	}
	fields := map[string]bool{}
	for d.More() {
		k, e := d.Token()
		name, ok := k.(string)
		var v json.RawMessage
		if e != nil || !ok || fields[name] || d.Decode(&v) != nil || string(v) == "null" {
			return nil
		}
		fields[name] = true
	}
	return fields
}
func ValidSettingValue(value *string) bool {
	return value != nil && utf8.ValidString(*value) && len(*value) <= 2048 && !strings.ContainsAny(*value, "\x00\r\n")
}

func ParseDeployment(action string, raw []byte) (in Confirmation, ok bool) {
	op, preview := strings.CutSuffix(action, "_preview")
	f := exactObject(raw, &in)
	if f == nil || !DeploymentAction(op) {
		return in, false
	}
	take := func(key string) bool { found := f[key]; delete(f, key); return found }
	if !preview {
		if !take("expectedRevision") || in.Expected < 0 || !take("planDigest") || !PlanHash.MatchString(in.Plan) {
			return in, false
		}
		if Typed(op) && (!take("typedDomain") || in.Domain == "") {
			return in, false
		}
		if StageVerb(op) == "approve-repository" && (!take("typedRepository") || in.RepositoryCheck != in.Repository) {
			return in, false
		}
		if (op == "stage-promote" || op == "activate") && take("publish") && !in.Publish {
			return in, false
		}
	}
	stage := StageVerb(op) != op
	op = StageVerb(op)
	switch op {
	case "host-backup":
		ok = take("mode") && (in.Mode == "local" || in.Mode == "offsite")
	case "site-backup-offsite":
		ok = true
	case "site-verify", "host-verify", "site-push", "host-push":
		ok = take("archiveId") && backup.ValidID(in.Archive)
	case "database-create":
		ok = take("name") && site.DatabaseName(in.Name) == nil
	case "env-set", "env-unset":
		ok = take("name") && site.ValidateChanges(map[string]site.Setting{in.Name: {}}) == nil
		if op == "env-set" {
			ok = ok && take("kind") && (in.Kind == "secret" || in.Kind == "setting") && take("mode") && (in.Mode == "add" || in.Mode == "replace")
			if preview {
				ok = ok && take("value") && ValidSettingValue(in.Value)
			} else {
				ok = ok && take("draftId") && backup.ValidID(in.Draft)
			}
		}
	case "uploads-enable":
		ok = true
	case "worker-scale", "worker-disable", "scheduler-disable", "worker-enable", "scheduler-enable":
		ok = true
		role, _, _ := strings.Cut(op, "-")
		if role == "worker" {
			ok = take("group") && site.ValidGroup(in.Group)
			if op != "worker-disable" {
				ok = ok && take("replicas") && in.Replicas >= 1 && in.Replicas <= site.MaxReplicas
			}
		}
		if strings.HasSuffix(op, "-enable") {
			if in.Definition == "laravel-queue-v1" {
				take("queues")
			}
			ok = ok && take("definitionId") && take("drainSeconds") && in.Drain >= 1 && in.Drain <= 60 && ResolveDefinition(role, in.Definition, in.Group, in.Queues) != nil
		}
	case "stage-retire", "retire":
		ok = preview || take("consent") && in.Consent
	case "stage-promote":
		ok = preview || !take("schemaUnchanged") || in.SchemaUnchanged
		if take("origin") {
			_, e := site.OriginURL(in.Origin)
			ok = ok && e == nil
		}
	case "stage-prepare", "stage-create", "stage-seed":
		name, err := site.Domain(in.StageDomain)
		ok = take("stageDomain") && err == nil && name == in.StageDomain && strings.HasSuffix(name, ".test") && site.CheckCustomerDomain(name) == nil
		if op != "stage-prepare" {
			ok = ok && take("baselineId") && backup.ValidID(in.Baseline)
		}
		if op == "stage-seed" {
			ok = ok && take("policyId") && backup.ValidID(in.Policy)
		}
	case "stop", "start", "restart":
		ok = true
	case "memory":
		ok = take("memoryMiB") && in.Memory >= 128 && in.Memory <= 65536
	case "approve-origin":
		_, err := site.OriginURL(in.Origin)
		ok = take("origin") && err == nil
	case "approve-repository":
		ok = take("repository") && site.Repository(in.Repository) == nil
	case "launch":
		if take("digest") {
			ok = strings.HasPrefix(in.Digest, "sha256:") && PlanHash.MatchString(strings.TrimPrefix(in.Digest, "sha256:"))
		} else {
			_, err := site.OriginURL(in.Origin)
			ok = take("origin") && err == nil
		}
	case "discard", "activate":
		ok = take("candidateId") && backup.ValidID(in.Candidate)
		if op == "activate" {
			ok = ok && take("visibility") && (!stage && in.Visibility == "public" || in.Visibility == "local")
		}
	}
	return in, ok && len(f) == 0
}

type Verification struct {
	Environment string `json:"environmentId"`
	Operation   string `json:"operation"`
	Plan        string `json:"planDigest"`
}

func (v Verification) Valid() bool {
	if RuntimeProtected(v.Operation) {
		return backup.ValidID(v.Environment) && PlanHash.MatchString(v.Plan)
	}
	switch v.Operation {
	case "stage-retire", "retire", "stage-promote", "stage-approve-repository", "stage-approve-origin", "stage-seed", "approve-repository", "approve-origin", "activate", "rollback":
		return backup.ValidID(v.Environment) && PlanHash.MatchString(v.Plan)
	}
	return false
}

func DraftBody(op string, data []byte) (string, bool) {
	var x struct {
		Draft string `json:"draftId"`
	}
	fields := exactObject(data, &x)
	return x.Draft, fields != nil && (op == "env-set_lookup" && len(fields) == 0 || op == "env-set_cancel" && len(fields) == 1 && fields["draftId"] && backup.ValidID(x.Draft))
}
