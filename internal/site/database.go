// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// Database is one managed database. Name is what the developer calls it. The
// last four are set together when it has names of its own. Without them its
// names are made from its ID.
type Database struct {
	ID, Name, State string
	Config          int64
	Engine          string `json:",omitzero"`
	Real            string `json:",omitzero"`
	Owner           string `json:",omitzero"`
	App             string `json:",omitzero"`
}

const (
	PostgreSQL   = "postgresql"
	MaxDatabases = 10
	// MaxDatabaseUsers counts the users a developer added to one database.
	MaxDatabaseUsers = 20
	// DatabaseRemoving is the state of a database whose removal has begun.
	DatabaseRemoving = "removing"
)

var (
	ErrName         = errors.New("expected a name of small letters, numbers and underscores that starts with a letter: up to 31 for a database and 32 for a user")
	ErrNameReserved = errors.New("this name is reserved; choose another one")
	ErrRemoving     = errors.New("the removal of a database did not finish; repeat keelstead database remove")
	ErrNameTaken    = errors.New("this name is already used on this server")

	ErrDatabaseLimit = errors.New("a site can have 10 databases")
	ErrUserLimit     = errors.New("a database can have 20 added users")
	DatabasesUpgrade = errors.New("this choice requires inventory schema 30; run keelstead inventory upgrade --to=30 first")
)

// DatabaseChoice is what a developer chooses for a new database.
type DatabaseChoice struct{ Name, Owner, App, Engine string }

var userName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// systemNames belong to PostgreSQL, MySQL or their settings files.
var systemNames = []string{"postgres", "template0", "template1", "public", "none", "all", "sameuser", "samerole", "samegroup", "replication",
	"mysql", "sys", "information_schema", "performance_schema", "root"}

func freeName(name string) error {
	if slices.Contains(systemNames, name) || strings.HasPrefix(name, "ks_") || strings.HasPrefix(name, "pg_") {
		return ErrNameReserved
	}
	return nil
}

// UserName checks a login that a developer chose.
func UserName(name string) error {
	if !userName.MatchString(name) {
		return ErrName
	}
	return freeName(name)
}

// The permissions of an added user. A second login acts as the application
// while the application's password changes.
const (
	UserRead      = "read"
	UserWrite     = "write"
	UserMigration = "migration"
	UserSecond    = "second"
)

// Permissions are the ones a developer can choose.
var Permissions = []string{UserRead, UserWrite, UserMigration}

// LoginName reports a name that a login of a database can have, also one that
// was made from an ID.
func LoginName(name string) bool { return dbReal.MatchString(name) }

// DatabaseUser is a login that was added to a database.
type DatabaseUser struct{ Name, Role string }

func (u DatabaseUser) Validate() error {
	if !slices.Contains([]string{UserRead, UserWrite, UserMigration, UserSecond}, u.Role) {
		return errors.New("invalid permission of a database user")
	}
	return UserName(u.Name)
}

// SecondLogin makes up a name for a login that nobody types.
func SecondLogin() DatabaseUser {
	return DatabaseUser{Name: "second_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:24], Role: UserSecond}
}

// Complete fills in what was left out and refuses what no server accepts.
func (c DatabaseChoice) Complete() (DatabaseChoice, error) {
	if DatabaseName(c.Name) != nil {
		return c, ErrName
	}
	if err := freeName(c.Name); err != nil {
		return c, err
	}
	named := func(suffix string) string { return c.Name[:min(len(c.Name), 32-len(suffix))] + suffix }
	if c.Owner == "" {
		c.Owner = named("_owner")
	}
	if c.App == "" {
		c.App = named("_app")
	}
	if c.Engine == "" {
		c.Engine = PostgreSQL
	}
	if err := errors.Join(UserName(c.Owner), UserName(c.App)); err != nil {
		return c, err
	}
	if c.Owner == c.App || c.Engine != PostgreSQL {
		return c, ErrName
	}
	return c, nil
}

const Socket = "/var/run/postgresql"

var (
	dbName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)
	dbReal = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
)

func DatabaseName(n string) error {
	if !dbName.MatchString(n) {
		return errors.New("expected a lowercase database name of up to 31 letters, digits or underscores starting with a letter")
	}
	return nil
}
func (d Database) Validate() error {
	id, err := uuid.Parse(d.ID)
	if err != nil || id.String() != d.ID || DatabaseName(d.Name) != nil {
		return errors.New("invalid managed database")
	}
	if d.Engine == "" && d.Real == "" && d.Owner == "" && d.App == "" {
		return nil
	}
	// Copies have generated names, which are longer than a typed one.
	for _, name := range []string{d.Real, d.Owner, d.App} {
		if !dbReal.MatchString(name) || slices.Contains(systemNames, name) {
			return errors.New("invalid managed database names")
		}
	}
	if d.Engine != PostgreSQL || d.Owner == d.App {
		return errors.New("invalid managed database names")
	}
	return nil
}

// Physical is the name on the database server.
func (d Database) Physical() string {
	if d.Real != "" {
		return d.Real
	}
	return "ks_" + strings.ReplaceAll(d.ID, "-", "")
}

// Role is the login of the owner, who runs migrations, or of the application.
func (d Database) Role(migration bool) string {
	if d.Real != "" && migration {
		return d.Owner
	}
	if d.Real != "" {
		return d.App
	}
	if migration {
		return d.Physical() + "_ddl"
	}
	return d.Physical() + "_app"
}

func Reserved(key string) bool {
	switch key {
	case "PGHOST", "PGUSER", "PGPASSWORD", "PGDATABASE", "PGPORT", "PGSERVICE", "PGSERVICEFILE":
		return true
	}
	return false
}
