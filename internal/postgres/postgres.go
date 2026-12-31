// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package postgres manages the databases and logins that Keelstead created.
package postgres

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/site"
)

// A backup records the exact version, such as 16.10.
var version = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)

const hba = "/etc/postgresql/16/main/pg_hba.conf"

// administrator are the options of every session with superuser rights. The
// owner of a database can add functions to it and change its settings. These
// win over them, so such a session runs only what PostgreSQL itself contains.
const administrator = "PGOPTIONS=-c search_path=pg_catalog -c role=none -c default_transaction_read_only=off -c statement_timeout=0"

func sql(ctx context.Context, db, user, password, query string) (string, error) {
	var result string
	err := timed(ctx, "administrative query", database.AdminLimit, func(ctx context.Context) error {
		var e error
		result, e = executeSQL(ctx, db, user, password, query)
		return e
	})
	return result, err
}

func executeSQL(ctx context.Context, db, user, password, query string) (string, error) {
	out, _, err := executeWarned(ctx, db, user, password, query)
	return out, err
}

// executeWarned also returns the warnings of the server.
func executeWarned(ctx context.Context, db, user, password, query string) (out, warnings string, err error) {
	args := []string{"-XqAtw", "-v", "ON_ERROR_STOP=1", "-h", site.Socket, "-p", "5432", "-d", db, "-U", user}
	cmd := helper.Command(ctx, "/usr/bin/psql", args...)
	if user == "postgres" {
		cmd = helper.Command(ctx, "/usr/sbin/runuser", append([]string{"-u", "postgres", "--", "/usr/bin/psql"}, args...)...)
	} else if password == "" {
		return "", "", errors.New("database password required")
	}
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "PGCONNECT_TIMEOUT=4", "PGPASSWORD=" + password}
	if user == "postgres" {
		cmd.Env = append(cmd.Env, administrator)
	}
	cmd.Stdin = strings.NewReader(query)
	var said strings.Builder
	cmd.Stderr = &said
	data, err := cmd.Output()
	if err != nil {
		return "", "", errors.New("PostgreSQL operation failed")
	}
	return strings.TrimSpace(string(data)), said.String(), nil
}

// Send only a SCRAM verifier in the administration statement.
func verifier(password string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	return verifierOf(password, salt, 4096)
}

func verifierOf(password string, salt []byte, iterations int) (string, error) {
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, 32)
	if err != nil {
		return "", err
	}
	mac := func(label string) []byte { m := hmac.New(sha256.New, key); m.Write([]byte(label)); return m.Sum(nil) }
	stored := sha256.Sum256(mac("Client Key"))
	encode := base64.StdEncoding.EncodeToString
	return "SCRAM-SHA-256$" + strconv.Itoa(iterations) + ":" + encode(salt) + "$" + encode(stored[:]) + ":" + encode(mac("Server Key")), nil
}

func rules(d site.Database) string {
	name, app, ddl := d.Physical(), d.Role(false), d.Role(true)
	// Existing blocks are found by their exact bytes, so they stay unquoted.
	if d.Real != "" {
		name, app, ddl = quoted(name), quoted(app), quoted(ddl)
	}
	users := app + "," + ddl
	return fmt.Sprintf("# Keelstead %s\nlocal %s %s scram-sha-256\nlocal all %s reject\nhost all %s all reject\n", d.ID, name, users, users, users)
}

func replaceHBA(before, after []byte) error {
	info, err := os.Lstat(hba)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("expected regular PostgreSQL authentication file")
	}
	st := info.Sys().(*syscall.Stat_t)
	f, err := os.CreateTemp(filepath.Dir(hba), ".keelstead-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(after); err != nil {
		return err
	}
	if err = f.Chown(int(st.Uid), int(st.Gid)); err != nil {
		return err
	}
	if err = f.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	// Provisioning may now run concurrently with CLI work on another
	// site. Serialize compare-and-rename only, never a PostgreSQL call.
	dir, err := os.Open(filepath.Dir(hba))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("authentication file busy")
	}
	data, err := os.ReadFile(hba)
	if err != nil || !bytes.Equal(before, data) {
		return errors.New("PostgreSQL authentication settings changed")
	}
	return os.Rename(f.Name(), hba)
}

func allowSocket(ctx context.Context, d site.Database) error {
	current, err := sql(ctx, "postgres", "postgres", "", "SHOW hba_file;")
	if err != nil {
		return err
	}
	if current != hba {
		return errors.New("expected Ubuntu PostgreSQL 16 main cluster")
	}
	old, err := os.ReadFile(hba)
	if err != nil {
		return err
	}
	rule := rules(d)
	next := old
	if !bytes.Contains(old, []byte(rule)) {
		if mentions(string(old), d) {
			return errors.New("conflicting managed role rules")
		}
		next = append([]byte(rule), old...)
		if err = replaceHBA(old, next); err != nil {
			return err
		}
	}
	if err = reloadRules(ctx); err != nil && !bytes.Equal(next, old) {
		return errors.Join(err, replaceHBA(next, old))
	}
	return err
}

func Provision(ctx context.Context, d site.Database, appPassword, ddlPassword string) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if err := allowSocket(ctx, d); err != nil {
		return err
	}
	name, app, ddl := d.Physical(), d.Role(false), d.Role(true)
	for _, role := range []string{app, ddl} {
		q := fmt.Sprintf(`DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM pg_roles WHERE rolname='%[1]s') THEN
 CREATE ROLE "%[1]s" NOLOGIN;
 COMMENT ON ROLE "%[1]s" IS 'Keelstead %[2]s';
 ELSIF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='%[1]s' AND shobj_description(oid,'pg_authid')='Keelstead %[2]s' AND NOT rolsuper AND NOT rolcreatedb AND NOT rolcreaterole AND NOT rolreplication AND NOT rolbypassrls) THEN
 RAISE EXCEPTION 'foreign role';
 END IF; END $$;`, role, d.ID)
		if _, err := sql(ctx, "postgres", "postgres", "", q); err != nil {
			return errors.Join(errors.New("cannot prepare database roles"), err)
		}
	}
	// CREATE DATABASE runs outside a transaction. The migration
	// role owns only this database and has no cluster-wide create privilege.
	owner, err := sql(ctx, "postgres", "postgres", "", "SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname='"+name+"';")
	if err != nil {
		return err
	}
	if owner == "" {
		if _, err = sql(ctx, "postgres", "postgres", "", "CREATE DATABASE "+quoted(name)+" OWNER "+quoted(ddl)+";"); err != nil {
			return errors.Join(errors.New("cannot create site database"), err)
		}
	} else if owner != ddl {
		return errors.New("database ownership mismatch")
	}
	appHash, err := verifier(appPassword)
	if err != nil {
		return err
	}
	ddlHash, err := verifier(ddlPassword)
	if err != nil {
		return err
	}
	q := fmt.Sprintf(`BEGIN;
 REVOKE ALL ON DATABASE %[1]s FROM PUBLIC;
 GRANT CONNECT ON DATABASE %[1]s TO %[2]s;
 REVOKE ALL ON SCHEMA public FROM PUBLIC;
 GRANT USAGE ON SCHEMA public TO %[2]s;
 ALTER DEFAULT PRIVILEGES FOR ROLE %[3]s IN SCHEMA public GRANT SELECT,INSERT,UPDATE,DELETE ON TABLES TO %[2]s;
 ALTER DEFAULT PRIVILEGES FOR ROLE %[3]s IN SCHEMA public GRANT USAGE,SELECT ON SEQUENCES TO %[2]s;
 ALTER ROLE %[2]s LOGIN PASSWORD '%[4]s';
 ALTER ROLE %[3]s LOGIN PASSWORD '%[5]s';
 COMMIT;`, quoted(name), quoted(app), quoted(ddl), appHash, ddlHash)
	if _, err = sql(ctx, name, "postgres", "", q); err != nil {
		return errors.Join(errors.New("cannot grant application access"), err)
	}
	if d.Owns {
		// It acts as the owner from the moment it connects, as an added migration
		// user does. So every table belongs to the owner, who can copy it.
		q = fmt.Sprintf("BEGIN;\nGRANT %s TO %s WITH INHERIT FALSE, SET TRUE;\nALTER ROLE %[2]s IN DATABASE %[3]s SET role=%[1]s;\nCOMMIT;", quoted(ddl), quoted(app), quoted(name))
		if _, err = sql(ctx, "postgres", "postgres", "", q); err != nil {
			return errors.Join(errors.New("cannot grant application access"), err)
		}
	}
	for i := 0; i < 5; i++ {
		if err = Check(ctx, d, appPassword, ddlPassword); err == nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("database access verification failed")
}

// Size reads the database's size in bytes as the local administrator. The
// caller bounds the time; the physical name is validated.
func Version(ctx context.Context) (string, error) {
	out, err := sql(ctx, "postgres", "postgres", "", "SELECT split_part(current_setting('server_version'),' ',1);")
	if err == nil && !version.MatchString(out) {
		err = errors.New("cannot read the PostgreSQL version")
	}
	return out, err
}

func Size(ctx context.Context, d site.Database) (int64, error) {
	if err := d.Validate(); err != nil {
		return 0, err
	}
	out, err := executeSQL(ctx, "postgres", "postgres", "", fmt.Sprintf("SELECT pg_database_size('%s');", d.Physical()))
	if err != nil {
		return 0, err
	}
	size, err := strconv.ParseInt(out, 10, 64)
	if err != nil || size < 0 {
		return 0, errors.New("invalid database size")
	}
	return size, nil
}

func Check(ctx context.Context, d site.Database, appPassword, ddlPassword string) error {
	if err := d.Validate(); err != nil {
		return err
	}
	for migration, pw := range map[bool]string{false: appPassword, true: ddlPassword} {
		expected := "f"
		if migration || d.Owns {
			expected = "t"
		}
		out, err := sql(ctx, d.Physical(), d.Role(migration), pw, "SELECT has_schema_privilege('public','CREATE');")
		if err != nil || out != expected {
			return errors.Join(errors.New("database role access check failed"), err)
		}
	}
	return nil
}

// Disable every login of a database and end its connections. Added users go
// away entirely. The database, its owner and all application data remain.
func Disable(ctx context.Context, d site.Database) error {
	users, err := Users(ctx, d)
	if err != nil {
		return err
	}
	names := []string{d.Role(false), d.Role(true)}
	for _, u := range users {
		names = append(names, u.Name)
	}
	var q strings.Builder
	q.WriteString("BEGIN;\n")
	for _, name := range names {
		q.WriteString("ALTER ROLE " + quoted(name) + " NOLOGIN;\n")
	}
	if d.Owns {
		fmt.Fprintf(&q, "REVOKE %s FROM %s;\nALTER ROLE %[2]s IN DATABASE %[3]s RESET role;\n", quoted(d.Role(true)), quoted(d.Role(false)), quoted(d.Physical()))
	}
	q.WriteString("REVOKE CONNECT ON DATABASE " + quoted(d.Physical()) + " FROM " + quoted(d.Role(false)) + ";\nCOMMIT;")
	if _, err = sql(ctx, "postgres", "postgres", "", q.String()); err == nil {
		err = endSessions(ctx, names...)
	}
	for _, u := range users {
		if err == nil {
			err = dropUser(ctx, d, u)
		}
	}
	if err != nil {
		return errors.Join(errors.New("database access retirement incomplete"), err)
	}
	// One that stopped halfway can leave rules without a login.
	raw, err := os.ReadFile(hba)
	if err != nil {
		return err
	}
	_, left := cutUsers(string(raw), d)
	for _, name := range left {
		if err = forgetUser(ctx, d, name); err != nil {
			return err
		}
	}
	return nil
}
