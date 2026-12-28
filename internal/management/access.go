// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"strings"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/composer"
	"github.com/keelstead/keelstead/internal/github"
	"github.com/keelstead/keelstead/internal/site"
)

// An access secret opens an owner at GitHub or a host of Composer packages. A
// host without a token is one that Composer may only download from.
const (
	AddAccess     = "access-add"
	ReplaceAccess = "access-replace"
	RemoveAccess  = "access-remove"
	accessGitHub  = "github"
	accessHost    = "composer"
)

// AccessAction reports a change of an access secret. The agent finds
// unfinished ones by the prefix when two-factor login is turned off.
func AccessAction(op string) bool {
	return op == AddAccess || op == ReplaceAccess || op == RemoveAccess
}

// SecretAction reports a change of anything that the server keeps for signing
// in elsewhere. It waits for no site, and no site waits for it.
func SecretAction(op string) bool { return CredentialAction(op) || AccessAction(op) }

// EntersToken reports an action whose review holds a token that the queue never
// gets.
func EntersToken(op string) bool { return op == AddAccess || op == ReplaceAccess }

// AccessUse names an access secret. LastCheck is "ok", "token_refused",
// "pending_approval" or "none".
type AccessUse struct {
	ID        string `json:"id,omitempty"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Token     bool   `json:"token"`
	LastCheck string `json:"lastCheck,omitempty"`
}

// SavedAccess is one row of the list. The token is never part of it.
type SavedAccess struct {
	AccessUse
	Username  string   `json:"username,omitempty"`
	SavedAt   string   `json:"savedAt"`
	CheckedAt string   `json:"checkedAt,omitempty"`
	Sites     []string `json:"sites"`
}

// AccessList has a command in Upgrade if the inventory is too old for them.
type AccessList struct {
	Items   []SavedAccess `json:"items"`
	Upgrade string        `json:"upgrade,omitempty"`
}

// parseAccess names the field that is wrong, if only its value is.
func parseAccess(action string, raw []byte) (in Confirmation, field string, ok bool) {
	op, preview := strings.CutSuffix(action, "_preview")
	limit := 4096
	if tokenAction(action) {
		limit = maxTokenBody
	}
	f := exactFields(raw, limit, &in)
	if f == nil || !AccessAction(op) {
		return in, "", false
	}
	take := func(name string) bool { found := f[name]; delete(f, name); return found }
	if op == AddAccess {
		take("kind")
		take("name")
	} else if !take("credentialId") || !backup.ValidID(in.Credential) {
		return in, "", false
	}
	token := false
	if EntersToken(op) {
		take("username")
		token = preview && take("token")
	}
	if !preview {
		if !take("expectedRevision") || in.Expected != 0 || !take("planDigest") || !PlanHash.MatchString(in.Plan) {
			return in, "", false
		}
		if EntersToken(op) && (!take("draftId") || !backup.ValidID(in.Draft)) {
			return in, "", false
		}
	}
	if len(f) != 0 {
		return in, "", false
	}
	if op == AddAccess {
		switch in.Kind {
		case accessGitHub:
			if !github.ValidOwner(in.Name) {
				return in, "name", false
			}
		case accessHost:
			name, err := site.Domain(in.Name)
			if err != nil {
				return in, "name", false
			}
			in.Name = name
		default:
			return in, "kind", false
		}
		if preview && in.Kind == accessGitHub && !token {
			return in, "token", false
		}
	}
	if in.Username != "" && (in.Kind == accessGitHub || !validUsername(in.Username)) {
		return in, "username", false
	}
	if token {
		// The kind is not known for a new token. One of GitHub is always longer.
		if !ValidToken(in.Token) || composer.CheckSecret([]byte(*in.Token)) != nil {
			return in, "token", false
		}
		// From here on nothing writes it into a text by accident.
		in.Secret, in.Token = []byte(*in.Token), nil
	}
	return in, "", true
}
