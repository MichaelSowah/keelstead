// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package database

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// MaskRule says what a staging copy keeps of one column.
type MaskRule struct{ Table, Column, Action string }

// MaskRules are the ones of one database.
type MaskRules []MaskRule

// Mask holds the rules of each database by its name. Rules without a name
// belong to the only database of a site.
type Mask struct {
	only  MaskRules
	named map[string]MaskRules
}

// For returns the rules of one database. It refuses a file that leaves out a
// database of the site or names one that the site does not have.
func (m Mask) For(name string, all []string) (MaskRules, error) {
	if m.only != nil {
		if len(all) != 1 {
			return nil, errors.New("this site has several databases; give the masking rules of each one under its name")
		}
		return m.only, nil
	}
	for _, n := range all {
		if _, ok := m.named[n]; !ok {
			return nil, errors.New("no masking rules for database " + n)
		}
	}
	if len(m.named) != len(all) {
		return nil, errors.New("masking rules for a database that this site does not have")
	}
	return m.named[name], nil
}

// MarshalJSON keeps the token of a reviewed copy bound to these rules.
func (m Mask) MarshalJSON() ([]byte, error) {
	if m.only != nil {
		return json.Marshal(m.only)
	}
	return json.Marshal(m.named)
}

// The letters can be large ones too, because MySQL keeps them in a column.
var simpleName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,63}$")

// Only fixed SQL expressions and simple identifiers. There is no arbitrary
// script runner, and the migration role can write only the unpublished copy.
func ParseMask(raw []byte) (m Mask, err error) {
	bad := errors.New("expected a JSON array of table, column and action rules, or an object with such an array for each database")
	if !json.Valid(raw) {
		return m, bad
	}
	if !strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
		if m.only, err = parseRules(raw); err == nil && len(m.only) == 0 {
			err = bad
		}
		return m, err
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	if _, err = d.Token(); err != nil {
		return m, bad
	}
	m.named = map[string]MaskRules{}
	for d.More() {
		name, err := d.Token()
		if err != nil {
			return m, bad
		}
		db := fmt.Sprint(name)
		var rules json.RawMessage
		if _, twice := m.named[db]; twice || site.DatabaseName(db) != nil || d.Decode(&rules) != nil {
			return m, errors.New("invalid or repeated database in the masking rules")
		}
		// A database without tables has an empty list.
		if m.named[db], err = parseRules(rules); err != nil {
			return m, err
		}
	}
	if len(m.named) == 0 {
		return m, bad
	}
	return m, nil
}

func parseRules(raw []byte) (MaskRules, error) {
	var rules MaskRules
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if d.Decode(&rules) != nil || rules == nil {
		return nil, errors.New("expected a JSON array of table, column and action rules")
	}
	seen := map[string]bool{}
	for _, r := range rules {
		if !simpleName.MatchString(r.Table) || !simpleName.MatchString(r.Column) || seen[r.Table+"."+r.Column] {
			return nil, errors.New("invalid or duplicate masking column")
		}
		seen[r.Table+"."+r.Column] = true
		switch r.Action {
		case "email", "random", "null", "keep":
		default:
			return nil, errors.New("choose keep, email, random or null")
		}
	}
	return rules, nil
}
