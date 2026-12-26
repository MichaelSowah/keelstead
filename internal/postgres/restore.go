// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"os"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/site"
)

// A replacement must not reuse roles or write into an existing database.
func CheckRestore(ctx context.Context, d site.Database, path string) error {
	if d.Validate() != nil || d.State != "complete" {
		return errors.New("invalid database assignment")
	}
	ok, err := sql(ctx, "postgres", "postgres", "", "SELECT NOT EXISTS (SELECT 1 FROM pg_database WHERE datname='"+d.Physical()+"') AND NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname IN ('"+d.Role(false)+"','"+d.Role(true)+"'));")
	if err != nil {
		return err
	}
	if ok != "t" {
		return errors.New("database or role conflict on recovery host")
	}
	return restoreDump(ctx, d, path, "")
}

// Parse custom dumps under an unprivileged OS account. Only the assigned
// migration role executes SQL. Never import cluster roles or source ACLs.
func restoreDump(ctx context.Context, d site.Database, path, password string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	args := []string{"-u", "nobody", "--", "/usr/lib/postgresql/16/bin/pg_restore", "--format=custom", "--no-owner", "--no-privileges", "--exit-on-error"}
	operation := "restore"
	if password == "" {
		operation = "dump validation"
		args = append(args, "--file=-")
	} else {
		args = append(args, "--single-transaction", "-w", "-h", site.Socket, "-p", "5432", "-d", d.Physical(), "-U", d.Role(true))
	}
	return timed(ctx, operation, database.DataLimit, func(ctx context.Context) error {
		cmd := helper.Command(ctx, "/usr/sbin/runuser", args...)
		cmd.Dir = "/"
		cmd.Stdin = f
		cmd.Env = []string{"PATH=/usr/bin:/bin", "PGCONNECT_TIMEOUT=5", "PGPASSWORD=" + password}
		if err := cmd.Run(); err != nil {
			if password == "" {
				return errors.New("unreadable PostgreSQL 16 dump")
			}
			return errors.New("PostgreSQL 16 restore failed")
		}
		return nil
	})
}

func Restore(ctx context.Context, d site.Database, path, app, ddl string, retired bool) error {
	if ddl == "" || app == "" {
		return errors.New("missing recovery database credentials")
	}
	if err := Provision(ctx, d, app, ddl); err != nil {
		return err
	}
	if err := restoreDump(ctx, d, path, ddl); err != nil {
		return err
	}
	if err := Check(ctx, d, app, ddl); err != nil {
		return err
	}
	if retired {
		return Disable(ctx, d)
	}
	return nil
}
