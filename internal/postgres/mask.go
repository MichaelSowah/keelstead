// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/site"
)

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

func maskStatements(rules database.MaskRules, raw string) (string, error) {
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
	return "BEGIN; SET LOCAL search_path=pg_catalog; SET LOCAL statement_timeout=" + fmt.Sprint(database.DataLimit.Milliseconds()) + "; " + strings.Join(statements, " ") + " COMMIT;", nil
}

// CheckMask reports whether the rules fit every column of a database.
func CheckMask(ctx context.Context, rules database.MaskRules, source site.Database, ddl string) error {
	_, err := maskPlan(ctx, rules, source, ddl)
	return err
}

func maskPlan(ctx context.Context, rules database.MaskRules, target site.Database, ddl string) (string, error) {
	if err := target.Validate(); err != nil {
		return "", err
	}
	raw, err := sql(ctx, target.Physical(), target.Role(true), ddl, "SET search_path=pg_catalog;"+columnsQuery)
	if err != nil {
		return "", err
	}
	return maskStatements(rules, raw)
}

// Mask changes a copy that nobody uses yet.
func Mask(ctx context.Context, rules database.MaskRules, target site.Database, ddl string) error {
	query, err := maskPlan(ctx, rules, target, ddl)
	if err != nil {
		return err
	}
	return timed(ctx, "staging mask", database.DataLimit, func(ctx context.Context) error {
		_, err := executeSQL(ctx, target.Physical(), target.Role(true), ddl, query)
		return err
	})
}
