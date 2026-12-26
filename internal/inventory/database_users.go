// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

// User is an added user of a database. State is complete, or what was begun
// and must be finished: adding, password or removing.
type User struct {
	site.DatabaseUser
	State string
}

var errNoUser = errors.New("this database has no such user, or another change of it is not finished")

// The verifier is what the database server stores. A password itself is
// never kept.
func userScope(item site.Site, d site.Database, name string) vault.Scope {
	return vault.Scope{Site: item.ID, Environment: item.EnvironmentName, Name: "postgres-user/" + d.ID + "/" + name}
}

// Users lists the added users of a database by name.
func (s *Store) Users(d site.Database) ([]User, error) {
	v, err := s.schemaVersion()
	if err != nil || v < DatabasesSchemaVersion {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT a.name,a.role,j.step FROM database_accounts a JOIN jobs j ON j.id=a.job_id
 WHERE a.database_id=? AND a.role NOT IN ('owner','application') ORDER BY a.name`, d.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []User
	for rows.Next() {
		var u User
		if err = rows.Scan(&u.Name, &u.Role, &u.State); err != nil {
			return nil, err
		}
		if err = u.Validate(); err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	return list, rows.Err()
}

// UserChange identifies the last change of a user. It is empty for a login
// that nobody added. A user that was removed and added again has another one.
func (s *Store) UserChange(d site.Database, name string) (id string, err error) {
	if v, err := s.schemaVersion(); err != nil || v < DatabasesSchemaVersion {
		return "", err
	}
	err = s.db.QueryRow("SELECT job_id FROM database_accounts WHERE database_id=? AND name=? AND role NOT IN ('owner','application')", d.ID, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

// OwnerChange identifies the last change of the owner's password, also one
// that was begun and not finished. Its job does not: an older database has no
// row for the owner, and a finished job no longer names it. But whatever
// stores a password seals it with a new nonce.
func (s *Store) OwnerChange(item site.Site, d site.Database) (id string, err error) {
	now, next := dbScope(item, d, true), nextScope(item, d, true)
	err = s.db.QueryRow(`SELECT hex(n.nonce)||'/'||coalesce((SELECT hex(nonce) FROM secrets WHERE site=n.site AND environment=n.environment AND name=?),'')
 FROM secrets n WHERE n.site=? AND n.environment=? AND n.name=?`, next.Name, now.Site, now.Environment, now.Name).Scan(&id)
	return
}

func (s *Store) UserVerifier(key []byte, item site.Site, d site.Database, u site.DatabaseUser) (string, error) {
	p, err := s.environmentSecret(key, userScope(item, d, u.Name))
	if err != nil {
		return "", errors.New("cannot read database credential")
	}
	return string(p), nil
}

// ReplaceVerifier records what the database server really had for a user. Only
// a restore needs it.
func (s *Store) ReplaceVerifier(key []byte, item site.Site, d site.Database, u site.DatabaseUser, verifier string) error {
	return s.PutSecret(key, userScope(item, d, u.Name), []byte(verifier))
}

// ReplacePassword gives the owner or the application a password while no
// database server has one yet.
func (s *Store) ReplacePassword(key []byte, item site.Site, d site.Database, migration bool, password string) error {
	return s.PutSecret(key, dbScope(item, d, migration), []byte(password))
}

// AddUser is journaled before the database server knows the user. The same
// user again continues one that was interrupted, with a new password.
func (s *Store) AddUser(item site.Site, d site.Database, u site.DatabaseUser, verifier string, key []byte) error {
	if err := u.Validate(); err != nil {
		return err
	}
	if named, err := s.ChosenNames(); err != nil || !named {
		return errors.Join(err, site.DatabasesUpgrade)
	}
	if d.State != "complete" {
		return errors.New("finish the database first")
	}
	return s.changeUser(item, d, u, verifier, key, "adding", func(tx *sql.Tx, step string) error {
		if step == "adding" {
			return nil
		}
		return mayAddUser(tx.QueryRow, d, u)
	})
}

// MayAddUser reports why a new user is refused.
func (s *Store) MayAddUser(d site.Database, u site.DatabaseUser) error {
	if named, err := s.ChosenNames(); err != nil || !named {
		return errors.Join(err, site.DatabasesUpgrade)
	}
	return mayAddUser(s.db.QueryRow, d, u)
}

func mayAddUser(query func(string, ...any) *sql.Row, d site.Database, u site.DatabaseUser) error {
	var taken bool
	var count int
	if err := query("SELECT EXISTS(SELECT 1 FROM database_accounts WHERE name=?), (SELECT count(*) FROM database_accounts WHERE database_id=? AND role IN ('read','write','migration'))", u.Name, d.ID).Scan(&taken, &count); err != nil {
		return err
	}
	if taken {
		return site.ErrNameTaken
	}
	if count >= site.MaxDatabaseUsers && u.Role != site.UserSecond {
		return site.ErrUserLimit
	}
	return nil
}

// ChangeUser begins a new password for an existing user.
func (s *Store) ChangeUser(item site.Site, d site.Database, u site.DatabaseUser, verifier string, key []byte) error {
	return s.changeUser(item, d, u, verifier, key, "password", func(_ *sql.Tx, step string) error {
		if step != "complete" && step != "password" {
			return errNoUser
		}
		return nil
	})
}

// StopUser begins the removal. Whatever else was begun ends with it.
func (s *Store) StopUser(item site.Site, d site.Database, u site.DatabaseUser) error {
	return s.changeUser(item, d, u, "", nil, "removing", func(_ *sql.Tx, step string) error {
		if step == "" {
			return errNoUser
		}
		return nil
	})
}

// accountJob records what begins now. Only its step says that it is not
// finished: a job without an end would stop every backup of the server.
func (s *Store) accountJob(tx *sql.Tx, item site.Site, step string) (string, error) {
	id := uuid.NewString()
	if _, err := tx.Exec("INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,'database.user',?,?,CURRENT_TIMESTAMP)", id, item.ID, step); err != nil {
		return "", err
	}
	return id, s.linkJob(tx, id)
}

// changeUser begins a step if check accepts the user's present one, which is
// empty for a user that does not exist. The verifier is saved with it.
func (s *Store) changeUser(item site.Site, d site.Database, u site.DatabaseUser, verifier string, key []byte, begin string, check func(*sql.Tx, string) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var step string
	err = tx.QueryRow("SELECT j.step FROM database_accounts a JOIN jobs j ON j.id=a.job_id WHERE a.name=? AND a.database_id=? AND a.role=?", u.Name, d.ID, u.Role).Scan(&step)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err = check(tx, step); err != nil {
		return err
	}
	job, err := s.accountJob(tx, item, begin)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO database_accounts(name,database_id,site_id,job_id,role) VALUES(?,?,?,?,?)
 ON CONFLICT(name) DO UPDATE SET job_id=excluded.job_id`, u.Name, d.ID, item.ID, job, u.Role); err != nil {
		return err
	}
	if verifier != "" {
		if err = store(tx, key, userScope(item, d, u.Name), verifier); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func store(tx *sql.Tx, key []byte, sc vault.Scope, value string) error {
	sealed, err := seal(tx, key, sc, []byte(value))
	if err != nil {
		return err
	}
	return put(tx, sc, sealed)
}

const forgetUser = `DELETE FROM secrets WHERE name='postgres-user/'||?||'/'||?`

// FinishUser completes what was begun. After a removal the name is free.
func (s *Store) FinishUser(d site.Database, name string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var job, step string
	if err = tx.QueryRow("SELECT j.id,j.step FROM database_accounts a JOIN jobs j ON j.id=a.job_id WHERE a.name=? AND a.database_id=? AND a.role NOT IN ('owner','application') AND j.step<>'complete'", name, d.ID).Scan(&job, &step); err != nil {
		return errors.Join(errNoUser, err)
	}
	if step == "removing" {
		if err = change(tx, "DELETE FROM database_accounts WHERE name=? AND job_id=?", name, job); err != nil {
			return err
		}
		if _, err = tx.Exec(forgetUser, d.ID, name); err != nil {
			return err
		}
	}
	if err = change(tx, "UPDATE jobs SET step='complete' WHERE id=?", job); err != nil {
		return err
	}
	return tx.Commit()
}

// DropUser forgets a user that the database server never got.
func (s *Store) DropUser(database, name string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var job string
	if err = tx.QueryRow("SELECT j.id FROM database_accounts a JOIN jobs j ON j.id=a.job_id WHERE a.name=? AND a.database_id=? AND j.step='adding'", name, database).Scan(&job); err != nil {
		return errors.Join(errNoUser, err)
	}
	if _, err = tx.Exec("DELETE FROM database_accounts WHERE name=?", name); err != nil {
		return err
	}
	if _, err = tx.Exec(forgetUser, database, name); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE jobs SET step='refused' WHERE id=?", job); err != nil {
		return err
	}
	return tx.Commit()
}

// RemoveUsers forgets every added user of a site whose databases no longer
// let anybody in.
func (s *Store) RemoveUsers(item site.Site) error {
	if named, err := s.ChosenNames(); err != nil || !named {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const added = " FROM database_accounts WHERE site_id=? AND role NOT IN ('owner','application')"
	for _, q := range []string{
		"DELETE FROM secrets WHERE name IN (SELECT 'postgres-user/'||database_id||'/'||name" + added + ")",
		"UPDATE jobs SET step='complete' WHERE id IN (SELECT job_id" + added + ")",
		"DELETE" + added,
	} {
		if _, err = tx.Exec(q, item.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SecondLogin finds the login that serves the site while the application's
// password changes. Its name is empty when there is none.
func (s *Store) SecondLogin(d site.Database) (User, error) {
	users, err := s.Users(d)
	for _, u := range users {
		if u.Role == site.UserSecond {
			return u, err
		}
	}
	return User{}, err
}

// ApplicationChanged reports that a request changed the application's password
// and left nothing behind. The removal of the second login is always last.
func (s *Store) ApplicationChanged(request string) (done bool, err error) {
	if named, err := s.ChosenNames(); err != nil || !named {
		return false, err
	}
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs j WHERE j.request_id=?1 AND j.operation='database.user' AND j.step='complete'
 AND NOT EXISTS(SELECT 1 FROM database_accounts a WHERE a.site_id=j.target AND a.role='second')
 AND NOT EXISTS(SELECT 1 FROM jobs p WHERE p.target=j.target AND p.operation='database.user' AND p.step LIKE 'password/application/%'))`, request).Scan(&done)
	return
}

// AccountChange is a change of a login that a request began. An empty one
// means that nothing is left to do.
type AccountChange struct{ Database, Name, Role, Step string }

// PendingAccount finds what a request began and did not finish.
func (s *Store) PendingAccount(request string) (AccountChange, error) {
	var c AccountChange
	named, err := s.ChosenNames()
	if err != nil || !named {
		return c, err
	}
	err = s.db.QueryRow(`SELECT a.database_id,a.name,a.role,j.step FROM jobs j JOIN database_accounts a ON a.job_id=j.id
 WHERE j.request_id=? AND j.operation='database.user' AND j.step<>'complete'`, request).Scan(&c.Database, &c.Name, &c.Role, &c.Step)
	if !errors.Is(err, sql.ErrNoRows) {
		return c, err
	}
	// The site's own logins have no row before schema 30, so their job names
	// the database.
	var domain, step string
	err = s.db.QueryRow("SELECT s.domain,j.step FROM jobs j JOIN sites s ON s.id=j.target WHERE j.request_id=? AND j.operation='database.user' AND j.step LIKE 'password/%'", request).Scan(&domain, &step)
	if errors.Is(err, sql.ErrNoRows) {
		return AccountChange{}, nil
	}
	if err != nil {
		return c, err
	}
	item, err := s.Site(domain)
	if err != nil {
		return c, err
	}
	for _, d := range item.Databases() {
		for _, migration := range []bool{false, true} {
			if step == passwordStep(d, migration) {
				return AccountChange{Database: d.ID, Name: d.Role(migration), Role: ownRole(migration), Step: "password"}, nil
			}
		}
	}
	return c, errors.New("unknown database of a password change")
}

// AccountComplete reports that a request finished the change it began.
func (s *Store) AccountComplete(request string) (done bool, err error) {
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM jobs WHERE request_id=? AND operation='database.user' AND step='complete')", request).Scan(&done)
	return
}

func ownRole(migration bool) string {
	if migration {
		return "owner"
	}
	return "application"
}

func passwordStep(d site.Database, migration bool) string {
	return "password/" + ownRole(migration) + "/" + d.ID
}

func nextScope(item site.Site, d site.Database, migration bool) vault.Scope {
	sc := dbScope(item, d, migration)
	sc.Name = "postgres-next/" + ownRole(migration) + "/" + d.ID
	return sc
}

// BeginPassword keeps a new password for the owner or the application beside
// the one in use, until the database server has it.
func (s *Store) BeginPassword(key []byte, item site.Site, d site.Database, migration bool, password string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = store(tx, key, nextScope(item, d, migration), password); err != nil {
		return err
	}
	if _, err = s.accountJob(tx, item, passwordStep(d, migration)); err != nil {
		return err
	}
	return tx.Commit()
}

// PasswordPending reports a change that was begun and not finished.
func (s *Store) PasswordPending(item site.Site, d site.Database, migration bool) (pending bool, err error) {
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM jobs WHERE operation='database.user' AND target=? AND step=?)", item.ID, passwordStep(d, migration)).Scan(&pending)
	return
}

// NextPassword is empty when no change was begun.
func (s *Store) NextPassword(key []byte, item site.Site, d site.Database, migration bool) (string, error) {
	p, err := s.Secret(key, nextScope(item, d, migration))
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("cannot read database credential")
	}
	return string(p), nil
}

// FinishPassword makes the new password the one in use.
func (s *Store) FinishPassword(key []byte, item site.Site, d site.Database, migration bool) error {
	next, err := s.NextPassword(key, item, d, migration)
	if err != nil {
		return err
	}
	if next == "" {
		return errors.New("no password change was begun")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = store(tx, key, dbScope(item, d, migration), next); err != nil {
		return err
	}
	if err = forgetNext(tx, item, d, migration); err != nil {
		return err
	}
	return tx.Commit()
}

// DropPassword ends a change that the database server no longer needs.
func (s *Store) DropPassword(item site.Site, d site.Database, migration bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = forgetNext(tx, item, d, migration); err != nil {
		return err
	}
	return tx.Commit()
}

func forgetNext(tx *sql.Tx, item site.Site, d site.Database, migration bool) error {
	sc := nextScope(item, d, migration)
	if _, err := tx.Exec("DELETE FROM secrets WHERE site=? AND environment=? AND name=?", sc.Site, sc.Environment, sc.Name); err != nil {
		return err
	}
	_, err := tx.Exec("UPDATE jobs SET step='complete' WHERE operation='database.user' AND target=? AND step=?", item.ID, passwordStep(d, migration))
	return err
}
