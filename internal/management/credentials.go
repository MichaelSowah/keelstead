// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	// MaxToken is far above any token a registry makes.
	MaxToken = 4 << 10
	// maxTokenBody fits that token with every byte escaped, and maxTokenFrame
	// the body in its base64 envelope.
	maxTokenBody  = 6*MaxToken + 4<<10
	maxTokenFrame = 2 * maxTokenBody
)

// CredentialUse names a saved login without its user name. LastCheck is "ok",
// "refused" or "none".
type CredentialUse struct {
	ID        string `json:"id,omitempty"`
	Registry  string `json:"registry"`
	Owner     string `json:"owner,omitempty"`
	LastCheck string `json:"lastCheck,omitempty"`
}

// SavedCredential is one row of the list. The token is never part of it.
type SavedCredential struct {
	ID        string   `json:"id"`
	Registry  string   `json:"registry"`
	Owner     string   `json:"owner,omitempty"`
	Username  string   `json:"username"`
	CreatedAt string   `json:"createdAt"`
	ChangedAt string   `json:"changedAt"`
	LastCheck string   `json:"lastCheck"`
	CheckedAt string   `json:"checkedAt,omitempty"`
	Sites     []string `json:"sites"`
}
type CredentialList struct {
	Items []SavedCredential `json:"items"`
}

// CredentialAction reports a change of a saved registry login. The agent
// finds unfinished ones by this prefix when two-factor login is turned off.
func CredentialAction(op string) bool {
	return op == "credential-add" || op == "credential-replace" || op == "credential-remove"
}

// CarriesToken reports an action whose review and payload hold a token.
func CarriesToken(op string) bool { return op == "credential-add" || op == "credential-replace" }

func tokenAction(action string) bool {
	op, preview := strings.CutSuffix(action, "_preview")
	return preview && (CarriesToken(op) || EntersToken(op))
}

func printable(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

func ValidToken(token *string) bool {
	return token != nil && *token != "" && len(*token) <= MaxToken && printable(*token)
}

// A colon ends the user name where a registry reads both together.
func validUsername(name string) bool {
	return name != "" && len(name) <= 255 && printable(name) && !strings.Contains(name, ":")
}

// parseCredential names the field that is wrong, if only its value is.
func parseCredential(action string, raw []byte) (in Confirmation, field string, ok bool) {
	op, preview := strings.CutSuffix(action, "_preview")
	limit := 4096
	if tokenAction(action) {
		limit = maxTokenBody
	}
	f := exactFields(raw, limit, &in)
	if f == nil || !CredentialAction(op) {
		return in, "", false
	}
	var allowed []string
	switch op {
	case "credential-add":
		allowed = []string{"registry", "owner", "username"}
	case "credential-replace":
		allowed = []string{"credentialId", "username"}
	case "credential-remove":
		allowed = []string{"credentialId"}
	}
	if preview && CarriesToken(op) {
		allowed = append(allowed, "token")
	}
	if !preview {
		allowed = append(allowed, "expectedRevision", "planDigest")
		if !f["expectedRevision"] || in.Expected != 0 || !PlanHash.MatchString(in.Plan) {
			return in, "", false
		}
		if CarriesToken(op) {
			allowed = append(allowed, "draftId")
			if !backup.ValidID(in.Draft) {
				return in, "", false
			}
		}
	}
	for _, name := range allowed {
		delete(f, name)
	}
	if len(f) != 0 || op != "credential-add" && !backup.ValidID(in.Credential) {
		return in, "", false
	}
	if op == "credential-add" {
		registry, owner, wrong := site.ParseRegistry(in.Registry, in.Owner)
		if wrong != "" {
			return in, wrong, false
		}
		in.Registry, in.Owner = registry, owner
	}
	if CarriesToken(op) && !validUsername(in.Username) {
		return in, "username", false
	}
	if preview && CarriesToken(op) && !ValidToken(in.Token) {
		return in, "token", false
	}
	return in, "", true
}
