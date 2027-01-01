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
	"time"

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

// SaveLogin gives the site what it needs to check one login, and removes those
// that ended. It uses the login of the site, as WordPress does.
func SaveLogin(ctx context.Context, d site.Database, password, prefix string, l wordpress.Login, now time.Time) error {
	if err := valid(d); err != nil {
		return err
	}
	if !tablePrefix.MatchString(prefix) {
		return errors.New("invalid prefix of the tables")
	}
	_, err := execute(ctx, d.Role(false), password, d.Physical(), loginQuery(prefix, l, now))
	return err
}

func loginQuery(prefix string, l wordpress.Login, now time.Time) string {
	table := quoted(prefix + "options")
	return fmt.Sprintf("SET SESSION innodb_lock_wait_timeout=2;\nDELETE FROM %s WHERE option_name LIKE '%s%%' AND LEFT(option_value,10)<'%s';\n", table, strings.ReplaceAll(wordpress.LoginOption, "_", `\_`), wordpress.LoginEnd(now)) +
		fmt.Sprintf("INSERT INTO %s (option_name,option_value,autoload) VALUES (CONVERT(X'%x' USING utf8mb4),CONVERT(X'%x' USING utf8mb4),'no');\n", table, l.Name, l.Value)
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
		q += fmt.Sprintf("SELECT '%s',HEX(LEFT(u.user_login,60)) FROM %s u JOIN %s m ON m.user_id=u.ID WHERE m.meta_key='%s' AND m.meta_value LIKE '%%\"administrator\";b:1;%%' GROUP BY u.ID,u.user_login ORDER BY u.ID LIMIT 50;\n",
			wordpress.FactAdministrator, quoted(prefix+"users"), quoted(prefix+"usermeta"), prefix+"capabilities")
	}
	if network {
		q += fmt.Sprintf("SELECT meta_key,HEX(LEFT(meta_value,262144)) FROM %s WHERE site_id=1 AND meta_key='%s' LIMIT 1;\n", quoted(prefix+"sitemeta"), wordpress.FactNetwork)
	}
	return q
}

func readFacts(out string) (wordpress.Facts, error) {
	values := map[string]string{}
	var administrators []string
	for row := range strings.Lines(out) {
		name, digits, ok := strings.Cut(strings.TrimRight(row, "\n"), "\t")
		value, err := hex.DecodeString(digits)
		if !ok || err != nil {
			return wordpress.Facts{}, errors.New("unexpected answer about WordPress")
		}
		if name != wordpress.FactAdministrator {
			values[name] = string(value)
		} else if wordpress.LoginName(string(value)) {
			administrators = append(administrators, string(value))
		}
	}
	if values[wordpress.FactTheme] == "" {
		return wordpress.Facts{}, errors.New("the database has no WordPress")
	}
	f := wordpress.ReadFacts(values)
	f.Administrators = administrators
	return f, nil
}
