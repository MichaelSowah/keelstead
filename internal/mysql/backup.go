// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	firstLine = "-- MySQL dump "
	lastLine  = "-- Dump completed"
)

// waitForLock is how long a copy waits for a table that is being changed.
// MySQL itself would wait for a year. Tests shorten it.
var waitForLock = 30 * time.Second

var (
	errTableChange = errors.New("a table change in this database did not finish in time; try again when it is done")
	brokenView     = regexp.MustCompile("View '([A-Za-z0-9_.]+)' references invalid")
)

// portable leaves out who made a view, trigger or procedure, so that the owner
// of a copy makes it, and the name of the original. It looks only at the lines
// that mysqldump writes around them. The text of a procedure stays as it is.
var portable = []struct {
	line *regexp.Regexp
	with string
}{
	{regexp.MustCompile("^/\\*!50013 DEFINER=`[^`]*`@`[^`]*` "), "/*!50013 "},
	{regexp.MustCompile("^(/\\*!50003 CREATE\\*/) /\\*!50017 DEFINER=[`\"][^`\"]*[`\"]@[`\"][^`\"]*[`\"]\\*/ "), "$1 "},
	{regexp.MustCompile("^CREATE DEFINER=[`\"][^`\"]*[`\"]@[`\"][^`\"]*[`\"] (PROCEDURE|FUNCTION) "), "CREATE $1 "},
	{regexp.MustCompile("^ALTER DATABASE `[^`]*` "), "ALTER DATABASE "},
}

// A statement of mysqldump that names somebody is on the line after this one,
// so no line inside a procedure is taken for it.
var before = regexp.MustCompile(`^(DELIMITER ;;|/\*!50001 CREATE ALGORITHM=.*)$|^(/\*!|ALTER DATABASE )`)

// rewrite copies a dump line by line. Rows are on lines of their own, and one
// line can be many megabytes long, so it is never held as a whole. The defaults
// of the database, which mysqldump leaves out, follow the first line.
func rewrite(to io.Writer, from io.Reader, defaults string) error {
	in := bufio.NewReaderSize(from, 64<<10)
	start, statement := true, true
	for {
		part, err := in.ReadSlice('\n')
		if len(part) > 0 {
			whole := err == nil
			line := part
			if start && statement {
				for _, p := range portable {
					if p.line.Match(line) {
						line = p.line.ReplaceAll(line, []byte(p.with))
						break
					}
				}
			}
			if start {
				statement = whole && (before.Match(bytes.TrimRight(part, "\n")) || len(bytes.TrimSpace(part)) == 0 && statement)
			}
			start = whole
			if _, e := to.Write(line); e != nil {
				return e
			}
			if whole && defaults != "" {
				if _, e := io.WriteString(to, defaults); e != nil {
					return e
				}
				defaults = ""
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil && err != bufio.ErrBufferFull {
			return err
		}
	}
}

// Dump writes a copy into f through to. It reads one moment of the database
// and locks no table. Read it back before anybody relies on it.
func Dump(ctx context.Context, d site.Database, f *os.File, at *time.Time, to io.Writer) error {
	if valid(d) != nil || d.State != "complete" {
		return errors.New("finish database provisioning before backup")
	}
	if err := take(ctx, d, at, to, false, false); err != nil {
		return err
	}
	return checkCopy(ctx, f)
}

// take writes the dump, or only its definitions. An export leaves out the name
// of the database.
func take(ctx context.Context, d site.Database, at *time.Time, to io.Writer, exporting, definitions bool) error {
	var last uint64
	err := timed(ctx, "dump", database.DataLimit, func(ctx context.Context) error {
		// Everything saved before this moment is in the copy.
		out, err := admin(ctx, "SELECT CONNECTION_ID(),DATE_FORMAT(UTC_TIMESTAMP(6),'%Y-%m-%dT%H:%i:%s.%fZ');")
		if err != nil {
			return err
		}
		id, stamp, _ := strings.Cut(out, "\t")
		if last, err = strconv.ParseUint(id, 10, 64); err != nil {
			return err
		}
		if *at, err = time.Parse(time.RFC3339Nano, stamp); err != nil {
			return err
		}
		return export(ctx, d, to, last, exporting, definitions)
	})
	if err != nil {
		if last > 0 && ctx.Err() == nil && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, errTableChange) {
			return err
		}
		return errors.Join(err, endCopy(ctx, d, last))
	}
	return nil
}

func checkCopy(ctx context.Context, f *os.File) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := timed(ctx, "dump validation", database.DataLimit, func(ctx context.Context) error { return readBack(ctx, f) }); err != nil {
		return err
	}
	_, err := f.Seek(0, io.SeekStart)
	return err
}

func export(parent context.Context, d site.Database, to io.Writer, last uint64, exporting, definitions bool) error {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	defaults, err := admin(ctx, "SELECT CONCAT('ALTER DATABASE CHARACTER SET ',DEFAULT_CHARACTER_SET_NAME,' COLLATE ',DEFAULT_COLLATION_NAME,';') FROM information_schema.SCHEMATA WHERE SCHEMA_NAME='"+d.Physical()+"';")
	if err != nil {
		return err
	}
	if defaults == "" {
		return errors.New("cannot read the managed database")
	}
	args := []string{"--no-defaults", "--socket=" + socket, "--user=root", "--default-character-set=utf8mb4",
		"--single-transaction", "--quick", "--skip-lock-tables", "--skip-add-locks", "--routines", "--triggers", "--no-tablespaces",
		"--set-gtid-purged=OFF", "--column-statistics=0", "--hex-blob", "--skip-dump-date"}
	if definitions {
		args = append(args, "--no-data")
	}
	cmd := helper.Command(ctx, "/usr/bin/mysqldump", append(args, d.Physical())...)
	cmd.Env = environment("")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var problem bytes.Buffer
	cmd.Stderr = &problem
	if err = cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		watch(ctx, d, last, done, cancel)
	}()
	sink := &database.Sink{To: to}
	packed := bufio.NewWriterSize(sink, 64<<10)
	z, _ := gzip.NewWriterLevel(packed, gzip.BestSpeed)
	if exporting {
		err = rewriteExport(ctx, z, out, defaults+"\n")
	} else {
		err = rewrite(z, out, defaults+"\n")
	}
	if err = errors.Join(err, z.Close(), packed.Flush()); err != nil {
		cancel(err)
	}
	failed := cmd.Wait()
	close(done)
	<-watched
	var obstacle *database.Obstacle
	switch view := brokenView.FindStringSubmatch(problem.String()); {
	case errors.As(err, &obstacle):
		return obstacle
	case sink.Err != nil:
		return sink.Err
	case errors.Is(context.Cause(ctx), errTableChange):
		return errTableChange
	case view != nil:
		return fmt.Errorf("the view %s no longer works, so MySQL cannot copy this database; repair or drop it", view[1])
	case failed != nil:
		return errors.New("MySQL export failed")
	}
	return err
}

// copying are the sessions of a backup of this database that began after last.
const copying = "FROM information_schema.PROCESSLIST WHERE USER='root' AND DB='%s' AND ID>%d"

// watch stops a copy that waits too long for a table. While it waits, everybody
// who comes later waits behind it.
func watch(ctx context.Context, d site.Database, last uint64, done <-chan struct{}, stop context.CancelCauseFunc) {
	var since time.Time
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-time.After(min(time.Second, waitForLock/4)):
		}
		out, err := admin(ctx, fmt.Sprintf("SELECT COUNT(*) "+copying+" AND STATE LIKE 'Waiting for%%lock%%';", d.Physical(), last))
		switch {
		case err != nil:
		case out == "0":
			since = time.Time{}
		case since.IsZero():
			since = time.Now()
		case time.Since(since) >= waitForLock:
			stop(errTableChange)
			return
		}
	}
}

// endCopy ends what a stopped copy left in the server. There it can still wait
// for a table.
func endCopy(parent context.Context, d site.Database, last uint64) error {
	if last == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 4*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		out, err := admin(ctx, fmt.Sprintf("SELECT ID "+copying+";", d.Physical(), last))
		if err != nil {
			break
		}
		if out == "" {
			return nil
		}
		for id := range strings.FieldsSeq(out) {
			admin(ctx, "KILL "+id+";")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return database.ErrDumpCleanup
}

// readBack reads a whole copy. The last line is there only when mysqldump got
// to the end.
func readBack(ctx context.Context, f io.Reader) error {
	first, last, err := database.ReadText(ctx, f)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(first, firstLine) || !strings.HasSuffix(strings.TrimRight(last, "\n"), "\n"+lastLine) {
		return database.ErrUnreadable
	}
	return nil
}
