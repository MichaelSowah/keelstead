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

// needsAccount finds a rule for rows (a policy) or a function that depends on
// an account by its name. pg_dump keeps such a name without --no-owner having
// any effect. Another server has other accounts, and for whom else a rule is
// can only its author say: for everybody, it could show rows that it hides now.
//
// A condition is one only when it asks who is connected and also has the name
// of an account as a text. Otherwise the text is a value like any other.
const needsAccount = `WITH rules AS (
 SELECT 'policy '||polname||' on '||n.nspname||'.'||c.relname AS name, polroles AS roles,
  concat_ws(' ', pg_get_expr(polqual,polrelid), pg_get_expr(polwithcheck,polrelid)) AS condition
 FROM pg_policy JOIN pg_class c ON c.oid=polrelid JOIN pg_namespace n ON n.oid=relnamespace
), found AS (
 SELECT name, (SELECT string_agg(rolname, ', ' ORDER BY rolname) FROM pg_roles r WHERE r.oid=ANY(roles) OR
  condition ~* '\m(current_user|session_user|current_role|user|pg_has_role|current_setting)\M' AND strpos(condition, quote_literal(rolname))>0) AS accounts
 FROM rules
 UNION ALL
 SELECT 'function '||n.nspname||'.'||proname||'('||pg_get_function_identity_arguments(p.oid)||')', substr(setting,6)
 FROM pg_proc p JOIN pg_namespace n ON n.oid=pronamespace, unnest(proconfig) setting WHERE starts_with(setting,'role=') AND setting<>'role=none'
)
SELECT name||' ('||accounts||')' FROM found WHERE accounts IS NOT NULL ORDER BY name COLLATE "C" LIMIT 1;`

func checkAccounts(ctx context.Context, d site.Database) error {
	name, err := sql(ctx, d.Physical(), "postgres", "", needsAccount)
	if err == nil && name != "" {
		err = &database.Obstacle{Code: database.NeedsAccount, Object: name}
	}
	return err
}

// Export writes a database into f through to, as packed SQL text without
// owners and rights, and reads it back. Other sessions keep working. What
// cannot go without an account of this server is a *database.Obstacle.
func Export(ctx context.Context, d site.Database, f *os.File, to io.Writer) error {
	if d.Validate() != nil || d.State != "complete" {
		return errors.New("finish database provisioning before export")
	}
	if err := checkAccounts(ctx, d); err != nil {
		return err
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
	// Somebody can have made one before the copy began.
	if err = checkAccounts(ctx, d); err != nil {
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
