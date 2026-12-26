// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/site"
)

const firstLines = "--\n-- PostgreSQL database dump\n--\n"

// pg_dump puts a random word between a newer pair of commands around the text.
var lastLines = regexp.MustCompile(`\n-- PostgreSQL database dump complete\n--\n\n(\\unrestrict [A-Za-z0-9]+\n\n)?$`)

// Export writes a database into f through to, as packed SQL text without
// owners and rights, and reads it back. Other sessions keep working.
func Export(ctx context.Context, d site.Database, f *os.File, to io.Writer) error {
	if d.Validate() != nil || d.State != "complete" {
		return errors.New("finish database provisioning before export")
	}
	name := "keelstead-dump-" + uuid.NewString()
	err := timed(ctx, "export", database.DataLimit, func(ctx context.Context) error {
		dump := client(ctx, "pg_dump", "--no-owner", "--no-privileges", "-w", "-h", site.Socket, "-p", "5432", "--lock-wait-timeout=30s", "-d", d.Physical())
		dump.Env = append(dump.Env, "PGAPPNAME="+name)
		sink := &database.Sink{To: to}
		out := bufio.NewWriterSize(sink, 64<<10)
		z, _ := gzip.NewWriterLevel(out, gzip.BestSpeed)
		dump.Stdout = z
		err := dump.Run()
		if e := errors.Join(z.Close(), out.Flush()); err == nil {
			err = e
		}
		if sink.Err != nil {
			return sink.Err
		}
		if err != nil {
			return fmt.Errorf("PostgreSQL 16 export failed: %w", err)
		}
		return nil
	})
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return errors.Join(err, finishCancelledDump(ctx, d, name))
	}
	if err != nil {
		return err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err = timed(ctx, "export validation", database.DataLimit, func(ctx context.Context) error { return readExport(ctx, f) }); err != nil {
		return err
	}
	_, err = f.Seek(0, io.SeekStart)
	return err
}

// readExport reads a whole export back.
func readExport(ctx context.Context, f io.Reader) error {
	first, last, err := database.ReadText(ctx, f)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(first, firstLines) || !lastLines.MatchString(last) {
		return database.ErrUnreadable
	}
	return nil
}
