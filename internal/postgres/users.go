// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

// An added user has a block of its own in the access file, and a comment on
// its role that names the database and the permission. Only an administrator
// can write either. The block of the database itself never changes.
//
// Added users keep a tool that was left open from using up the connections.
const userConnections = 5

// A user who changes a password can choose the number of iterations.
var scram = regexp.MustCompile(`^SCRAM-SHA-256\$([1-9][0-9]{0,9}):([A-Za-z0-9+/=]+)\$([A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+)$`)

// Verifier is what PostgreSQL stores in place of a password.
func Verifier(password string) (string, error) { return verifier(password) }

// IsVerifier reports whether somebody can log in with a password that the
// server keeps as v. The access rules accept no other kind.
func IsVerifier(v string) bool { return scram.MatchString(v) }

// Matches reports whether v stands for this password.
func Matches(v, password string) bool {
	part := scram.FindStringSubmatch(v)
	if part == nil {
		return false
	}
	n, err := strconv.Atoi(part[1])
	if err != nil || n > 1_000_000 {
		return false
	}
	salt, err := base64.StdEncoding.DecodeString(part[2])
	if err != nil {
		return false
	}
	got, err := verifierOf(password, salt, n)
	return err == nil && hmac.Equal([]byte(got), []byte(v))
}

func userRules(d site.Database, name string) string {
	return fmt.Sprintf("# Keelstead %s user\nlocal %s %s scram-sha-256\nlocal all %[3]s reject\nhost all %[3]s all reject\n", d.ID, quoted(d.Physical()), quoted(name))
}

// cutUsers takes every exact block of an added user out of the access file.
func cutUsers(data string, d site.Database) (rest string, names []string) {
	rest = "\n" + data
	head := "\n# Keelstead " + d.ID + " user\nlocal " + quoted(d.Physical()) + ` "`
	for at := 0; ; {
		i := strings.Index(rest[at:], head)
		if i < 0 {
			return rest[1:], names
		}
		at += i
		name, _, _ := strings.Cut(rest[at+len(head):], `"`)
		block := "\n" + userRules(d, name)
		if site.UserName(name) != nil || slices.Contains(names, name) || !strings.HasPrefix(rest[at:], block) {
			at += len(head)
			continue
		}
		names = append(names, name)
		rest = rest[:at] + "\n" + rest[at+len(block):]
	}
}

func reloadRules(ctx context.Context) error {
	out, err := sql(ctx, "postgres", "postgres", "", "SELECT pg_reload_conf() WHERE NOT EXISTS(SELECT FROM pg_hba_file_rules WHERE error IS NOT NULL);")
	if err != nil || out != "t" {
		return errors.Join(errors.New("authentication reload failed"), err)
	}
	return nil
}

func allowUser(ctx context.Context, d site.Database, name string) error {
	old, err := os.ReadFile(hba)
	if err != nil {
		return err
	}
	if _, names := cutUsers(string(old), d); !slices.Contains(names, name) {
		next := append([]byte(userRules(d, name)), old...)
		if err = replaceHBA(old, next); err != nil {
			return err
		}
		if err = reloadRules(ctx); err != nil {
			return errors.Join(err, replaceHBA(next, old))
		}
		return nil
	}
	return reloadRules(ctx)
}

func forgetUser(ctx context.Context, d site.Database, name string) error {
	old, err := os.ReadFile(hba)
	if err != nil {
		return err
	}
	before, after, ok := strings.Cut("\n"+string(old), "\n"+userRules(d, name))
	if ok {
		if err = replaceHBA(old, []byte(strings.TrimPrefix(before+"\n"+after, "\n"))); err != nil {
			return err
		}
	}
	return reloadRules(ctx)
}

func userComment(d site.Database, role string) string { return "Keelstead " + d.ID + " " + role }

// userState is free, ours or taken. Ours has this name, this database and
// this permission.
func userState(ctx context.Context, d site.Database, u site.DatabaseUser) (string, error) {
	if err := errors.Join(d.Validate(), u.Validate()); err != nil {
		return "", err
	}
	out, err := sql(ctx, "postgres", "postgres", "", fmt.Sprintf(`SELECT CASE WHEN NOT EXISTS(SELECT FROM pg_roles WHERE rolname='%[1]s') THEN 'free'
 WHEN EXISTS(SELECT FROM pg_roles WHERE rolname='%[1]s' AND shobj_description(oid,'pg_authid')='%[2]s'
  AND NOT (rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)) THEN 'ours' ELSE 'taken' END;`, u.Name, userComment(d, u.Role)))
	if err != nil {
		return "", err
	}
	return out, nil
}

// FreeUser reports site.ErrNameTaken when the server has another login with
// this name.
func FreeUser(ctx context.Context, d site.Database, u site.DatabaseUser) error {
	state, err := userState(ctx, d, u)
	if err == nil && state != "free" && state != "ours" {
		err = site.ErrNameTaken
	}
	return err
}

// AddUser makes one more login for a database. The verifier stands for its
// password. A repeated request finishes the same user.
func AddUser(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error {
	if !scram.MatchString(verifier) {
		return errors.New("expected a password verifier")
	}
	state, err := userState(ctx, d, u)
	if err != nil {
		return err
	}
	if state != "free" && state != "ours" {
		return site.ErrNameTaken
	}
	if err = InspectManaged(ctx, d, true); err != nil {
		return err
	}
	// First the rules, so that no login exists without them.
	if err = allowUser(ctx, d, u.Name); err != nil {
		return err
	}
	name, owner := quoted(u.Name), quoted(d.Role(true))
	var q strings.Builder
	q.WriteString("BEGIN;\n")
	if state == "free" {
		fmt.Fprintf(&q, "CREATE ROLE %s NOLOGIN CONNECTION LIMIT %d;\nCOMMENT ON ROLE %[1]s IS '%[3]s';\n", name, userConnections, userComment(d, u.Role))
	}
	fmt.Fprintf(&q, "GRANT CONNECT ON DATABASE %s TO %s;\n", quoted(d.Physical()), name)
	switch u.Role {
	case site.UserRead, site.UserWrite:
		tables, sequences := "SELECT", "SELECT"
		if u.Role == site.UserWrite {
			tables, sequences = "SELECT,INSERT,UPDATE,DELETE", "USAGE,SELECT"
		}
		fmt.Fprintf(&q, `DO $$ DECLARE s name; BEGIN
 FOR s IN SELECT nspname FROM pg_namespace WHERE nspname !~ '^pg_' AND nspname<>'information_schema' LOOP
  EXECUTE format('GRANT USAGE ON SCHEMA %%I TO %[1]s', s);
  EXECUTE format('GRANT %[3]s ON ALL TABLES IN SCHEMA %%I TO %[1]s', s);
  EXECUTE format('GRANT %[4]s ON ALL SEQUENCES IN SCHEMA %%I TO %[1]s', s);
 END LOOP; END $$;
 ALTER DEFAULT PRIVILEGES FOR ROLE %[2]s GRANT USAGE ON SCHEMAS TO %[1]s;
 ALTER DEFAULT PRIVILEGES FOR ROLE %[2]s GRANT %[3]s ON TABLES TO %[1]s;
 ALTER DEFAULT PRIVILEGES FOR ROLE %[2]s GRANT %[4]s ON SEQUENCES TO %[1]s;
`, name, owner, tables, sequences)
	default:
		// These act as another role from the moment they connect. Without
		// it they have no rights, and what they make belongs to that role.
		as := owner
		if u.Role == site.UserSecond {
			as = quoted(d.Role(d.Owns))
			// It serves the site for a moment, so it has the same room.
			fmt.Fprintf(&q, "ALTER ROLE %s CONNECTION LIMIT -1;\n", name)
		}
		fmt.Fprintf(&q, "GRANT %s TO %s WITH INHERIT FALSE, SET TRUE;\nALTER ROLE %[2]s IN DATABASE %[3]s SET role=%[1]s;\n", as, name, quoted(d.Physical()))
	}
	fmt.Fprintf(&q, "ALTER ROLE %s LOGIN PASSWORD '%s';\nCOMMIT;", name, verifier)
	if _, err = sql(ctx, d.Physical(), "postgres", "", q.String()); err != nil {
		return errors.Join(errors.New("cannot add the database user"), err)
	}
	return InspectManaged(ctx, d, true)
}

// CheckUser opens the database as an added user.
func CheckUser(ctx context.Context, d site.Database, u site.DatabaseUser, password string) error {
	if err := errors.Join(d.Validate(), u.Validate()); err != nil {
		return err
	}
	want := u.Name
	switch u.Role {
	case site.UserMigration:
		want = d.Role(true)
	case site.UserSecond:
		want = d.Role(d.Owns)
	}
	for range 5 {
		out, err := sql(ctx, d.Physical(), u.Name, password, "SELECT pg_catalog.concat(session_user,' ',current_user);")
		if err == nil && out == u.Name+" "+want {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("database user verification failed")
}

// Users lists the added users of a database as the server knows them.
func Users(ctx context.Context, d site.Database) ([]site.DatabaseUser, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	prefix := userComment(d, "")
	out, err := sql(ctx, "postgres", "postgres", "", fmt.Sprintf(`SELECT rolname, substr(shobj_description(oid,'pg_authid'),%d) FROM pg_roles
 WHERE starts_with(shobj_description(oid,'pg_authid'),'%s') ORDER BY rolname COLLATE "C";`, len(prefix)+1, prefix))
	if err != nil {
		return nil, err
	}
	list := []site.DatabaseUser{}
	for line := range strings.Lines(out) {
		name, role, _ := strings.Cut(strings.TrimSpace(line), "|")
		u := site.DatabaseUser{Name: name, Role: role}
		if err = u.Validate(); err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	return list, nil
}

// Logins reads what the server keeps for every login of a database that is
// open. Anything but a verifier lets nobody in, so its value is left out.
func Logins(ctx context.Context, d site.Database) (map[string]string, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	out, err := sql(ctx, "postgres", "postgres", "", fmt.Sprintf(`SELECT rolname, rolpassword FROM pg_authid
 WHERE rolcanlogin AND starts_with(shobj_description(oid,'pg_authid'),'Keelstead %s');`, d.ID))
	if err != nil {
		return nil, err
	}
	list := map[string]string{}
	for line := range strings.Lines(out) {
		name, v, _ := strings.Cut(strings.TrimSpace(line), "|")
		if list[name] = ""; IsVerifier(v) {
			list[name] = v
		}
	}
	return list, nil
}

// endSessions ends every connection that logged in with one of these names.
func endSessions(ctx context.Context, names ...string) error {
	out, err := sql(ctx, "postgres", "postgres", "", "SELECT pg_terminate_backend(pid,5000) FROM pg_stat_activity WHERE usename IN ('"+strings.Join(names, "','")+"');")
	if err != nil || strings.Contains(out, "f") {
		return errors.Join(errors.New("database connections are still open"), err)
	}
	return nil
}

// dropUser removes a login that can no longer connect. What it owns goes to
// the owner of the database. What it was allowed, or allowed others, ends.
func dropUser(ctx context.Context, d site.Database, u site.DatabaseUser) error {
	state, err := userState(ctx, d, u)
	if err != nil {
		return err
	}
	if state == "ours" {
		name := quoted(u.Name)
		if _, err = sql(ctx, d.Physical(), "postgres", "", fmt.Sprintf("BEGIN;\nREASSIGN OWNED BY %s TO %s;\nDROP OWNED BY %[1]s;\nDROP ROLE %[1]s;\nCOMMIT;", name, quoted(d.Role(true)))); err != nil {
			return errors.Join(errors.New("cannot remove the database user"), err)
		}
	} else if state != "free" {
		return errors.New("this login does not belong to this database")
	}
	return forgetUser(ctx, d, u.Name)
}

// RemoveUser ends a user's access and connections. A migration user could act
// as the owner and so change the owner's password and settings. Those are set
// again while neither of them can connect. It is safe to repeat.
func RemoveUser(ctx context.Context, d site.Database, u site.DatabaseUser, ownerPassword string) error {
	state, err := userState(ctx, d, u)
	if err != nil {
		return err
	}
	if state == "taken" {
		return errors.New("this login does not belong to this database")
	}
	owner := d.Role(true)
	names := []string{u.Name}
	query := "BEGIN;\n"
	if state == "ours" {
		query += "ALTER ROLE " + quoted(u.Name) + " NOLOGIN;\n"
	}
	if u.Role == site.UserMigration {
		names = append(names, owner)
		query += "ALTER ROLE " + quoted(owner) + " NOLOGIN;\n"
	}
	if _, err = sql(ctx, "postgres", "postgres", "", query+"COMMIT;"); err != nil {
		return errors.Join(errors.New("cannot end the user's access"), err)
	}
	if err = endSessions(ctx, names...); err != nil {
		return err
	}
	if u.Role == site.UserMigration {
		v, e := verifier(ownerPassword)
		if e != nil {
			return e
		}
		if _, err = sql(ctx, "postgres", "postgres", "", fmt.Sprintf("BEGIN;\nALTER ROLE %[1]s RESET ALL;\nALTER ROLE %[1]s IN DATABASE %[2]s RESET ALL;\nALTER ROLE %[1]s LOGIN PASSWORD '%[3]s';\nCOMMIT;", quoted(owner), quoted(d.Physical()), v)); err != nil {
			return errors.Join(errors.New("cannot set the owner's password again"), err)
		}
	}
	if err = dropUser(ctx, d, u); err != nil {
		return err
	}
	// Only this user counts here. Other changes somebody made to the database
	// must not hide that the access has ended.
	if state, err = userState(ctx, d, u); err != nil || state != "free" {
		return errors.Join(errors.New("the database user still exists"), err)
	}
	return nil
}

func setPassword(ctx context.Context, role, comment, verifier string) error {
	if !scram.MatchString(verifier) {
		return errors.New("expected a password verifier")
	}
	if _, err := sql(ctx, "postgres", "postgres", "", fmt.Sprintf(`BEGIN;
 SELECT 1/count(*) FROM pg_roles WHERE rolname='%s' AND rolcanlogin AND shobj_description(oid,'pg_authid')='%s';
 ALTER ROLE %s PASSWORD '%s';
 COMMIT;`, role, comment, quoted(role), verifier)); err != nil {
		return errors.Join(errors.New("cannot change the database password"), err)
	}
	return endSessions(ctx, role)
}

// SetUserPassword changes an added user's password. Connections that were
// opened with the old one end.
func SetUserPassword(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error {
	if err := errors.Join(d.Validate(), u.Validate()); err != nil {
		return err
	}
	return setPassword(ctx, u.Name, userComment(d, u.Role), verifier)
}

// SetOwnerPassword changes the password of the login that runs migrations.
// Its own settings go as well: whoever knew the old password could make some.
func SetOwnerPassword(ctx context.Context, d site.Database, password string) error {
	if err := ownPassword(ctx, d, true, password); err != nil {
		return err
	}
	if _, err := sql(ctx, "postgres", "postgres", "", fmt.Sprintf("BEGIN;\nALTER ROLE %[1]s RESET ALL;\nALTER ROLE %[1]s IN DATABASE %[2]s RESET ALL;\nCOMMIT;", quoted(d.Role(true)), quoted(d.Physical()))); err != nil {
		return errors.Join(errors.New("cannot reset the owner's settings"), err)
	}
	return nil
}

// SetApplicationPassword changes the application's password. The site must
// already run with its second login, because every connection of this one ends.
func SetApplicationPassword(ctx context.Context, d site.Database, password string) error {
	return ownPassword(ctx, d, false, password)
}

func ownPassword(ctx context.Context, d site.Database, migration bool, password string) error {
	if err := d.Validate(); err != nil {
		return err
	}
	v, err := verifier(password)
	if err != nil {
		return err
	}
	return setPassword(ctx, d.Role(migration), "Keelstead "+d.ID, v)
}
