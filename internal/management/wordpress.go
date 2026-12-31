// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/mail"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// SetupWordPress is what a new WordPress asks for. The password exists only in the
// encrypted request. Continue sends nothing but a password.
type SetupWordPress struct {
	Title         string `json:"title,omitempty"`
	Administrator string `json:"administrator,omitempty"`
	Email         string `json:"email,omitempty"`
	Password      string `json:"password,omitempty"`
	Language      string `json:"language,omitempty"`
	Mode          string `json:"mode,omitempty"`
	Network       bool   `json:"network,omitempty"`
}

// FieldWordPress names this part of a form in a refusal.
const FieldWordPress = "wordpress"

// The fields of a new WordPress in a refusal.
const (
	FieldTitle         = "wordpress.title"
	FieldAdministrator = "wordpress.administrator"
	FieldEmail         = "wordpress.email"
	FieldPassword      = "wordpress.password"
)

const (
	minAdministratorPassword = 12
	maxAdministratorPassword = 256
)

func isWordPress(preset string) bool { return preset == WordPress || preset == WooCommerce }

// validWordPress checks a form with one of the two presets, and that no other
// form has a part for it.
func (s Setup) validWordPress() SetupError {
	w := s.WordPress
	if !isWordPress(s.Preset) {
		if w != nil {
			return badSetup
		}
		return SetupError{}
	}
	if s.Prepared == "" || s.Database && s.DatabaseEngine != site.MySQL {
		return SetupError{Code: "wordpress_mysql", Field: "databaseEngine"}
	}
	if w == nil {
		return SetupError{}
	}
	if !s.Database || *s.Folder != "." || s.Writable != nil || s.Commands != nil || w.Mode != wordpress.Standard && w.Mode != wordpress.Managed ||
		w.Language != "" && !wordpress.ValidLanguage(w.Language) || w.Network && s.Access != "public" {
		return badSetup
	}
	// The sites of a network share one address without a port.
	if w.Network && site.URL(s.Domain) != "https://"+s.Domain {
		return SetupError{Code: "wordpress_network", Field: "domain"}
	}
	if w.Title == "" || strings.TrimSpace(w.Title) != w.Title || utf8.RuneCountInString(w.Title) > 200 || !oneLine(w.Title) {
		return SetupError{Code: "invalid", Field: FieldTitle}
	}
	if !site.ValidAdministrator(w.Administrator) {
		return SetupError{Code: "invalid", Field: FieldAdministrator}
	}
	if !validEmail(w.Email) {
		return SetupError{Code: "invalid", Field: FieldEmail}
	}
	if bad := w.validPassword(); bad.Code != "" {
		return bad
	}
	set := map[string]site.Setting{}
	for _, v := range s.Variables {
		if v.Name == wordpress.KeyVariable || v.Name == site.AddressVariable {
			return SetupError{Code: "managed_setting", Variable: v.Name}
		}
		set[v.Name] = site.Setting{}
		if s.ConnectionNames(set) == nil {
			return SetupError{Code: "managed_setting", Variable: v.Name}
		}
	}
	return SetupError{}
}

func (w SetupWordPress) validPassword() SetupError {
	if n := utf8.RuneCountInString(w.Password); n < minAdministratorPassword || len(w.Password) > maxAdministratorPassword || !oneLine(w.Password) || strings.TrimSpace(w.Password) != w.Password {
		return SetupError{Code: "wordpress_password", Field: FieldPassword}
	}
	return SetupError{}
}

func oneLine(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsPrint(r) })
}

// validEmail accepts a plain address. It starts with a letter or a number, so that
// no command takes it for an option.
func validEmail(text string) bool {
	a, err := mail.ParseAddress(text)
	if err != nil || a.Address != text || len(text) > 100 || !oneLine(text) || strings.ContainsAny(text, " \"'\\<>,;()") {
		return false
	}
	c := text[0]
	_, domain, _ := strings.Cut(text, "@")
	return (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') && strings.Contains(domain, ".")
}

// Site is what the new site keeps of it.
func (s Setup) SiteWordPress() site.WordPress {
	switch w := s.WordPress; {
	case !isWordPress(s.Preset):
		return site.WordPress{}
	case w == nil:
		return site.WordPress{Mode: wordpress.Project}
	default:
		return site.WordPress{Mode: w.Mode, Network: w.Network, Updates: true, Administrator: w.Administrator}
	}
}

// parseWordPress reads that part. Continue has only a password in it.
func parseWordPress(raw []byte, again bool) *SetupWordPress {
	var w SetupWordPress
	f := exactFields(raw, MaxSetup, &w)
	want := []string{"title", "administrator", "email", "password", "language", "mode", "network"}
	if again {
		want = []string{"password"}
	}
	if len(f) != len(want) || slices.ContainsFunc(want, func(name string) bool { return !f[name] }) {
		return nil
	}
	return &w
}
