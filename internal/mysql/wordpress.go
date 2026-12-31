// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

var tablePrefix = regexp.MustCompile(`^[A-Za-z0-9_]{1,40}$`)

// WordPress reads what the dashboard shows of one, as the login of the site. It
// starts no container and no code of the site.
func WordPress(ctx context.Context, d site.Database, password, prefix, administrator string, network bool) (wordpress.Facts, error) {
	if err := valid(d); err != nil {
		return wordpress.Facts{}, err
	}
	if !tablePrefix.MatchString(prefix) {
		return wordpress.Facts{}, errors.New("invalid prefix of the tables")
	}
	out, err := execute(ctx, d.Role(false), password, d.Physical(), factsQuery(prefix, administrator, network))
	if err != nil {
		return wordpress.Facts{}, err
	}
	return readFacts(out)
}

// factsQuery asks for a limited part of each value, as hexadecimal digits: a value
// can have any character.
// The rule for comparing is the one that WordPress gives its tables.
func factsQuery(prefix, administrator string, network bool) string {
	const start = "SET SESSION max_execution_time=3000;\n"
	q := start + fmt.Sprintf("SELECT option_name,HEX(LEFT(option_value,262144)) FROM %s WHERE option_name IN ('%s','%s','%s','%s');\n",
		quoted(prefix+"options"), wordpress.FactTitle, wordpress.FactPlugins, wordpress.FactTheme, wordpress.FactParent)
	if administrator != "" {
		q += fmt.Sprintf("SELECT '%s',HEX(LEFT(user_email,100)) FROM %s WHERE user_login=CONVERT(X'%x' USING utf8mb4) COLLATE utf8mb4_unicode_520_ci LIMIT 1;\n", wordpress.FactEmail, quoted(prefix+"users"), administrator)
	}
	if network {
		q += fmt.Sprintf("SELECT meta_key,HEX(LEFT(meta_value,262144)) FROM %s WHERE site_id=1 AND meta_key='%s' LIMIT 1;\n", quoted(prefix+"sitemeta"), wordpress.FactNetwork)
	}
	return q
}

func readFacts(out string) (wordpress.Facts, error) {
	values := map[string]string{}
	for row := range strings.Lines(out) {
		name, digits, ok := strings.Cut(strings.TrimRight(row, "\n"), "\t")
		value, err := hex.DecodeString(digits)
		if !ok || err != nil {
			return wordpress.Facts{}, errors.New("unexpected answer about WordPress")
		}
		values[name] = string(value)
	}
	if values[wordpress.FactTheme] == "" {
		return wordpress.Facts{}, errors.New("the database has no WordPress")
	}
	return wordpress.ReadFacts(values), nil
}
