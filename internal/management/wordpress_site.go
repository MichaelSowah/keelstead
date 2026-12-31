// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"strings"

	"github.com/keelstead/keelstead/internal/wordpress"
)

const (
	// WordPressPassword gives the administrator of a WordPress a new password. Like
	// an access secret it stays in the memory of the agent.
	WordPressPassword = "wordpress-password"
	// WordPressUpdates turns the security releases of WordPress on or off.
	WordPressUpdates = "wordpress-updates"
)

// WordPressAction reports a change of a WordPress that brings no files.
func WordPressAction(op string) bool { return op == WordPressPassword || op == WordPressUpdates }

// Holds reports an action whose review holds a secret that the queue never gets.
func Holds(op string) bool {
	return op == InstallCertificate || EntersToken(op) || op == WordPressPassword
}

// PasswordRule is the refusal of a password for an administrator, or empty.
func PasswordRule(password string) SetupError {
	return SetupWordPress{Password: password}.validPassword()
}

// parseWordPressAction reads the values of the two actions. A password leaves the text
// at once, so that nothing writes it by accident.
func parseWordPressAction(op string, preview bool, in *Confirmation, take func(string) bool) (field string, ok bool) {
	if op == WordPressUpdates {
		return "", take("updates") && in.Updates != nil
	}
	if !preview {
		return "", take("draftId") && in.Draft != ""
	}
	if !take("adminPassword") || in.AdminPassword == nil {
		return FieldPassword, false
	}
	password := *in.AdminPassword
	in.AdminPassword = nil
	if PasswordRule(password).Code != "" {
		return FieldPassword, false
	}
	in.Secret = []byte(password)
	return "", true
}

// passwordRefused says that a body has a password which breaks the rule.
func passwordRefused(op string, data []byte) SetupError {
	if op != WordPressPassword+"_preview" {
		return SetupError{}
	}
	var in Confirmation
	f := exactFields(data, 4096, &in)
	if len(f) != 1 || !f["adminPassword"] || in.AdminPassword == nil {
		return SetupError{}
	}
	return PasswordRule(strings.Clone(*in.AdminPassword))
}

// Requests about a WordPress that change nothing which is online.
const (
	WordPressRead = "wordpress"
	// WordPressLogin gives a pass for one login to wp-admin. See wordpress.NewLogin.
	WordPressLogin = "wordpress_login"
	// WordPressLook asks wordpress.org for newer versions now.
	WordPressLook = "wordpress_check"
	// WordPressSearch looks for a plugin or a theme.
	WordPressSearch = "wordpress_search"
)

// WordPressState is the panel of one site. Known says that its database answered:
// without it Active, Title and Email say nothing.
type WordPressState struct {
	Mode          string `json:"mode"`
	Network       bool   `json:"network"`
	Updates       bool   `json:"updates"`
	Version       string `json:"version"`
	Next          string `json:"next,omitempty"`
	PHP           string `json:"phpVersion"`
	Known         bool   `json:"known"`
	Title         string `json:"title"`
	Administrator string `json:"administrator"`
	// Administrators are the names that can log in from here.
	Administrators []string        `json:"administrators"`
	Email          string          `json:"email"`
	Plugins        []WordPressItem `json:"plugins"`
	Themes         []WordPressItem `json:"themes"`
	// Changed are files that differ from those of wordpress.org.
	Changed     []string `json:"changed"`
	MoreChanged int      `json:"moreChanged,omitempty"`
	CheckedAt   string   `json:"checkedAt,omitempty"`
	Checking    bool     `json:"checking"`
	// CheckError is the reason why the last look at wordpress.org failed.
	CheckError string `json:"checkError,omitempty"`
}

// WordPressItem is a plugin or a theme. Directory says that updates come from
// wordpress.org, and Own that only its owner has them. Before the first look at
// wordpress.org neither is known.
type WordPressItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Next      string `json:"next,omitempty"`
	Active    bool   `json:"active"`
	Directory bool   `json:"directory"`
	Own       bool   `json:"own,omitempty"`
}

// PackageSearch is a question for the directory.
type PackageSearch struct {
	Kind  string `json:"kind"`
	Query string `json:"query"`
}

// WordPressPackages are its answers for one site.
type WordPressPackages struct {
	Items []WordPressPackage `json:"items"`
}

// WordPressPackage is one of them. NeedsPHP and NeedsWordPress are there if the
// site has an older one. Also are others that it needs and the site lacks.
type WordPressPackage struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Version        string   `json:"version"`
	Author         string   `json:"author"`
	Installed      bool     `json:"installed"`
	Tested         bool     `json:"tested"`
	NeedsPHP       string   `json:"needsPhp,omitempty"`
	NeedsWordPress string   `json:"needsWordPress,omitempty"`
	Also           []string `json:"also,omitempty"`
}

// ParsePackageSearch reads the question.
func ParsePackageSearch(raw []byte) (in PackageSearch, ok bool) {
	f := exactObject(raw, &in)
	return in, len(f) == 2 && f["kind"] && f["query"] && (in.Kind == wordpress.Plugin || in.Kind == wordpress.Theme) && wordpress.ValidSearch(in.Query)
}
