// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/site"
)

const HBAPath = hba

var ErrDumpCleanup = errors.New("could not confirm interrupted PostgreSQL dump cleanup")

// A client killed while waiting for a table lock can leave the server
// waiting until lock_timeout. Identify only this dump's peer session.
func finishCancelledDump(parent context.Context, d site.Database, name string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 4*time.Second)
	defer cancel()
	result, err := sql(ctx, d.Physical(), "postgres", "", `SELECT COALESCE(bool_and(pg_terminate_backend(pid,2000)),true)
 FROM pg_stat_activity WHERE datname=current_database() AND usename='postgres'
 AND backend_type='client backend' AND application_name='`+name+`'`)
	if err != nil || result != "t" {
		return ErrDumpCleanup
	}
	return nil
}

// Dump uses peer authentication. The caller supplies an unlinked private
// scratch file. Read the custom archive back without executing its SQL.
func Dump(ctx context.Context, d site.Database, f *os.File) error {
	return DumpSnapshot(ctx, d, f, nil)
}

// Keep the exporting transaction open until pg_dump has consumed its
// snapshot. Timestamp the first snapshot-taking statement on the DB clock.
func withSnapshot(psql *exec.Cmd, stamp *time.Time, dump func(string) error) (err error) {
	in, err := psql.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := psql.StdoutPipe()
	if err != nil {
		return err
	}
	if err = psql.Start(); err != nil {
		return err
	}
	defer func() {
		in.Close()
		if e := psql.Wait(); e != nil && err == nil {
			err = errors.New("PostgreSQL snapshot session failed")
		}
	}()
	if _, err = fmt.Fprintln(in, `BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY; SELECT pg_export_snapshot(), to_char(statement_timestamp() AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"');`); err != nil {
		return err
	}
	row, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		return errors.New("could not export PostgreSQL snapshot")
	}
	id, ts, ok := strings.Cut(strings.TrimSpace(row), "|")
	if !ok || id == "" {
		return errors.New("invalid PostgreSQL snapshot")
	}
	if *stamp, err = time.Parse(time.RFC3339Nano, ts); err != nil {
		return err
	}
	return dump(id)
}

func DumpSnapshot(ctx context.Context, d site.Database, f *os.File, stamp *time.Time) error {
	return DumpSnapshotTo(ctx, d, f, stamp, f)
}

// Preserve the guard error even if pg_dump also exits on a broken pipe.
type dumpSink struct {
	dst io.Writer
	err error
}

func (d *dumpSink) Write(p []byte) (int, error) {
	n, err := d.dst.Write(p)
	d.err = err
	return n, err
}

// dst writes into f, optionally through the backup space guard.
func DumpSnapshotTo(ctx context.Context, d site.Database, f *os.File, stamp *time.Time, dst io.Writer) error {
	if d.Validate() != nil || d.State != "complete" {
		return errors.New("finish database provisioning before backup")
	}
	run := func(ctx context.Context, tool string, args ...string) *exec.Cmd {
		cmd := helper.Command(ctx, "/usr/sbin/runuser", append([]string{"-u", "postgres", "--", "/usr/lib/postgresql/16/bin/" + tool}, args...)...)
		cmd.Dir = "/"
		cmd.Env = []string{"PATH=/usr/bin:/bin", "PGCONNECT_TIMEOUT=5", administrator}
		return cmd
	}
	name := "keelstead-dump-" + uuid.NewString()
	if err := timed(ctx, "dump", dataLimit, func(ctx context.Context) error {
		export := func(id string) error {
			dump := run(ctx, "pg_dump", "-Fc", "-w", "-h", site.Socket, "-p", "5432", "--lock-wait-timeout=30s", "-d", d.Physical())
			if id != "" {
				dump.Args = append(dump.Args, "--snapshot="+id)
			}
			dump.Env = append(dump.Env, "PGAPPNAME="+name)
			sink := &dumpSink{dst: dst}
			dump.Stdout = sink
			if dst == f {
				dump.Stdout = f
			}
			err := dump.Run()
			if sink.err != nil {
				return sink.err
			}
			if err != nil {
				return fmt.Errorf("PostgreSQL 16 export failed: %w", err)
			}
			return nil
		}
		if stamp == nil {
			return export("")
		}
		psql := run(ctx, "psql", "-XqAtw", "-v", "ON_ERROR_STOP=1", "-h", site.Socket, "-p", "5432", "-d", d.Physical())
		psql.Env = append(psql.Env, "PGAPPNAME="+name)
		return withSnapshot(psql, stamp, export)
	}); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return errors.Join(err, finishCancelledDump(ctx, d, name))
		}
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
