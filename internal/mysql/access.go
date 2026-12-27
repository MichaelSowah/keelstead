// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/site"
)

func rand32() string { return rand.Text() }

// endSessions ends every connection of these logins.
func endSessions(ctx context.Context, names ...string) error {
	wait, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	// A login that was let in just before can show up a moment later.
	for quiet := 0; quiet < 3; quiet++ {
		out, err := admin(wait, "SELECT ID FROM information_schema.PROCESSLIST WHERE USER IN ('"+strings.Join(names, "','")+"');")
		if err != nil {
			return errors.Join(errors.New("database connections are still open"), ctx.Err(), err)
		}
		for id := range strings.FieldsSeq(out) {
			quiet = -1
			// It can have ended by itself.
			admin(wait, "KILL "+id+";")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return nil
}

// allow locks or unlocks every login of a database but the ones of removed
// users, whose lock stays.
func allow(ctx context.Context, m managed, in bool) (names []string, err error) {
	for name, l := range m.logins {
		if l.role != former {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	slices.Sort(names)
	accounts := make([]string, len(names))
	for i, name := range names {
		accounts[i] = account(name)
	}
	how := "LOCK"
	if in {
		how = "UNLOCK"
	}
	_, err = admin(ctx, "ALTER USER "+strings.Join(accounts, ",")+" ACCOUNT "+how+";")
	return names, err
}

// Close keeps everybody but an administrator out of a database and ends the
// connections there are. Passwords, rights and data stay as they are, so
// Reopen undoes it. A database that no longer exists needs none of this.
func Close(ctx context.Context, d site.Database) (a database.Access, err error) {
	m, err := look(ctx, d)
	if err != nil || !m.schema {
		return a, err
	}
	if !m.both(d) {
		return a, errors.New("this database does not belong to this site")
	}
	a = database.Access{Exists: true, Limit: -1}
	for _, l := range m.logins {
		a.Open = a.Open || !l.locked
	}
	names, err := allow(ctx, m, false)
	if err != nil {
		return a, errors.Join(errors.New("cannot close the database"), err)
	}
	return a, endSessions(ctx, names...)
}

// Reopen lets the logins of a database in again.
func Reopen(ctx context.Context, d site.Database, _ database.Access) error {
	m, err := look(ctx, d)
	if err == nil && (!m.schema || !m.both(d)) {
		err = errors.New("this database does not exist")
	}
	if err == nil {
		_, err = allow(ctx, m, true)
	}
	return err
}

// Disable every login of a database and end its connections. Added users go
// away entirely. The database, its owner and all application data remain.
func Disable(ctx context.Context, d site.Database) error {
	m, err := look(ctx, d)
	if err != nil {
		return err
	}
	names, err := allow(ctx, m, false)
	if err == nil {
		err = endSessions(ctx, append(names, d.Role(false))...)
	}
	for name, l := range m.logins {
		if err == nil && l.role != "" {
			if l.role == site.UserMigration {
				err = lock(ctx, d, former, name)
			}
			if err == nil {
				err = dropUnused(ctx, name)
			}
		}
	}
	if err != nil {
		return errors.Join(errors.New("database access retirement incomplete"), err)
	}
	return nil
}

// RetiredObjects is what is left of a retired database. A valid partial state
// has the logins only: they go last, because they say whose database it is.
type RetiredObjects struct {
	Schema bool
	Logins string
}

// InspectRemoval accepts only a database that nobody can use any more.
func InspectRemoval(ctx context.Context, d site.Database) (o RetiredObjects, err error) {
	m, err := look(ctx, d)
	if err != nil {
		return o, err
	}
	if err = m.check(d, false); err != nil {
		return o, err
	}
	var names []string
	for name, l := range m.logins {
		if !l.locked || l.role != "" && l.role != former {
			return o, errors.New("a login of the retired database is still open")
		}
		names = append(names, name)
	}
	slices.Sort(names)
	o = RetiredObjects{m.schema, strings.Join(names, " ")}
	if len(names) > 0 {
		out, e := admin(ctx, "SELECT COUNT(*) FROM information_schema.PROCESSLIST WHERE DB='"+d.Physical()+"' OR USER IN ('"+strings.Join(names, "','")+"');")
		if e != nil || out != "0" {
			return o, errors.Join(errors.New("the retired database is still in use"), e)
		}
	}
	return o, nil
}

// Apply removes the database, or the logins that are left after it.
func (o RetiredObjects) Apply(ctx context.Context, d site.Database) error {
	now, err := InspectRemoval(ctx, d)
	if err != nil {
		return err
	}
	if now != o || o == (RetiredObjects{}) {
		return errors.New("MySQL identity changed")
	}
	want, query := o, ""
	if o.Schema {
		want.Schema, query = false, "DROP DATABASE "+quoted(d.Physical())+";"
	} else {
		var accounts []string
		for name := range strings.FieldsSeq(o.Logins) {
			accounts = append(accounts, account(name))
		}
		want.Logins, query = "", "DROP USER "+strings.Join(accounts, ",")+";"
	}
	if _, err = admin(ctx, query); err != nil {
		return err
	}
	if now, err = InspectRemoval(ctx, d); err != nil || now != want {
		return errors.Join(errors.New("MySQL postcondition failed"), err)
	}
	return nil
}

// Remove deletes one database with its logins. It ends open connections
// first, and continues a removal that stopped after any step.
func Remove(ctx context.Context, d site.Database) error {
	m, err := look(ctx, d)
	if err != nil {
		return err
	}
	if m.schema && !m.both(d) {
		return fmt.Errorf("the database %s does not belong to this site", d.Physical())
	}
	if len(m.logins) > 0 {
		if err = Disable(ctx, d); err != nil {
			return err
		}
	}
	for {
		o, err := InspectRemoval(ctx, d)
		if err != nil || o == (RetiredObjects{}) {
			return err
		}
		if err = o.Apply(ctx, d); err != nil {
			return err
		}
	}
}
