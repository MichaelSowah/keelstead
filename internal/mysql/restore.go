// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"compress/gzip"
	"context"
	"errors"
	"os"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/site"
)

// CheckRestore reads a copy to its end. A replacement must not reuse logins or
// write into an existing database.
func CheckRestore(ctx context.Context, d site.Database, path string) error {
	if valid(d) != nil || d.State != "complete" {
		return errors.New("invalid database assignment")
	}
	m, err := look(ctx, d)
	if err != nil {
		return err
	}
	if m.schema || m.foreign || len(m.logins) > 0 {
		return errors.New("database or role conflict on recovery host")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return timed(ctx, "dump validation", database.DataLimit, func(ctx context.Context) error { return readBack(ctx, f) })
}

// Restore fills a new database. A copy can come from somewhere else, so an
// unprivileged account of the server reads it, and only the owner's login runs
// it. MySQL cannot undo half of it: after a failure the caller closes the
// database, and nobody uses it.
func Restore(ctx context.Context, d site.Database, path, app, ddl string, retired bool) error {
	if ddl == "" || app == "" {
		return errors.New("missing recovery database credentials")
	}
	if err := Provision(ctx, d, app, ddl); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = timed(ctx, "restore", database.DataLimit, func(ctx context.Context) error {
		z, err := gzip.NewReader(f)
		if err != nil {
			return errors.New("unreadable MySQL dump")
		}
		cmd := helper.Command(ctx, "/usr/sbin/runuser", append([]string{"-u", "nobody", "--", client}, options(d.Role(true), d.Physical())...)...)
		cmd.Dir = "/"
		cmd.Env = environment(ddl)
		cmd.Stdin = z
		if err = cmd.Run(); err != nil {
			return errors.New("MySQL restore failed")
		}
		return nil
	}); err != nil {
		return err
	}
	if err = Check(ctx, d, app, ddl); err != nil {
		return err
	}
	if retired {
		return Disable(ctx, d)
	}
	return nil
}
