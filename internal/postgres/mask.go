// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

type maskRule struct{ Table, Column, Action string }
type maskPlan []maskRule

// Mask holds the rules of each database by its name. Rules without a name
// belong to the only database of a site.
type Mask struct {
	only  maskPlan
	named map[string]maskPlan
}

// For returns the rules of one database. It refuses a file that leaves out a
// database of the site or names one that the site does not have.
func (m Mask) For(name string, all []string) (maskPlan, error) {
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

var simpleName = regexp.MustCompile("^[a-z_][a-z0-9_]{0,62}$")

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
	m.named = map[string]maskPlan{}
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

func parseRules(raw []byte) (maskPlan, error) {
	var rules maskPlan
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

// Refuse data stores that are not covered by the public table policy.
const columnsQuery = `
SELECT coalesce(json_agg(json_build_array(n.nspname,c.relname,a.attname,c.relkind,
 c.relrowsecurity OR c.relispartition OR c.relhastriggers AND EXISTS(
 SELECT 1 FROM pg_trigger t WHERE t.tgrelid=c.oid AND NOT t.tgisinternal)
 OR a.attgenerated<>'' OR EXISTS(SELECT 1 FROM pg_inherits i WHERE i.inhrelid=c.oid)
 OR EXISTS (SELECT 1 FROM pg_largeobject_metadata))), '[]')
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
 WHERE c.relkind IN ('r','m','p','f') AND n.nspname NOT IN ('pg_catalog','information_schema')
 AND n.nspname NOT LIKE 'pg_toast%';`

func (rules maskPlan) statements(raw string) (string, error) {
	var cols [][]any
	if json.Unmarshal([]byte(raw), &cols) != nil || len(cols) != len(rules) {
		return "", errors.New("mask must classify every stored column exactly once")
	}
	expected := map[string]bool{}
	for _, c := range cols {
		if len(c) != 5 || c[0] != "public" || c[3] != "r" || c[4] != false {
			return "", errors.New("masking requires ordinary public tables without generated columns, user triggers, inheritance, row policies or large objects")
		}
		expected[fmt.Sprint(c[1], ".", c[2])] = true
	}
	sets := map[string][]string{}
	for _, r := range rules {
		k := r.Table + "." + r.Column
		if !expected[k] {
			return "", errors.New("mask column mismatch: " + k)
		}
		delete(expected, k)
		var v string
		switch r.Action {
		case "keep":
			continue
		case "email":
			v = "pg_catalog.gen_random_uuid()::text || '@example.invalid'"
		case "random":
			v = "pg_catalog.gen_random_uuid()::text"
		case "null":
			v = "NULL"
		default:
			return "", errors.New("invalid mask")
		}
		sets[r.Table] = append(sets[r.Table], fmt.Sprintf(`"%s"=%s`, r.Column, v))
	}
	var statements []string
	for table, assignments := range sets {
		statements = append(statements, fmt.Sprintf(`UPDATE ONLY public."%s" SET %s;`, table, strings.Join(assignments, ",")))
	}
	sort.Strings(statements)
	return "BEGIN; SET LOCAL search_path=pg_catalog; SET LOCAL statement_timeout=" + fmt.Sprint(dataLimit.Milliseconds()) + "; " + strings.Join(statements, " ") + " COMMIT;", nil
}

func (rules maskPlan) Check(ctx context.Context, source site.Database, ddl string) error {
	_, err := rules.plan(ctx, source, ddl)
	return err
}
func (rules maskPlan) plan(ctx context.Context, target site.Database, ddl string) (string, error) {
	if err := target.Validate(); err != nil {
		return "", err
	}
	raw, err := sql(ctx, target.Physical(), target.Role(true), ddl, "SET search_path=pg_catalog;"+columnsQuery)
	if err != nil {
		return "", err
	}
	return rules.statements(raw)
}
func (rules maskPlan) Apply(ctx context.Context, target site.Database, ddl string) error {
	query, err := rules.plan(ctx, target, ddl)
	if err != nil {
		return err
	}
	return timed(ctx, "staging mask", dataLimit, func(ctx context.Context) error {
		_, err := executeSQL(ctx, target.Physical(), target.Role(true), ddl, query)
		return err
	})
}
