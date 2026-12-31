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
	// Tables lets the site itself create and change its tables, as WordPress and
	// its plugins do. Every other site does so only in a migration.
	Tables bool `json:",omitzero"`
	// Owns gives the login of the site itself the rights of the owner in this
	// database. A finished image makes its own tables at its start. Every other
	// site changes them only in a migration.
	Owns bool `json:",omitzero"`
}

const (
	PostgreSQL   = "postgresql"
	MySQL        = "mysql"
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

// fieldError is a refusal of one field of a form.
type fieldError struct {
	field string
	error
}

func (e fieldError) Unwrap() error { return e.error }

// InField says which field a refusal is about.
func InField(field string, err error) error {
	if field == "" || err == nil {
		return err
	}
	return fieldError{field, err}
}

// RefusedField is the field a refusal is about, or empty.
func RefusedField(err error) string {
	var e fieldError
	errors.As(err, &e)
	return e.field
}

// The fields of a new database that a refusal can name.
const (
	FieldName        = "name"
	FieldOwner       = "owner"
	FieldApplication = "application"
	FieldEngine      = "engine"
	// In the form for a new site, a name alone could be the name of the site.
	FieldDatabaseName = "databaseName"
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
		return c, InField(FieldName, ErrName)
	}
	if err := freeName(c.Name); err != nil {
		return c, InField(FieldName, err)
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
	if err := UserName(c.Owner); err != nil {
		return c, InField(FieldOwner, err)
	}
	if err := UserName(c.App); err != nil {
		return c, InField(FieldApplication, err)
	}
	if c.Owner == c.App {
		return c, InField(FieldOwner, ErrName)
	}
	if c.Engine != PostgreSQL && c.Engine != MySQL {
		return c, InField(FieldEngine, ErrName)
	}
	return c, nil
}

// Taken says which of these names is not free. Whoever did not choose the
// application's name has to change the database's.
func (c DatabaseChoice) Taken(name, owner, app bool) error {
	switch usual, _ := (DatabaseChoice{Name: c.Name}).Complete(); {
	case name || app && c.App == usual.App:
		return InField(FieldName, ErrNameTaken)
	case owner:
		return InField(FieldOwner, ErrNameTaken)
	case app:
		return InField(FieldApplication, ErrNameTaken)
	}
	return nil
}

// The folders with the sockets of the two database servers. A container has
// them at the same place as the server.
const (
	Socket      = "/var/run/postgresql"
	MySQLSocket = "/var/run/mysqld"

	MySQLSocketFile = MySQLSocket + "/mysqld.sock"
)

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
	if d.Engine != PostgreSQL && !d.MySQL() || d.Owner == d.App || d.MySQL() && max(len(d.Owner), len(d.App)) > mysqlLogin {
		return errors.New("invalid managed database names")
	}
	return nil
}

// MySQL reports which of the two servers has the database.
func (d Database) MySQL() bool { return d.Engine == MySQL }

// MySQL refuses a login that is longer.
const mysqlLogin = 32

// OnMySQL gives a copy names made from its ID. They are written down, because
// the usual ones are too long for MySQL.
func (d Database) OnMySQL() Database {
	d.Engine, d.Real = MySQL, "ks_"+strings.ReplaceAll(d.ID, "-", "")
	short := d.Real[:mysqlLogin-4]
	d.Owner, d.App = short+"_ddl", short+"_app"
	return d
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

// Reserves reports a variable that only Keelstead sets while a site has this
// main database.
func (d Database) Reserves(key string) bool { return d.ID != "" && !d.MySQL() && Reserved(key) }

func Reserved(key string) bool {
	switch key {
	case "PGHOST", "PGUSER", "PGPASSWORD", "PGDATABASE", "PGPORT", "PGSERVICE", "PGSERVICEFILE":
		return true
	}
	return false
}
