// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

// visitorSecret begins the scope of a password hash of a visitor. The names of
// variables start with env/, so this can never become one.
const visitorSecret = "visitor/"

var visitorName = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

// ErrVisitorLimit refuses one name too many for a site.
var ErrVisitorLimit = fmt.Errorf("a site has at most %d names for basic authentication", MaxVisitors)

// VisitorScope is where the password hash of a visitor is sealed.
func VisitorScope(item site.Site, name string) vault.Scope {
	return vault.Scope{Site: item.ID, Environment: item.EnvironmentName, Name: visitorSecret + name}
}

// Visitor is a name for basic authentication. Changed is when its password was
// saved.
type Visitor struct{ Name, Changed string }

// Visitors lists the names of a site, and none before schema 35.
func (s *Store) Visitors(id string) (out []Visitor, err error) {
	if ready, e := s.ProtectionReady(); e != nil || !ready {
		return nil, e
	}
	rows, err := s.db.Query("SELECT name,changed_at FROM visitor_names WHERE site_id=? ORDER BY name", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v Visitor
		if err = rows.Scan(&v.Name, &v.Changed); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// SaveVisitor saves a name with the hash of its password, or a new hash. The
// name and its hash belong together, so both go into the transaction of the
// caller, which can also change the settings with them. See CommitRouteEdit.
func SaveVisitor(tx *sql.Tx, item site.Site, key []byte, name string, hash []byte) error {
	if !visitorName.MatchString(name) || len(hash) == 0 || len(hash) > 512 {
		return errors.New("invalid name or password hash for a visitor")
	}
	if err := protectionReady(tx); err != nil {
		return err
	}
	var others int
	if err := tx.QueryRow("SELECT count(*) FROM visitor_names WHERE site_id=? AND name<>?", item.ID, name).Scan(&others); err != nil {
		return err
	}
	if others >= MaxVisitors {
		return ErrVisitorLimit
	}
	scope := VisitorScope(item, name)
	record, err := seal(tx, key, scope, hash)
	if err != nil {
		return err
	}
	if err = put(tx, scope, record); err != nil {
		return err
	}
	return change(tx, "INSERT INTO visitor_names(site_id,name) VALUES(?,?) ON CONFLICT(site_id,name) DO UPDATE SET changed_at=CURRENT_TIMESTAMP", item.ID, name)
}

// RemoveVisitor removes a name with its hash.
func RemoveVisitor(tx *sql.Tx, item site.Site, name string) error {
	if err := protectionReady(tx); err != nil {
		return err
	}
	if err := change(tx, "DELETE FROM visitor_names WHERE site_id=? AND name=?", item.ID, name); err != nil {
		return err
	}
	scope := VisitorScope(item, name)
	return change(tx, "DELETE FROM secrets WHERE site=? AND environment=? AND name=?", scope.Site, scope.Environment, scope.Name)
}

func protectionReady(tx *sql.Tx) error {
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v >= ProtectionSchemaVersion {
		return err
	}
	return tooOld(v, ErrProtectionSchema)
}

// CheckVisitors refuses a name without its password hash, and a hash without a
// name. The table of the secrets is older than sites and has no reference to
// them, so no foreign key can say it.
func CheckVisitors(ctx context.Context, q inspect.Reader, version int) error {
	if version < ProtectionSchemaVersion {
		return nil
	}
	const names = "SELECT v.site_id,e.name,'" + visitorSecret + "'||v.name FROM visitor_names v LEFT JOIN environments e ON e.id=v.site_id"
	const hashes = "SELECT site,environment,name FROM secrets WHERE substr(name,1,8)='" + visitorSecret + "'"
	var broken bool
	err := q.QueryRowContext(ctx, "SELECT EXISTS("+names+" EXCEPT "+hashes+") OR EXISTS("+hashes+" EXCEPT "+names+")").Scan(&broken)
	if err != nil {
		return err
	}
	if broken {
		return errors.New("names for basic authentication and their passwords do not match")
	}
	return nil
}
