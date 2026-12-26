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

func (s *Store) UserVerifier(key []byte, item site.Site, d site.Database, u site.DatabaseUser) (string, error) {
	p, err := s.environmentSecret(key, userScope(item, d, u.Name))
	if err != nil {
		return "", errors.New("cannot read database credential")
	}
	return string(p), nil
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
	return s.changeUser(item, d, u, verifier, key, func(tx *sql.Tx, step string) (string, error) {
		if step == "adding" {
			return "", nil
		}
		var taken bool
		var count int
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM database_accounts WHERE name=?), (SELECT count(*) FROM database_accounts WHERE database_id=? AND role IN ('read','write','migration'))", u.Name, d.ID).Scan(&taken, &count); err != nil {
			return "", err
		}
		if taken {
			return "", site.ErrNameTaken
		}
		if count >= site.MaxDatabaseUsers && u.Role != site.UserSecond {
			return "", site.ErrUserLimit
		}
		return "adding", nil
	})
}

// ChangeUser begins a new password for an existing user.
func (s *Store) ChangeUser(item site.Site, d site.Database, u site.DatabaseUser, verifier string, key []byte) error {
	return s.changeUser(item, d, u, verifier, key, func(_ *sql.Tx, step string) (string, error) {
		switch step {
		case "password":
			return "", nil
		case "complete":
			return "password", nil
		}
		return "", errNoUser
	})
}

// StopUser begins the removal. Whatever else was begun ends with it.
func (s *Store) StopUser(item site.Site, d site.Database, u site.DatabaseUser) error {
	return s.changeUser(item, d, u, "", nil, func(tx *sql.Tx, step string) (string, error) {
		switch step {
		case "":
			return "", errNoUser
		case "removing":
			return "", nil
		case "complete":
			return "removing", nil
		}
		return "", change(tx, "UPDATE jobs SET step='removing' WHERE finished_at IS NULL AND id=(SELECT job_id FROM database_accounts WHERE name=?)", u.Name)
	})
}

// changeUser gives the user's present step to next. A step it returns begins
// a new job. The verifier is saved with it.
func (s *Store) changeUser(item site.Site, d site.Database, u site.DatabaseUser, verifier string, key []byte, next func(*sql.Tx, string) (string, error)) error {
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
	begin, err := next(tx, step)
	if err != nil {
		return err
	}
	if begin != "" {
		job := uuid.NewString()
		if _, err = tx.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?,'database.user',?,?)", job, item.ID, begin); err != nil {
			return err
		}
		if err = s.linkJob(tx, job); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO database_accounts(name,database_id,site_id,job_id,role) VALUES(?,?,?,?,?)
 ON CONFLICT(name) DO UPDATE SET job_id=excluded.job_id`, u.Name, d.ID, item.ID, job, u.Role); err != nil {
			return err
		}
	}
	if verifier != "" {
		sc := userScope(item, d, u.Name)
		sealed, e := seal(tx, key, sc, []byte(verifier))
		if e != nil {
			return e
		}
		if e = put(tx, sc, sealed); e != nil {
			return e
		}
	}
	return tx.Commit()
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
	if err = tx.QueryRow("SELECT j.id,j.step FROM database_accounts a JOIN jobs j ON j.id=a.job_id WHERE a.name=? AND a.database_id=? AND a.role NOT IN ('owner','application') AND j.finished_at IS NULL", name, d.ID).Scan(&job, &step); err != nil {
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
	if err = change(tx, "UPDATE jobs SET step='complete',finished_at=CURRENT_TIMESTAMP WHERE id=?", job); err != nil {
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
		"UPDATE jobs SET step='complete',finished_at=CURRENT_TIMESTAMP WHERE finished_at IS NULL AND id IN (SELECT job_id" + added + ")",
		"DELETE" + added,
	} {
		if _, err = tx.Exec(q, item.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetDatabasePassword stores the new password of the owner or the application.
func (s *Store) SetDatabasePassword(key []byte, item site.Site, d site.Database, migration bool, password string) error {
	return s.PutSecret(key, dbScope(item, d, migration), []byte(password))
}
