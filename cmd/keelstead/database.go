// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
)

func databaseCommand(args []string, out, errs io.Writer, m host.SiteManager) int {
	if len(args) == 1 && args[0] == "list" {
		sites, err := m.List()
		if err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, "SITE\tNAME\tDATABASE\tOWNER\tENGINE\tSTATE")
		for _, s := range sites {
			for _, d := range s.Databases() {
				engine := site.PostgreSQL
				if d.MySQL() {
					engine = site.MySQL
				}
				fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\t%s\n", s.Domain, d.Name, d.Physical(), d.Role(true), engine, d.State)
			}
		}
		return 0
	}
	usageError := func() int {
		fmt.Fprintln(errs, usage)
		return 2
	}
	if len(args) >= 2 && args[0] == "install" {
		dry := len(args) == 3 && args[2] == "--dry-run"
		if args[1] != site.MySQL || len(args) > 2 && !dry {
			return usageError()
		}
		if err := host.InstallMySQL(dry, out, func() error { return confirmInstall(inventoryTTY) }); err != nil {
			return operationError(errs, err)
		}
		if dry {
			fmt.Fprintln(out, "Dry run complete. No changes made.")
		}
		return 0
	}
	if len(args) < 3 || site.DatabaseName(args[2]) != nil {
		return usageError()
	}
	if args[0] == "users" || args[0] == "app-password" || strings.HasPrefix(args[0], "user-") {
		return databaseUserCommand(args, out, errs, m)
	}
	if args[0] == "remove" && len(args) == 3 {
		return removeDatabaseCommand(args[1], args[2], out, errs, m, inventoryTTY)
	}
	var d site.Database
	var err error
	switch args[0] {
	case "create":
		c := site.DatabaseChoice{Name: args[2]}
		flags := flag.NewFlagSet("create", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		flags.StringVar(&c.Owner, "owner", "", "login that owns the tables")
		flags.StringVar(&c.Engine, "engine", site.PostgreSQL, "database server")
		if flags.Parse(args[3:]) != nil || flags.NArg() != 0 {
			return usageError()
		}
		d, err = m.CreateDatabase(context.Background(), args[1], c)
	case "status":
		if len(args) != 3 {
			return usageError()
		}
		d, err = m.Database(context.Background(), args[1], args[2])
	default:
		return usageError()
	}
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "Database %s (%s) ready. Application login %s and owner %s verified.\n", d.Name, d.Physical(), d.Role(false), d.Role(true))
	return 0
}

func confirmInstall(open func() (io.ReadWriteCloser, error)) error {
	tty, err := open()
	if err != nil {
		return errors.New("installing MySQL requires an interactive terminal")
	}
	defer tty.Close()
	fmt.Fprint(tty, "Install MySQL? [y/N] ")
	answer, err := bufio.NewReader(tty).ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))
	if err != nil || answer != "y" && answer != "yes" {
		return errors.New("installation cancelled; nothing was changed")
	}
	return nil
}

// A password is printed once. Keelstead keeps only what the database server
// needs to check it.
func databaseUserCommand(args []string, out, errs io.Writer, m host.SiteManager) int {
	ctx := context.Background()
	domain, database := args[1], args[2]
	if args[0] == "users" && len(args) == 3 {
		users, err := m.DatabaseLogins(ctx, domain, database)
		if err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintln(out, "USER\tPERMISSION\tSTATE")
		for _, u := range users {
			fmt.Fprintf(out, "%s\t%s\t%s\n", u.Name, u.Permission, u.Status)
		}
		return 0
	}
	if args[0] == "app-password" && len(args) == 3 {
		if err := m.ChangeApplicationPassword(ctx, domain, database); err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintf(out, "The application has a new password for database %s. The site restarted with it.\n", database)
		return 0
	}
	if len(args) < 4 || !site.LoginName(args[3]) {
		fmt.Fprintln(errs, usage)
		return 2
	}
	name, password := args[3], ""
	var err error
	switch {
	case args[0] == "user-add" && len(args) == 5 && strings.HasPrefix(args[4], "--permission="):
		password, err = m.AddDatabaseUser(ctx, domain, database, site.DatabaseUser{Name: name, Role: strings.TrimPrefix(args[4], "--permission=")})
	case args[0] == "user-password" && len(args) == 4:
		password, err = m.ChangeDatabasePassword(ctx, domain, database, name)
	case args[0] == "user-remove" && len(args) == 4:
		err = m.RemoveDatabaseUser(ctx, domain, database, name)
	default:
		fmt.Fprintln(errs, usage)
		return 2
	}
	if err != nil {
		return operationError(errs, err)
	}
	if password == "" {
		fmt.Fprintf(out, "Database user %s removed. Its connections ended.\n", name)
		return 0
	}
	fmt.Fprintf(out, "User: %s\nPassword: %s\nThis password is shown only now.\n", name, password)
	return 0
}
