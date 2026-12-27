// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package mysql manages databases on the local MySQL 8.0 server.
package mysql

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	client = "/usr/bin/mysql"
	socket = site.MySQLSocketFile
)

// A backup records the exact version, such as 8.0.46.
var version = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func timed(ctx context.Context, operation string, limit time.Duration, run func(context.Context) error) error {
	return database.Timed(ctx, "MySQL", operation, limit, run)
}

// options of every client. It reads no settings file and runs no command of
// its own, whatever the text that it gets. Without --comments it would take
// the comments out of a procedure.
func options(user string, more ...string) []string {
	return append([]string{"--no-defaults", "--socket=" + socket, "--user=" + user, "--connect-timeout=4", "--default-character-set=utf8mb4",
		"--batch", "--raw", "--comments", "--skip-column-names", "--binary-mode", "--skip-system-command", "--local-infile=0"}, more...)
}

func environment(password string) []string {
	return []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "MYSQL_PWD=" + password}
}

// admin runs a query as the administrator. MySQL lets only root of this server
// in that way, and without a password. It never opens a database: a session of
// root in one is a backup.
func admin(ctx context.Context, query string) (string, error) { return sql(ctx, "root", "", "", query) }

func sql(ctx context.Context, user, password, db, query string) (out string, err error) {
	err = timed(ctx, "administrative query", database.AdminLimit, func(ctx context.Context) (e error) {
		out, e = execute(ctx, user, password, db, query)
		return e
	})
	return out, err
}

func execute(ctx context.Context, user, password, db, query string) (string, error) {
	if user != "root" && password == "" {
		return "", errors.New("database password required")
	}
	args := options(user)
	if db != "" {
		args = append(args, db)
	}
	cmd := helper.Command(ctx, client, args...)
	cmd.Env = environment(password)
	cmd.Stdin = strings.NewReader(query)
	data, err := cmd.Output()
	if err != nil {
		return "", errors.New("MySQL operation failed")
	}
	return strings.TrimSpace(string(data)), nil
}

// The names are checked: small letters, numbers and underscores.
func quoted(name string) string { return "`" + name + "`" }

// pattern is a database in a grant. There an underscore stands for any
// character, so shop_a would also open shopxa.
func pattern(name string) string { return strings.ReplaceAll(name, "_", `\_`) }

func account(name string) string { return "'" + name + "'@'localhost'" }

// Ready checks that the server answers its administrator, is version 8.0, and
// listens on no network port.
func Ready(ctx context.Context) error {
	out, err := admin(ctx, `SELECT VERSION() LIKE '8.0.%',@@skip_networking,
 (SELECT COUNT(*) FROM information_schema.PLUGINS WHERE PLUGIN_NAME='mysqlx' AND PLUGIN_STATUS='ACTIVE');`)
	if err != nil {
		return errors.New("MySQL does not answer; check mysql.service")
	}
	if out != "1\t1\t0" {
		return errors.New("MySQL is not version 8.0, or has a network port; check /etc/mysql")
	}
	return nil
}

// Version is the exact version of the server.
func Version(ctx context.Context) (string, error) {
	out, err := admin(ctx, "SELECT SUBSTRING_INDEX(VERSION(),'-',1);")
	if err == nil && !version.MatchString(out) {
		err = errors.New("cannot read the MySQL version")
	}
	return out, err
}

// Size reads a database's size in bytes. The caller bounds the time.
func Size(ctx context.Context, d site.Database) (int64, error) {
	if err := valid(d); err != nil {
		return 0, err
	}
	out, err := execute(ctx, "root", "", "", "SELECT COALESCE(SUM(FILE_SIZE),0) FROM information_schema.INNODB_TABLESPACES WHERE NAME LIKE '"+pattern(d.Physical())+"/%';")
	if err != nil {
		return 0, err
	}
	size, err := strconv.ParseInt(out, 10, 64)
	if err != nil || size < 0 {
		return 0, errors.New("invalid database size")
	}
	return size, nil
}

// Empty reports that no table, view or routine exists in a managed database.
// Only then can a first migration not touch anyone's data.
func Empty(ctx context.Context, d site.Database) (bool, error) {
	if err := valid(d); err != nil {
		return false, err
	}
	out, err := admin(ctx, fmt.Sprintf(`SELECT (SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA='%[1]s')
 +(SELECT COUNT(*) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA='%[1]s') FROM information_schema.SCHEMATA WHERE SCHEMA_NAME='%[1]s';`, d.Physical()))
	if err == nil && out == "" {
		err = errors.New("cannot read the managed database")
	}
	return out == "0", err
}

// Free reports site.ErrNameTaken when the server already has a database or a
// login with one of these names, whoever made it.
func Free(ctx context.Context, c site.DatabaseChoice) error {
	c, err := c.Complete()
	if err != nil {
		return err
	}
	out, err := admin(ctx, fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM information_schema.SCHEMATA WHERE SCHEMA_NAME='%s'),
 EXISTS(SELECT 1 FROM mysql.user WHERE User='%s'),EXISTS(SELECT 1 FROM mysql.user WHERE User='%s');`, c.Name, c.Owner, c.App))
	if err != nil {
		return err
	}
	taken := strings.Split(out, "\t")
	if len(taken) != 3 {
		return errors.New("unexpected answer about database names")
	}
	return c.Taken(taken[0] != "0", taken[1] != "0", taken[2] != "0")
}

func valid(d site.Database) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if !d.MySQL() {
		return errors.New("expected a MySQL database")
	}
	return nil
}
