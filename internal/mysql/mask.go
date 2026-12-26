// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/site"
)

// Each column with whether Keelstead can mask its table, and whether MySQL
// writes the time of a change into it.
const columnsQuery = `SELECT COALESCE(JSON_ARRAYAGG(JSON_ARRAY(c.TABLE_NAME,c.COLUMN_NAME,
 t.ENGINE='InnoDB' AND c.GENERATION_EXPRESSION='' AND NOT EXISTS(SELECT 1 FROM information_schema.TRIGGERS g WHERE g.EVENT_OBJECT_SCHEMA=t.TABLE_SCHEMA AND g.EVENT_OBJECT_TABLE=t.TABLE_NAME),
 LOCATE('on update',c.EXTRA)>0)),JSON_ARRAY())
 FROM information_schema.TABLES t JOIN information_schema.COLUMNS c ON c.TABLE_SCHEMA=t.TABLE_SCHEMA AND c.TABLE_NAME=t.TABLE_NAME
 WHERE t.TABLE_SCHEMA=DATABASE() AND t.TABLE_TYPE='BASE TABLE';`

func maskStatements(rules database.MaskRules, raw string) (string, error) {
	var cols [][]any
	if json.Unmarshal([]byte(raw), &cols) != nil || len(cols) != len(rules) {
		return "", errors.New("mask must classify every stored column exactly once")
	}
	stamped := map[string]bool{}
	for _, c := range cols {
		if len(c) != 4 || c[2] != 1.0 && c[2] != true {
			return "", errors.New("masking requires ordinary tables without generated columns or triggers")
		}
		stamped[fmt.Sprint(c[0], ".", c[1])] = c[3] == 1.0 || c[3] == true
	}
	sets, changed := map[string][]string{}, map[string]bool{}
	for _, r := range rules {
		k := r.Table + "." + r.Column
		byItself, ok := stamped[k]
		if !ok {
			return "", errors.New("mask column mismatch: " + k)
		}
		delete(stamped, k)
		var v string
		switch r.Action {
		case "keep":
			if !byItself {
				continue
			}
			// Otherwise it would become the time of the masking.
			sets[r.Table] = append(sets[r.Table], quoted(r.Column)+"="+quoted(r.Column))
			continue
		case "email":
			v = "CONCAT(LOWER(HEX(RANDOM_BYTES(16))),'@example.invalid')"
		case "random":
			v = "LOWER(HEX(RANDOM_BYTES(16)))"
		case "null":
			v = "NULL"
		default:
			return "", errors.New("invalid mask")
		}
		changed[r.Table] = true
		sets[r.Table] = append(sets[r.Table], quoted(r.Column)+"="+v)
	}
	var statements []string
	for table := range changed {
		statements = append(statements, fmt.Sprintf("UPDATE %s SET %s;", quoted(table), strings.Join(sets[table], ",")))
	}
	slices.Sort(statements)
	// A value that does not fit is an error, never cut.
	return "SET SESSION sql_mode='STRICT_ALL_TABLES'; START TRANSACTION; " + strings.Join(statements, " ") + " COMMIT;", nil
}

func maskPlan(ctx context.Context, rules database.MaskRules, d site.Database, ddl string) (string, error) {
	if err := valid(d); err != nil {
		return "", err
	}
	raw, err := sql(ctx, d.Role(true), ddl, d.Physical(), columnsQuery)
	if err != nil {
		return "", err
	}
	return maskStatements(rules, raw)
}

// CheckMask reports whether the rules fit every column of a database.
func CheckMask(ctx context.Context, rules database.MaskRules, d site.Database, ddl string) error {
	_, err := maskPlan(ctx, rules, d, ddl)
	return err
}

// Mask changes a copy that nobody uses yet.
func Mask(ctx context.Context, rules database.MaskRules, d site.Database, ddl string) error {
	query, err := maskPlan(ctx, rules, d, ddl)
	if err != nil {
		return err
	}
	return timed(ctx, "staging mask", database.DataLimit, func(ctx context.Context) error {
		_, err := execute(ctx, d.Role(true), ddl, d.Physical(), query)
		return err
	})
}
