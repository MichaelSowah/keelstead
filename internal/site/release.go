// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Release is what an operator chooses for a container release. Label is a
// name to recognize it by. Names supplies the standard database variables.
type Release struct {
	Image, Folder, Label string
	Names                bool
}

func (c Candidate) Release() Release { return Release{c.Image, c.Folder, c.Label, c.Names} }

var (
	SetupUpgrade = errors.New("this choice requires inventory schema 29; run keelstead inventory upgrade --to=29 first")
	ErrPrivate   = errors.New("this site is private; put it online first")
	ErrSetupOpen = errors.New("this site's setup is not finished; choose Continue on the site to run its migrations and put it online")
)

// ValidLabel accepts one short line of visible text, such as an image tag or
// what an operator types.
func ValidLabel(value string) bool {
	return value != "" && utf8.ValidString(value) && utf8.RuneCountInString(value) <= 128 && value == strings.TrimSpace(value) &&
		!strings.ContainsFunc(value, func(r rune) bool { return !unicode.IsPrint(r) })
}

var connectionNames = []string{"DATABASE_URL", "DB_URL", "DB_CONNECTION", "DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"}

// ConnectionNames lists the standard variables a site can get with its
// managed database, beside PG*. One value set by hand turns them all off, so
// that an application never reads half of each.
func (s Spec) ConnectionNames(settings map[string]Setting) []string {
	if s.Type != "php" {
		return nil
	}
	for name := range settings {
		if slices.Contains(connectionNames, name) {
			return nil
		}
	}
	return slices.Clone(connectionNames)
}

// DatabaseVariables lists the variables a site gets for one of its databases.
// Every one after the first has its own name in front, on any type of site.
func (s Site) DatabaseVariables(d Database, settings map[string]Setting) []string {
	if d.ID == s.Database.ID {
		return s.ConnectionNames(settings)
	}
	names := d.prefixed(connectionNames)
	for _, name := range names {
		if _, own := settings[name]; own {
			return nil
		}
	}
	return names
}

func (d Database) prefixed(list []string) []string {
	out := make([]string, len(list))
	for i, v := range list {
		out[i] = strings.ToUpper(d.Name) + "_" + v
	}
	return out
}

// FurtherConnection returns the values of DatabaseVariables for the
// application's own login, for a database after the first.
func (d Database) FurtherConnection(password string) []string {
	return d.prefixed(d.Connection(false, password))
}

// Connection returns the values of ConnectionNames in the same order. The
// host in the address itself is ignored. An empty one is refused by Laravel.
func (d Database) Connection(migration bool, password string) []string {
	role := d.Role(migration)
	u := url.URL{Scheme: "postgresql", User: url.UserPassword(role, password), Host: "localhost:5432", Path: "/" + d.Physical(), RawQuery: url.Values{"host": {Socket}}.Encode()}
	values := []string{u.String(), u.String(), "pgsql", Socket, "5432", d.Physical(), role, password}
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = connectionNames[i] + "=" + v
	}
	return out
}
