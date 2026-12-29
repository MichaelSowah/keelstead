// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

// visitorSecret begins the scope of a password hash of a visitor. The names of
// variables start with env/, so this can never become one.
const visitorSecret = "visitor/"

// ErrVisitorLimit refuses one name too many for a site.
var ErrVisitorLimit = fmt.Errorf("a site has at most %d names for basic authentication", MaxVisitors)

// VisitorScope is where the password hash of a visitor is sealed.
func VisitorScope(item site.Site, name string) vault.Scope {
	return vault.Scope{Site: item.ID, Environment: item.EnvironmentName, Name: visitorSecret + name}
}

// Visitor is a name for basic authentication. Changed is when its password was
// saved. Seal is another one for each saved password, also within one second. It
// says nothing about the password.
type Visitor struct{ Name, Changed, Seal string }

// Visitors lists the names of a site, and none before schema 35.
func (s *Store) Visitors(id string) (out []Visitor, err error) {
	if ready, e := s.ProtectionReady(); e != nil || !ready {
		return nil, e
	}
	rows, err := s.db.Query(`SELECT name,changed_at,coalesce((SELECT max(hex(nonce)) FROM secrets WHERE site=visitor_names.site_id AND secrets.name=?||visitor_names.name),'')
 FROM visitor_names WHERE site_id=? ORDER BY name`, visitorSecret, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v Visitor
		if err = rows.Scan(&v.Name, &v.Changed, &v.Seal); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// VisitorLogin is a visitor with the hash of the password.
type VisitorLogin struct {
	Name string
	Hash []byte
}

// VisitorLogins opens the hashes of everybody who may enter, by name.
func (s *Store) VisitorLogins(item site.Site, key []byte) (out []VisitorLogin, err error) {
	names, err := s.Visitors(item.ID)
	if err != nil {
		return nil, err
	}
	for _, v := range names {
		hash, err := s.Secret(key, VisitorScope(item, v.Name))
		if err != nil {
			return nil, fmt.Errorf("the password of a visitor of %s: %w", item.Domain, err)
		}
		out = append(out, VisitorLogin{v.Name, hash})
	}
	return out, nil
}

// VisitorChange leaves only the names in Keep, or All of them, and saves those in
// Logins, new or with another password.
type VisitorChange struct {
	All    bool
	Keep   []string
	Logins []VisitorLogin
}

func (c VisitorChange) keeps(name string) bool { return c.All || slices.Contains(c.Keep, name) }

// After is who may enter once the change is done.
func (c VisitorChange) After(now []VisitorLogin) (out []VisitorLogin) {
	saved := func(name string) bool {
		return slices.ContainsFunc(c.Logins, func(v VisitorLogin) bool { return v.Name == name })
	}
	for _, v := range now {
		if c.keeps(v.Name) && !saved(v.Name) {
			out = append(out, v)
		}
	}
	return append(out, c.Logins...)
}

// Save belongs in the commit of a route edit.
func (c VisitorChange) Save(tx *sql.Tx, item site.Site, key []byte) error {
	rows, err := tx.Query("SELECT name FROM visitor_names WHERE site_id=?", item.ID)
	if err != nil {
		return err
	}
	var gone []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			break
		}
		if !c.keeps(name) && !slices.ContainsFunc(c.Logins, func(v VisitorLogin) bool { return v.Name == name }) {
			gone = append(gone, name)
		}
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, name := range gone {
		if err = RemoveVisitor(tx, item, name); err != nil {
			return err
		}
	}
	for _, v := range c.Logins {
		if err = SaveVisitor(tx, item, key, v.Name, v.Hash); err != nil {
			return err
		}
	}
	return nil
}

// copyVisitors gives a new staging copy the names of production with their
// hashes, sealed for the copy.
func copyVisitors(tx *sql.Tx, version int, from, to site.Site, key []byte) error {
	if version < ProtectionSchemaVersion {
		return nil
	}
	rows, err := tx.Query("SELECT name FROM visitor_names WHERE site_id=? ORDER BY name", from.ID)
	if err != nil {
		return err
	}
	var names []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			break
		}
		names = append(names, name)
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil || len(names) == 0 {
		return err
	}
	if len(key) == 0 {
		return errors.New("copying the names for basic authentication needs the key of this server")
	}
	for _, name := range names {
		scope := VisitorScope(from, name)
		var r vault.Record
		if err = tx.QueryRow("SELECT key_version,nonce,ciphertext FROM secrets WHERE site=? AND environment=? AND name=?", scope.Site, scope.Environment, scope.Name).Scan(&r.Version, &r.Nonce, &r.Ciphertext); err != nil {
			return err
		}
		hash, err := vault.Open(key, scope, r)
		if err != nil {
			return err
		}
		err = SaveVisitor(tx, to, key, name, hash)
		clear(hash)
		if err != nil {
			return err
		}
	}
	return nil
}

// SaveVisitor saves a name with the hash of its password, or a new hash. The
// name and its hash belong together, so both go into the transaction of the
// caller, which can also change the settings with them. See CommitRouteEdit.
func SaveVisitor(tx *sql.Tx, item site.Site, key []byte, name string, hash []byte) error {
	if !site.ValidVisitor(name) || len(hash) == 0 || len(hash) > 512 {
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
