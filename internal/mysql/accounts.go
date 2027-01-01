// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// The comment of a login names its database and, unless it is one of the first
// two, its permission. Only an administrator can write it.
//
// former is the permission of a migration user that was removed. The views,
// procedures and triggers that user made run with its rights, so MySQL needs
// the login for them. Nobody can log in with it.
const former = "former"

// Added users keep a tool that was left open from using up the connections.
const userConnections = 5

func comment(d site.Database, role string) string {
	return strings.TrimSpace("Keelstead " + d.ID + " " + role)
}

// rights of a permission, as MySQL lists them. An empty one is the owner.
// Nobody gets EVENT, because an event would run without any connection.
//
// A procedure has the rights of whoever made it, so only the application and
// those who run migrations may call one.
func rights(role string) string {
	list := []string{"SELECT", "SHOW VIEW"}
	switch role {
	case site.UserWrite:
		list = append(list, "INSERT", "UPDATE", "DELETE")
	case site.UserSecond:
		list = []string{"SELECT", "INSERT", "UPDATE", "DELETE", "EXECUTE"}
	case "", site.UserMigration, former:
		list = []string{"SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "REFERENCES", "INDEX", "ALTER", "CREATE TEMPORARY TABLES",
			"LOCK TABLES", "EXECUTE", "CREATE VIEW", "SHOW VIEW", "CREATE ROUTINE", "ALTER ROUTINE", "TRIGGER"}
	}
	slices.Sort(list)
	return strings.Join(list, ", ")
}

// appRights are those of the login that the site itself has. The login of a
// finished image has all rights of the owner, because Ghost makes views too. With
// Tables it can change the tables of its own database, but make nothing that later
// runs with the rights of somebody else.
func appRights(d site.Database) string {
	switch {
	case d.Owns:
		return rights("")
	case !d.Tables:
		return rights(site.UserSecond)
	}
	list := []string{"SELECT", "INSERT", "UPDATE", "DELETE", "EXECUTE", "CREATE", "DROP", "INDEX", "ALTER", "REFERENCES", "CREATE TEMPORARY TABLES", "LOCK TABLES"}
	slices.Sort(list)
	return strings.Join(list, ", ")
}

type login struct {
	// role is a permission, or empty for the first two.
	role, verifier, rights string
	locked                 bool
}

// managed is what the server has of one database.
type managed struct {
	schema bool
	logins map[string]login
	// foreign says that somebody else has rights here, or that one of these
	// logins has rights that Keelstead does not give.
	foreign bool
}

func look(ctx context.Context, d site.Database) (m managed, err error) {
	if err = valid(d); err != nil {
		return m, err
	}
	mark := comment(d, "")
	out, err := admin(ctx, fmt.Sprintf(`SET SESSION group_concat_max_len=65536;
SELECT 'schema' FROM information_schema.SCHEMATA WHERE SCHEMA_NAME='%[1]s';
WITH known AS (SELECT u.*, COALESCE(JSON_UNQUOTE(JSON_EXTRACT(User_attributes,'$.metadata.comment')),'') AS comment FROM mysql.user u)
 SELECT 'login',User,Host,HEX(comment),account_locked,plugin,HEX(authentication_string) FROM known
 WHERE User IN ('%[2]s','%[3]s') OR LEFT(comment,%[4]d)='%[5]s';
WITH ours AS (SELECT User,Host,CONCAT("'",User,"'@'",Host,"'") AS grantee FROM mysql.user
 WHERE User IN ('%[2]s','%[3]s') OR LEFT(JSON_UNQUOTE(JSON_EXTRACT(User_attributes,'$.metadata.comment')),%[4]d)='%[5]s')
 SELECT 'grant',GRANTEE,TABLE_SCHEMA,GROUP_CONCAT(PRIVILEGE_TYPE ORDER BY PRIVILEGE_TYPE SEPARATOR ', '),MAX(IS_GRANTABLE)
 FROM information_schema.SCHEMA_PRIVILEGES WHERE '%[1]s' LIKE TABLE_SCHEMA OR GRANTEE IN (SELECT grantee FROM ours) GROUP BY GRANTEE,TABLE_SCHEMA;
WITH ours AS (SELECT User,Host,CONCAT("'",User,"'@'",Host,"'") AS grantee FROM mysql.user
 WHERE User IN ('%[2]s','%[3]s') OR LEFT(JSON_UNQUOTE(JSON_EXTRACT(User_attributes,'$.metadata.comment')),%[4]d)='%[5]s')
 SELECT 'foreign' FROM (
 SELECT 1 FROM mysql.tables_priv WHERE Db='%[1]s' OR User IN (SELECT User FROM ours) UNION ALL
 SELECT 1 FROM mysql.columns_priv WHERE Db='%[1]s' OR User IN (SELECT User FROM ours) UNION ALL
 SELECT 1 FROM mysql.procs_priv WHERE Db='%[1]s' OR User IN (SELECT User FROM ours) UNION ALL
 SELECT 1 FROM mysql.role_edges WHERE FROM_USER IN (SELECT User FROM ours) OR TO_USER IN (SELECT User FROM ours) UNION ALL
 SELECT 1 FROM mysql.global_grants WHERE USER IN (SELECT User FROM ours) UNION ALL
 SELECT 1 FROM mysql.proxies_priv WHERE User IN (SELECT User FROM ours) OR Proxied_user IN (SELECT User FROM ours) UNION ALL
 SELECT 1 FROM information_schema.USER_PRIVILEGES WHERE PRIVILEGE_TYPE<>'USAGE' AND GRANTEE IN (SELECT grantee FROM ours)) x LIMIT 1;`,
		d.Physical(), d.Role(false), d.Role(true), len(mark), mark))
	if err != nil {
		return m, err
	}
	m.logins = map[string]login{}
	grants := map[string][]string{}
	for line := range strings.Lines(out) {
		switch f := strings.Split(strings.TrimRight(line, "\n"), "\t"); {
		case f[0] == "schema":
			m.schema = true
		case f[0] == "login" && len(f) == 7:
			l, ok := loginOf(d, f)
			m.foreign = m.foreign || !ok
			if ok {
				m.logins[f[1]] = l
			}
		case f[0] == "grant" && len(f) == 5:
			grants[f[1]] = append(grants[f[1]], f[2], f[3], f[4])
		default:
			m.foreign = true
		}
	}
	for name, l := range m.logins {
		if g, ok := grants[account(name)]; ok {
			delete(grants, account(name))
			if len(g) != 3 || g[0] != pattern(d.Physical()) || g[2] != "NO" {
				m.foreign = true
			}
			l.rights = g[1]
			m.logins[name] = l
		}
	}
	m.foreign = m.foreign || len(grants) > 0
	return m, nil
}

func loginOf(d site.Database, f []string) (l login, ok bool) {
	name, host, mark, locked, plugin := f[1], f[2], f[3], f[4], f[5]
	l = login{locked: locked == "Y"}
	if f[6] != "" {
		l.verifier = "0x" + f[6]
	}
	if host != "localhost" || plugin != "caching_sha2_password" {
		return l, false
	}
	own := name == d.Role(false) || name == d.Role(true)
	for _, role := range []string{"", site.UserRead, site.UserWrite, site.UserMigration, site.UserSecond, former} {
		if mark == strings.ToUpper(fmt.Sprintf("%x", comment(d, role))) {
			l.role = role
			return l, own == (role == "") && site.LoginName(name)
		}
	}
	return l, false
}

func (m managed) both(d site.Database) bool {
	_, app := m.logins[d.Role(false)]
	_, owner := m.logins[d.Role(true)]
	return app && owner
}

// check compares what the server has with what Keelstead made. Without ready,
// a creation that stopped anywhere passes too.
func (m managed) check(d site.Database, ready bool) error {
	fail := errors.New("cannot verify managed database ownership and grants")
	// A database without its logins belongs to somebody else.
	if m.foreign || m.schema && !m.both(d) || ready && !m.schema {
		return fail
	}
	for name, l := range m.logins {
		want := rights(l.role)
		if name == d.Role(false) || l.role == site.UserSecond {
			want = appRights(d)
		}
		if l.rights != "" && l.rights != want || l.role == former && !l.locked ||
			ready && l.role == "" && (l.locked || l.rights == "") || !m.schema && l.role != "" && l.role != former {
			return fail
		}
	}
	return nil
}

// InspectManaged accepts a database exactly as Keelstead made it. Without
// ready it also accepts one that does not exist or was never finished.
func InspectManaged(ctx context.Context, d site.Database, ready bool) error {
	m, err := look(ctx, d)
	if err != nil {
		return err
	}
	return m.check(d, ready)
}

// Provision accepts only a new reservation or an exact prefix of an earlier
// attempt. A name collision alone never allows a password reset.
func Provision(ctx context.Context, d site.Database, appPassword, ddlPassword string) error {
	m, err := look(ctx, d)
	if err == nil {
		err = m.check(d, false)
	}
	if err != nil {
		return err
	}
	app, err := Verifier(appPassword)
	if err != nil {
		return err
	}
	ddl, err := Verifier(ddlPassword)
	if err != nil {
		return err
	}
	// The logins come first. They say whose database it is.
	var q strings.Builder
	for _, l := range []struct{ name, verifier string }{{d.Role(false), app}, {d.Role(true), ddl}} {
		if _, ok := m.logins[l.name]; !ok {
			fmt.Fprintf(&q, "CREATE USER %s IDENTIFIED WITH caching_sha2_password AS %s ACCOUNT LOCK COMMENT '%s';\n", account(l.name), l.verifier, comment(d, ""))
		}
	}
	if !m.schema {
		fmt.Fprintf(&q, "CREATE DATABASE %s CHARACTER SET utf8mb4;\n", quoted(d.Physical()))
	}
	on := " ON `" + pattern(d.Physical()) + "`.* TO "
	fmt.Fprintf(&q, "GRANT %s%s%s;\nGRANT %s%s%s;\n", appRights(d), on, account(d.Role(false)), rights(""), on, account(d.Role(true)))
	fmt.Fprintf(&q, "ALTER USER %s IDENTIFIED WITH caching_sha2_password AS %s, %s IDENTIFIED WITH caching_sha2_password AS %s ACCOUNT UNLOCK;", account(d.Role(false)), app, account(d.Role(true)), ddl)
	if _, err = admin(ctx, q.String()); err != nil {
		return errors.Join(errors.New("cannot create the site database"), err)
	}
	if err = InspectManaged(ctx, d, true); err != nil {
		return err
	}
	return Check(ctx, d, appPassword, ddlPassword)
}

// Check opens the database with both logins.
func Check(ctx context.Context, d site.Database, appPassword, ddlPassword string) error {
	if err := valid(d); err != nil {
		return err
	}
	for migration, pw := range map[bool]string{false: appPassword, true: ddlPassword} {
		if err := opens(ctx, d, d.Role(migration), pw); err != nil {
			return errors.Join(errors.New("database role access check failed"), err)
		}
	}
	return nil
}

func opens(ctx context.Context, d site.Database, name, password string) error {
	out, err := sql(ctx, name, password, d.Physical(), "SELECT CURRENT_USER(),DATABASE();")
	if err == nil && out != name+"@localhost\t"+d.Physical() {
		err = errors.New("unexpected login or database")
	}
	return err
}

func roleOf(m managed, name string) (string, bool) {
	l, ok := m.logins[name]
	return l.role, ok && l.role != ""
}

// userState is free, ours, former or taken. Ours has this name, this database
// and this permission.
func userState(ctx context.Context, d site.Database, u site.DatabaseUser) (string, error) {
	if err := errors.Join(valid(d), u.Validate()); err != nil {
		return "", err
	}
	m, err := look(ctx, d)
	if err != nil {
		return "", err
	}
	if role, ok := roleOf(m, u.Name); ok && role == u.Role {
		return "ours", nil
	} else if ok && role == former && u.Role == site.UserMigration {
		return former, nil
	}
	out, err := admin(ctx, "SELECT COUNT(*) FROM mysql.user WHERE User='"+u.Name+"';")
	if err != nil {
		return "", err
	}
	if out == "0" {
		return "free", nil
	}
	return "taken", nil
}

// FreeUser reports site.ErrNameTaken when the server has another login with
// this name.
func FreeUser(ctx context.Context, d site.Database, u site.DatabaseUser) error {
	state, err := userState(ctx, d, u)
	if err == nil && state == "taken" {
		err = site.ErrNameTaken
	}
	return err
}

// AddUser makes one more login for a database. The verifier stands for its
// password. A repeated request finishes the same user.
func AddUser(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error {
	if !IsVerifier(verifier) {
		return errors.New("expected a password verifier")
	}
	state, err := userState(ctx, d, u)
	if err != nil {
		return err
	}
	if state == "taken" {
		return site.ErrNameTaken
	}
	if err = InspectManaged(ctx, d, true); err != nil {
		return err
	}
	limit, allowed := userConnections, rights(u.Role)
	if u.Role == site.UserSecond {
		allowed = appRights(d)
		// It serves the site for a moment, so it has the same room.
		limit = 0
	}
	var q strings.Builder
	if state == "free" {
		fmt.Fprintf(&q, "CREATE USER %s IDENTIFIED WITH caching_sha2_password AS %s ACCOUNT LOCK COMMENT '%s';\n", account(u.Name), verifier, comment(d, u.Role))
	}
	fmt.Fprintf(&q, "GRANT %s ON `%s`.* TO %s;\n", allowed, pattern(d.Physical()), account(u.Name))
	fmt.Fprintf(&q, "ALTER USER %s IDENTIFIED WITH caching_sha2_password AS %s WITH MAX_USER_CONNECTIONS %d ACCOUNT UNLOCK COMMENT '%s';", account(u.Name), verifier, limit, comment(d, u.Role))
	if _, err = admin(ctx, q.String()); err != nil {
		return errors.Join(errors.New("cannot add the database user"), err)
	}
	return InspectManaged(ctx, d, true)
}

// CheckUser opens the database as an added user.
func CheckUser(ctx context.Context, d site.Database, u site.DatabaseUser, password string) error {
	err := errors.Join(valid(d), u.Validate())
	if err == nil {
		err = opens(ctx, d, u.Name, password)
	}
	return err
}

// Users lists the added users of a database as the server knows them.
func Users(ctx context.Context, d site.Database) ([]site.DatabaseUser, error) {
	m, err := look(ctx, d)
	if err != nil {
		return nil, err
	}
	list := []site.DatabaseUser{}
	for name, l := range m.logins {
		if l.role != "" && l.role != former {
			list = append(list, site.DatabaseUser{Name: name, Role: l.role})
		}
	}
	slices.SortFunc(list, func(a, b site.DatabaseUser) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}

// Logins reads what the server keeps for every login of a database that is
// open. Anything but a verifier is left out.
func Logins(ctx context.Context, d site.Database) (map[string]string, error) {
	m, err := look(ctx, d)
	if err != nil {
		return nil, err
	}
	list := map[string]string{}
	for name, l := range m.logins {
		if !l.locked {
			if list[name] = ""; IsVerifier(l.verifier) {
				list[name] = l.verifier
			}
		}
	}
	return list, nil
}

// RemoveUser ends a user's access and connections. It is safe to repeat. The
// owner's password stays, because no user can change it.
func RemoveUser(ctx context.Context, d site.Database, u site.DatabaseUser, _ string) error {
	state, err := userState(ctx, d, u)
	if err != nil {
		return err
	}
	if state == "taken" {
		return errors.New("this login does not belong to this database")
	}
	if state == "ours" {
		role := u.Role
		if role == site.UserMigration {
			role = former
		}
		// One statement, so that opening the database cannot undo half of it.
		if err = lock(ctx, d, role, u.Name); err != nil {
			return err
		}
	}
	if err = endSessions(ctx, u.Name); err != nil || state == "free" {
		return err
	}
	return dropUnused(ctx, u.Name)
}

// lock also takes the password away.
func lock(ctx context.Context, d site.Database, role, name string) error {
	random, err := Verifier(rand32())
	if err == nil {
		_, err = admin(ctx, fmt.Sprintf("ALTER USER %s IDENTIFIED WITH caching_sha2_password AS %s ACCOUNT LOCK COMMENT '%s';", account(name), random, comment(d, role)))
	}
	if err != nil {
		return errors.Join(errors.New("cannot end the user's access"), err)
	}
	return nil
}

// dropUnused removes a login that nobody can use, unless something it made
// still needs it.
func dropUnused(ctx context.Context, name string) error {
	out, err := admin(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM (SELECT DEFINER FROM information_schema.VIEWS UNION ALL SELECT DEFINER FROM information_schema.ROUTINES
 UNION ALL SELECT DEFINER FROM information_schema.TRIGGERS UNION ALL SELECT DEFINER FROM information_schema.EVENTS) x WHERE DEFINER='%s@localhost';`, name))
	if err == nil && out == "0" {
		_, err = admin(ctx, "DROP USER "+account(name)+";")
	}
	if err != nil {
		return errors.Join(errors.New("cannot remove the database user"), err)
	}
	return nil
}

func setPassword(ctx context.Context, d site.Database, name, role, verifier string) error {
	if !IsVerifier(verifier) {
		return errors.New("expected a password verifier")
	}
	m, err := look(ctx, d)
	if err != nil {
		return err
	}
	if l, ok := m.logins[name]; !ok || l.role != role || l.locked {
		return errors.New("this login does not belong to this database")
	}
	if _, err = admin(ctx, "ALTER USER "+account(name)+" IDENTIFIED WITH caching_sha2_password AS "+verifier+";"); err != nil {
		return errors.Join(errors.New("cannot change the database password"), err)
	}
	return endSessions(ctx, name)
}

// SetUserPassword changes an added user's password. Connections that were
// opened with the old one end.
func SetUserPassword(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error {
	if err := u.Validate(); err != nil {
		return err
	}
	return setPassword(ctx, d, u.Name, u.Role, verifier)
}

// SetOwnerPassword changes the password of the login that runs migrations.
func SetOwnerPassword(ctx context.Context, d site.Database, password string) error {
	return ownPassword(ctx, d, true, password)
}

// SetApplicationPassword changes the application's password. The site must
// already run with its second login, because every connection of this one ends.
func SetApplicationPassword(ctx context.Context, d site.Database, password string) error {
	return ownPassword(ctx, d, false, password)
}

func ownPassword(ctx context.Context, d site.Database, migration bool, password string) error {
	v, err := Verifier(password)
	if err != nil {
		return err
	}
	return setPassword(ctx, d, d.Role(migration), "", v)
}
