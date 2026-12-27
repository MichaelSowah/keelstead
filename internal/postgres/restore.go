// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/site"
)

// A replacement must not reuse roles or write into an existing database.
//
// A rule for rows that would decide differently in the copy is a
// *database.Obstacle.
func CheckRestore(ctx context.Context, d site.Database, path string, c database.Copy) error {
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
	if err = restoreDump(ctx, d, path, "", ""); err != nil {
		return err
	}
	_, err = readAccess(ctx, d, path, c)
	return err
}

// access is how a restored database gets its rules and rights.
type access struct {
	// rest lists all that is not a rule.
	rest string
	// The owner of the copy runs query, and then the administrator later, which
	// has the rights of objects that somebody makes afterwards.
	query, later string
}

func readAccess(ctx context.Context, d site.Database, path string, c database.Copy) (out access, err error) {
	a := accounts{Copy: c, here: map[string]bool{}}
	text, err := sql(ctx, "postgres", "postgres", "", "SELECT json_agg(rolname) FROM pg_roles")
	if err != nil {
		return out, err
	}
	var roles []string
	if err = json.Unmarshal([]byte(text), &roles); err != nil {
		return out, err
	}
	for _, name := range roles {
		a.here[name] = true
	}
	err = timed(ctx, "dump validation", database.DataLimit, func(ctx context.Context) error {
		read := func(args ...string) (string, error) {
			f, err := os.Open(path)
			if err != nil {
				return "", err
			}
			defer f.Close()
			out, err := reader(ctx, f, args...).Output()
			if err != nil {
				return "", errors.New("unreadable PostgreSQL 16 dump")
			}
			return string(out), nil
		}
		list, err := read("--list")
		if err != nil {
			return err
		}
		parts := splitArchive(list)
		text := func(list string) (string, error) {
			if list == "" {
				return "", nil
			}
			file, err := listFile(list)
			if err != nil {
				return "", err
			}
			defer os.Remove(file)
			return read("--use-list="+file, "--file=-")
		}
		ruleText, e1 := text(parts.rules)
		rightText, e2 := text(parts.rights)
		code, e3 := text(parts.code)
		if err = errors.Join(e1, e2, e3); err != nil {
			return err
		}
		if parts.rights != "" && !strings.Contains(rightText, "Type: ACL;") && !strings.Contains(rightText, "Type: DEFAULT ACL;") {
			return errRules
		}
		if parts.rest == "" {
			return errRules
		}
		if !c.Keep {
			if err = a.code(code); err != nil {
				return err
			}
		}
		rules, err := a.rules(ruleText, parts.own)
		if err != nil {
			return err
		}
		now, later, err := a.rights(rightText)
		if err != nil {
			return err
		}
		out = access{parts.rest, accessQuery(d, c, now, rules), laterQuery(later)}
		return nil
	})
	return
}

func literal(text string) string {
	return "'" + strings.ReplaceAll(text, "'", "''") + "'"
}

// accessQuery replaces the rights that new tables and users get by those of
// the original, and then makes the rules. The owner runs it. A right on something
// that only the administrator of PostgreSQL can change, as in an extension, is
// not given. When one cannot be taken away, there is an error or a warning.
func accessQuery(d site.Database, c database.Copy, rights, rules []string) string {
	var others []string
	for _, to := range slices.Sorted(maps.Values(c.Names)) {
		if to != "" && to != d.Role(true) {
			others = append(others, quoted(to))
		}
	}
	var q strings.Builder
	q.WriteString("BEGIN;\nSET LOCAL search_path='';\nSET LOCAL standard_conforming_strings=on;\nSET LOCAL client_min_messages=error;\n")
	if who := strings.Join(others, ", "); who != "" {
		fmt.Fprintf(&q, `DO $access$ DECLARE r record; BEGIN
 FOR r IN SELECT oid::regclass AS name, CASE relkind WHEN 'S' THEN 'SEQUENCE' ELSE 'TABLE' END AS kind FROM pg_catalog.pg_class
  WHERE relkind IN ('r','p','v','m','f','S') AND relowner=current_user::regrole LOOP
  EXECUTE format('REVOKE ALL ON %%s %%s FROM %%s', r.kind, r.name, %[1]s);
 END LOOP;
 FOR r IN SELECT nspname AS name FROM pg_catalog.pg_namespace WHERE nspowner=current_user::regrole LOOP
  EXECUTE format('REVOKE ALL ON SCHEMA %%I FROM %%s', r.name, %[1]s);
 END LOOP;
END $access$;
ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM %[2]s;
ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM %[2]s;
ALTER DEFAULT PRIVILEGES REVOKE ALL ON TABLES FROM %[2]s;
ALTER DEFAULT PRIVILEGES REVOKE ALL ON SEQUENCES FROM %[2]s;
ALTER DEFAULT PRIVILEGES REVOKE ALL ON SCHEMAS FROM %[2]s;
`, literal(who), who)
	}
	each(&q, rights, `IF q LIKE 'REVOKE%' THEN
   SET LOCAL client_min_messages=warning; EXECUTE q; SET LOCAL client_min_messages=error;
  ELSE BEGIN EXECUTE q; EXCEPTION WHEN insufficient_privilege THEN NULL; END; END IF;`)
	each(&q, rules, "EXECUTE q;")
	q.WriteString("COMMIT;")
	return q.String()
}

// laterQuery has nothing but names and words of SQL from the archive.
func laterQuery(rights []string) string {
	var q strings.Builder
	q.WriteString("BEGIN;\nSET LOCAL standard_conforming_strings=on;\n")
	each(&q, rights, "EXECUTE q;")
	q.WriteString("COMMIT;")
	return q.String()
}

// each writes a block that does something with every one of the texts. They come
// from an archive, so psql may see them only as values: it runs as root, and it
// has commands of its own.
func each(q *strings.Builder, texts []string, do string) {
	if len(texts) == 0 {
		return
	}
	var list []string
	for _, s := range texts {
		list = append(list, literal(s))
	}
	tag := "$k" + strings.ReplaceAll(uuid.NewString(), "-", "") + "$"
	fmt.Fprintf(q, "DO %[1]s DECLARE q text; BEGIN\n FOREACH q IN ARRAY ARRAY[%[2]s]::text[] LOOP\n  %[3]s\n END LOOP;\nEND %[1]s;\n", tag, strings.Join(list, ",\n"), do)
}

// listFile can be read, but not changed, by the unprivileged account that reads
// archives.
func listFile(list string) (path string, err error) {
	u, err := user.Lookup("nobody")
	if err != nil {
		return "", err
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return "", err
	}
	// A TMPDIR of the administrator can be closed to others.
	f, err := os.CreateTemp("/tmp", "keelstead-restore-")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(list)
	if err = errors.Join(err, f.Chown(-1, gid), f.Chmod(0o640), f.Close()); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func reader(ctx context.Context, f *os.File, args ...string) *exec.Cmd {
	cmd := helper.Command(ctx, "/usr/sbin/runuser", append([]string{"-u", "nobody", "--", "/usr/lib/postgresql/16/bin/pg_restore", "--format=custom", "--no-owner", "--exit-on-error"}, args...)...)
	cmd.Dir = "/"
	cmd.Stdin = f
	cmd.Env = []string{"PATH=/usr/bin:/bin", "PGCONNECT_TIMEOUT=5"}
	return cmd
}

// Parse custom dumps under an unprivileged OS account. Only the assigned
// migration role executes SQL. Never import cluster roles or source ACLs.
// With a list, only what is in it.
func restoreDump(ctx context.Context, d site.Database, path, password, list string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	args := []string{"--no-privileges"}
	operation := "restore"
	if password == "" {
		operation = "dump validation"
		args = append(args, "--file=-")
	} else {
		args = append(args, "--single-transaction", "-w", "-h", site.Socket, "-p", "5432", "-d", d.Physical(), "-U", d.Role(true))
	}
	if list != "" {
		file, err := listFile(list)
		if err != nil {
			return err
		}
		defer os.Remove(file)
		args = append(args, "--use-list="+file)
	}
	return timed(ctx, operation, database.DataLimit, func(ctx context.Context) error {
		cmd := reader(ctx, f, args...)
		cmd.Env = append(cmd.Env, "PGPASSWORD="+password)
		if err := cmd.Run(); err != nil {
			if password == "" {
				return errors.New("unreadable PostgreSQL 16 dump")
			}
			return errors.New("PostgreSQL 16 restore failed")
		}
		return nil
	})
}

// Restore fills a new database. The rules and rights come last, together,
// after the users that they can name. Nobody uses the copy before that.
func Restore(ctx context.Context, d site.Database, path, app, ddl string, c database.Copy) error {
	if ddl == "" || app == "" {
		return errors.New("missing recovery database credentials")
	}
	access, err := readAccess(ctx, d, path, c)
	if err != nil {
		return err
	}
	if err = Provision(ctx, d, app, ddl); err != nil {
		return err
	}
	if err = restoreDump(ctx, d, path, ddl, access.rest); err != nil {
		return err
	}
	if err = Check(ctx, d, app, ddl); err != nil {
		return err
	}
	if err = c.AddUsers(); err != nil {
		return err
	}
	if err = timed(ctx, "restore", database.DataLimit, func(ctx context.Context) error {
		_, warnings, err := executeWarned(ctx, d.Physical(), d.Role(true), ddl, access.query)
		if err == nil && warnings != "" {
			err = errors.New("a right could not be taken away")
		}
		if err == nil {
			_, err = executeSQL(ctx, d.Physical(), "postgres", "", access.later)
		}
		return err
	}); err != nil {
		return errors.Join(errors.New("cannot restore the access rules"), err)
	}
	if c.Retired {
		return Disable(ctx, d)
	}
	return nil
}
