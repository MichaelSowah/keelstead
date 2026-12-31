// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/mysql"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// errEngineMissing also tells an operator in the terminal what to do.
var errEngineMissing = errors.Join(agent.Refusal("engine_missing"), errors.New("MySQL is not installed on this server; run "+installMySQL+" first"))

// on picks the database server of a database.
func (t siteTools) on(engine string) databaseServer {
	switch {
	case t.database != nil:
		return t.database
	case engine == site.MySQL:
		return managedMySQL{}
	}
	return managedPostgres{}
}

// serverOf is for work that no test replaces.
func serverOf(d site.Database) databaseServer { return siteTools{}.on(d.Engine) }

// driverReady refuses a database that the running application could not open.
// A site without a release is checked when it gets one.
func driverReady(s site.Site, server string) error {
	if server == site.MySQL && !mysqlInstalled() {
		return errEngineMissing
	}
	extensions := engine.RecordedExtensions(s.Active.Runtime)
	if extensions == nil {
		if server == site.MySQL && s.Type == "php" && s.Revision > 0 {
			return errors.Join(agent.Refusal("mysql_driver_missing"), engine.ErrNoMySQL)
		}
		return nil
	}
	switch err := engine.HasDriver(extensions, server); {
	case errors.Is(err, engine.ErrNoMySQL):
		return errors.Join(agent.Refusal("mysql_driver_missing"), err)
	case err != nil:
		return errors.Join(agent.Refusal("pdo_pgsql_missing"), err)
	}
	return nil
}

// supplied reports whether a site gets the standard variables of its main
// database. PostgreSQL has names of its own, which older sites use. MySQL has
// no others.
func supplied(d site.Database, names bool) bool { return names || d.MySQL() }

// databaseServer is what Keelstead does on PostgreSQL and on MySQL alike.
type databaseServer interface {
	// Free reports site.ErrNameTaken when the server has one of these names.
	Free(context.Context, site.DatabaseChoice) error
	// Check opens the database with both logins.
	Check(ctx context.Context, d site.Database, app, ddl string) error
	Provision(ctx context.Context, d site.Database, app, ddl string) error
	// Empty reports that nothing was ever created in the database.
	Empty(context.Context, site.Database) (bool, error)
	Dump(ctx context.Context, d site.Database, f *os.File, at *time.Time, to io.Writer) error
	// Logins gives what the server keeps in place of each login's password.
	Logins(context.Context, site.Database) (map[string]string, error)
	// Version is the exact version of the database server.
	Version(context.Context) (string, error)

	// FreeUser reports site.ErrNameTaken when the server has another login
	// with this name.
	FreeUser(context.Context, site.Database, site.DatabaseUser) error
	AddUser(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error
	SetUserPassword(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error
	SetApplicationPassword(ctx context.Context, d site.Database, password string) error
	RemoveUser(ctx context.Context, d site.Database, u site.DatabaseUser, owner string) error
	SetOwnerPassword(ctx context.Context, d site.Database, password string) error
	// Close lets nobody in and ends every connection. Reopen undoes it.
	Close(context.Context, site.Database) (database.Access, error)
	Reopen(context.Context, site.Database, database.Access) error
	// Remove deletes the database and its logins, or what is left of them.
	Remove(context.Context, site.Database) error
	// Disable ends all access and keeps the data.
	Disable(context.Context, site.Database) error

	// Managed says that the database and its rights are as Keelstead made them.
	Managed(context.Context, site.Database) error
	Size(context.Context, site.Database) (int64, error)

	// CheckRestore refuses a copy that could not have the access rules of the
	// original, with a *database.Obstacle.
	CheckRestore(ctx context.Context, d site.Database, path string, c database.Copy) error
	Restore(ctx context.Context, d site.Database, path, app, ddl string, c database.Copy) error
	CheckMask(ctx context.Context, rules database.MaskRules, d site.Database, ddl string) error
	Mask(ctx context.Context, rules database.MaskRules, d site.Database, ddl string) error

	// The server keeps a verifier in place of a password.
	Verifier(password string) (string, error)
	IsVerifier(value string) bool
	Matches(verifier, password string) bool
}

type managedPostgres struct{}

func (managedPostgres) Free(ctx context.Context, c site.DatabaseChoice) error {
	return postgres.Free(ctx, c)
}

func (managedPostgres) Check(ctx context.Context, d site.Database, app, ddl string) error {
	return postgres.Check(ctx, d, app, ddl)
}

func (managedPostgres) Provision(ctx context.Context, d site.Database, app, ddl string) error {
	return postgres.ProvisionManaged(ctx, d, app, ddl)
}

func (managedPostgres) Logins(ctx context.Context, d site.Database) (map[string]string, error) {
	return postgres.Logins(ctx, d)
}

func (managedPostgres) Empty(ctx context.Context, d site.Database) (bool, error) {
	return postgres.Empty(ctx, d)
}

func (managedPostgres) Dump(ctx context.Context, d site.Database, f *os.File, at *time.Time, to io.Writer) error {
	return postgres.DumpSnapshotTo(ctx, d, f, at, to)
}

func (managedPostgres) Close(ctx context.Context, d site.Database) (database.Access, error) {
	return postgres.Close(ctx, d)
}

func (managedPostgres) Reopen(ctx context.Context, d site.Database, a database.Access) error {
	return postgres.Reopen(ctx, d, a)
}

func (managedPostgres) Remove(ctx context.Context, d site.Database) error {
	return postgres.Remove(ctx, d)
}

func (managedPostgres) Version(ctx context.Context) (string, error) { return postgres.Version(ctx) }

func (managedPostgres) FreeUser(ctx context.Context, d site.Database, u site.DatabaseUser) error {
	return postgres.FreeUser(ctx, d, u)
}

func (managedPostgres) AddUser(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error {
	return postgres.AddUser(ctx, d, u, verifier)
}

func (managedPostgres) SetApplicationPassword(ctx context.Context, d site.Database, password string) error {
	return postgres.SetApplicationPassword(ctx, d, password)
}

func (managedPostgres) SetUserPassword(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error {
	return postgres.SetUserPassword(ctx, d, u, verifier)
}

func (managedPostgres) RemoveUser(ctx context.Context, d site.Database, u site.DatabaseUser, owner string) error {
	return postgres.RemoveUser(ctx, d, u, owner)
}

func (managedPostgres) SetOwnerPassword(ctx context.Context, d site.Database, password string) error {
	return postgres.SetOwnerPassword(ctx, d, password)
}

func (managedPostgres) Disable(ctx context.Context, d site.Database) error {
	return postgres.Disable(ctx, d)
}

func (managedPostgres) Managed(ctx context.Context, d site.Database) error {
	return postgres.InspectManaged(ctx, d, true)
}

func (managedPostgres) Size(ctx context.Context, d site.Database) (int64, error) {
	return postgres.Size(ctx, d)
}

func (managedPostgres) CheckRestore(ctx context.Context, d site.Database, path string, c database.Copy) error {
	return postgres.CheckRestore(ctx, d, path, c)
}

func (managedPostgres) Restore(ctx context.Context, d site.Database, path, app, ddl string, c database.Copy) error {
	return postgres.Restore(ctx, d, path, app, ddl, c)
}

func (managedPostgres) CheckMask(ctx context.Context, rules database.MaskRules, d site.Database, ddl string) error {
	return postgres.CheckMask(ctx, rules, d, ddl)
}

func (managedPostgres) Mask(ctx context.Context, rules database.MaskRules, d site.Database, ddl string) error {
	return postgres.Mask(ctx, rules, d, ddl)
}

func (managedPostgres) Verifier(password string) (string, error) { return postgres.Verifier(password) }

func (managedPostgres) IsVerifier(value string) bool { return postgres.IsVerifier(value) }

func (managedPostgres) Matches(verifier, password string) bool {
	return postgres.Matches(verifier, password)
}

type managedMySQL struct{}

func (managedMySQL) Free(ctx context.Context, c site.DatabaseChoice) error {
	if !mysqlInstalled() {
		return errEngineMissing
	}
	return mysql.Free(ctx, c)
}

func (managedMySQL) Check(ctx context.Context, d site.Database, app, ddl string) error {
	return mysql.Check(ctx, d, app, ddl)
}

func (managedMySQL) Provision(ctx context.Context, d site.Database, app, ddl string) error {
	return mysql.Provision(ctx, d, app, ddl)
}

func (managedMySQL) Logins(ctx context.Context, d site.Database) (map[string]string, error) {
	return mysql.Logins(ctx, d)
}

func (managedMySQL) Empty(ctx context.Context, d site.Database) (bool, error) {
	return mysql.Empty(ctx, d)
}

func (managedMySQL) Dump(ctx context.Context, d site.Database, f *os.File, at *time.Time, to io.Writer) error {
	return mysql.Dump(ctx, d, f, at, to)
}

func (managedMySQL) Close(ctx context.Context, d site.Database) (database.Access, error) {
	return mysql.Close(ctx, d)
}

func (managedMySQL) Reopen(ctx context.Context, d site.Database, a database.Access) error {
	return mysql.Reopen(ctx, d, a)
}

func (managedMySQL) Remove(ctx context.Context, d site.Database) error {
	return mysql.Remove(ctx, d)
}

func (managedMySQL) Version(ctx context.Context) (string, error) { return mysql.Version(ctx) }

func (managedMySQL) FreeUser(ctx context.Context, d site.Database, u site.DatabaseUser) error {
	return mysql.FreeUser(ctx, d, u)
}

func (managedMySQL) AddUser(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error {
	return mysql.AddUser(ctx, d, u, verifier)
}

// wordpressServer knows the tables of a WordPress.
type wordpressServer interface {
	WordPress(ctx context.Context, d site.Database, password, prefix, administrator string, network bool) (wordpress.Facts, error)
	SaveLogin(ctx context.Context, d site.Database, password, prefix string, l wordpress.Login, now time.Time) error
}

func (managedMySQL) SaveLogin(ctx context.Context, d site.Database, password, prefix string, l wordpress.Login, now time.Time) error {
	return mysql.SaveLogin(ctx, d, password, prefix, l, now)
}

func (managedMySQL) WordPress(ctx context.Context, d site.Database, password, prefix, administrator string, network bool) (wordpress.Facts, error) {
	return mysql.WordPress(ctx, d, password, prefix, administrator, network)
}

func (managedMySQL) SetApplicationPassword(ctx context.Context, d site.Database, password string) error {
	return mysql.SetApplicationPassword(ctx, d, password)
}

func (managedMySQL) SetUserPassword(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error {
	return mysql.SetUserPassword(ctx, d, u, verifier)
}

func (managedMySQL) RemoveUser(ctx context.Context, d site.Database, u site.DatabaseUser, owner string) error {
	return mysql.RemoveUser(ctx, d, u, owner)
}

func (managedMySQL) SetOwnerPassword(ctx context.Context, d site.Database, password string) error {
	return mysql.SetOwnerPassword(ctx, d, password)
}

func (managedMySQL) Disable(ctx context.Context, d site.Database) error {
	return mysql.Disable(ctx, d)
}

func (managedMySQL) Managed(ctx context.Context, d site.Database) error {
	return mysql.InspectManaged(ctx, d, true)
}

func (managedMySQL) Size(ctx context.Context, d site.Database) (int64, error) {
	return mysql.Size(ctx, d)
}

// MySQL has no rules for rows, and the owner cannot limit the application.
func (managedMySQL) CheckRestore(ctx context.Context, d site.Database, path string, _ database.Copy) error {
	if !mysqlInstalled() {
		return errEngineMissing
	}
	return mysql.CheckRestore(ctx, d, path)
}

func (managedMySQL) Restore(ctx context.Context, d site.Database, path, app, ddl string, c database.Copy) error {
	if err := mysql.Restore(ctx, d, path, app, ddl, c.Retired); err != nil {
		return err
	}
	return c.AddUsers()
}

func (managedMySQL) CheckMask(ctx context.Context, rules database.MaskRules, d site.Database, ddl string) error {
	return mysql.CheckMask(ctx, rules, d, ddl)
}

func (managedMySQL) Mask(ctx context.Context, rules database.MaskRules, d site.Database, ddl string) error {
	return mysql.Mask(ctx, rules, d, ddl)
}

func (managedMySQL) Verifier(password string) (string, error) { return mysql.Verifier(password) }

func (managedMySQL) IsVerifier(value string) bool { return mysql.IsVerifier(value) }

func (managedMySQL) Matches(verifier, password string) bool {
	return mysql.Matches(verifier, password)
}
