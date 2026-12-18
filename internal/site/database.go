// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

type Database struct {
	ID, Name, State string
	Config          int64
}

const Socket = "/var/run/postgresql"

var dbName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)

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
	return nil
}
func (d Database) Physical() string { return "ks_" + strings.ReplaceAll(d.ID, "-", "") }
func (d Database) Role(migration bool) string {
	if migration {
		return d.Physical() + "_ddl"
	}
	return d.Physical() + "_app"
}

func Reserved(key string) bool {
	switch key {
	case "PGHOST", "PGUSER", "PGPASSWORD", "PGDATABASE", "PGPORT", "PGSERVICE", "PGSERVICEFILE", "DATABASE_URL":
		return true
	}
	return false
}
