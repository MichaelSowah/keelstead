// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"os"
	"os/exec"

	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/site"
)

const HBAPath = hba

// Dump uses peer authentication. The caller supplies an unlinked private
// scratch file. Read the custom archive back without executing its SQL.
func Dump(ctx context.Context, d site.Database, f *os.File) error {
	if d.Validate() != nil || d.State != "complete" {
		return errors.New("finish database provisioning before backup")
	}
	run := func(ctx context.Context, tool string, args ...string) *exec.Cmd {
		cmd := helper.Command(ctx, "/usr/sbin/runuser", append([]string{"-u", "postgres", "--", "/usr/lib/postgresql/16/bin/" + tool}, args...)...)
		cmd.Dir = "/"
		cmd.Env = []string{"PATH=/usr/bin:/bin", "PGCONNECT_TIMEOUT=5"}
		return cmd
	}
	if err := timed(ctx, "dump", dataLimit, func(ctx context.Context) error {
		dump := run(ctx, "pg_dump", "-Fc", "-w", "-h", site.Socket, "-p", "5432", "--lock-wait-timeout=30s", "-d", d.Physical())
		dump.Stdout = f
		if err := dump.Run(); err != nil {
			return errors.New("PostgreSQL 16 export failed")
		}
		return nil
	}); err != nil {
		return err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	if err := timed(ctx, "dump validation", dataLimit, func(ctx context.Context) error {
		check := run(ctx, "pg_restore", "--file=-")
		check.Stdin = f
		if err := check.Run(); err != nil {
			return errors.New("unreadable PostgreSQL 16 export")
		}
		return nil
	}); err != nil {
		return err
	}
	_, err := f.Seek(0, 0)
	return err
}
