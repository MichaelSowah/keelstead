// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// SFTPOperation is the journal entry of a queued change of an SFTP account.
const SFTPOperation = "site.sftp"

// sftpLeft names an account that a restored site did not get. It needs no table:
// the name stands behind the colon.
const sftpLeft = "sftp.left:"

// SFTPAccount is one account. UID is 0 until it is turned on for the first time
// on this server. Home is the folder where it starts, as the account sees it.
type SFTPAccount struct {
	Name, Site       string
	UID              int
	Label, Key, Home string
	On               bool
	LastUsed         string
}

// SFTPRefusal is the code of a refusal about an account.
type SFTPRefusal string

const (
	SFTPTaken   SFTPRefusal = "username_taken"
	SFTPMany    SFTPRefusal = "too_many_accounts"
	SFTPMissing SFTPRefusal = "account_missing"
	SFTPChanged SFTPRefusal = "stale_plan"
)

func (r SFTPRefusal) Error() string {
	switch r {
	case SFTPTaken:
		return "this username already exists on the server"
	case SFTPMany:
		return "a site can have 10 SFTP accounts"
	case SFTPMissing:
		return "this site has no such SFTP account"
	}
	return "the SFTP account changed meanwhile"
}

// ValidAccount checks a username.
func ValidAccount(name string) bool { return accountName.MatchString(name) }

// SFTPAccounts lists the accounts of a site, or of all sites, also retired ones.
func (s *Store) SFTPAccounts(siteID string) (out []SFTPAccount, err error) {
	if ready, e := s.ProtectionReady(); e != nil || !ready {
		return nil, e
	}
	rows, err := s.db.Query("SELECT name,site_id,coalesce(uid,0),label,public_key,home,enabled,coalesce(last_used,'') FROM sftp_accounts WHERE ?1 IN ('',site_id) ORDER BY name", siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a SFTPAccount
		if err = rows.Scan(&a.Name, &a.Site, &a.UID, &a.Label, &a.Key, &a.Home, &a.On, &a.LastUsed); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SaveSFTP adds an account, or changes and turns on the one that before
// describes. The caller has checked the password and the values.
func (s *Store) SaveSFTP(before, next SFTPAccount) error {
	return s.changeSFTP(next.Site, func(tx *sql.Tx) error {
		if before.Name == "" {
			var n int
			if err := tx.QueryRow("SELECT count(*) FROM sftp_accounts WHERE site_id=?", next.Site).Scan(&n); err != nil {
				return err
			}
			if n >= MaxSFTPAccounts {
				return SFTPMany
			}
			var taken bool
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sftp_accounts WHERE name=?)", next.Name).Scan(&taken); err != nil {
				return err
			}
			if taken {
				return SFTPTaken
			}
			if err := change(tx, "INSERT INTO sftp_accounts(name,site_id,uid,label,public_key,home,enabled) VALUES(?,?,nullif(?,0),?,?,?,1)", next.Name, next.Site, next.UID, next.Label, next.Key, next.Home); err != nil {
				return err
			}
			// Who adds an account has seen which ones are missing.
			if _, err := tx.Exec("DELETE FROM jobs WHERE target=? AND operation GLOB '"+sftpLeft+"*'", next.Site); err != nil {
				return err
			}
			return s.journalSFTP(tx, next.Site)
		}
		r, err := tx.Exec(`UPDATE sftp_accounts SET uid=nullif(?,0),label=?,public_key=?,home=?,enabled=?
 WHERE name=? AND site_id=? AND coalesce(uid,0)=? AND label=? AND public_key=? AND home=? AND enabled=?`,
			next.UID, next.Label, next.Key, next.Home, next.On, before.Name, before.Site, before.UID, before.Label, before.Key, before.Home, before.On)
		if err = accountChanged(r, err, SFTPChanged); err != nil {
			return err
		}
		return s.journalSFTP(tx, next.Site)
	})
}

// EditSFTP changes what gives no right: the label and the first folder.
func (s *Store) EditSFTP(siteID, name, label, home string) error {
	return s.oneSFTP(siteID, "UPDATE sftp_accounts SET label=?,home=? WHERE name=? AND site_id=?", label, home, name, siteID)
}

// StopSFTP turns an account off.
func (s *Store) StopSFTP(siteID, name string) error {
	return s.oneSFTP(siteID, "UPDATE sftp_accounts SET enabled=0 WHERE name=? AND site_id=?", name, siteID)
}

// RemoveSFTP forgets an account that is off and whose user is gone.
func (s *Store) RemoveSFTP(siteID, name string) error {
	return s.oneSFTP(siteID, "DELETE FROM sftp_accounts WHERE name=? AND site_id=? AND enabled=0", name, siteID)
}

// UsedSFTP keeps the last login of each account.
func (s *Store) UsedSFTP(last map[string]time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for name, at := range last {
		if _, err = tx.Exec("UPDATE sftp_accounts SET last_used=?1 WHERE name=?2 AND coalesce(last_used,'')<?1", at.UTC().Format(time.DateTime), name); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// leaveOutSFTP remembers the accounts that a restored site did not get, because
// another site has their names.
func (s *Store) leaveOutSFTP(tx *sql.Tx, siteID string, names []string) error {
	for _, name := range names {
		if err := change(tx, "INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,?,?,'complete',CURRENT_TIMESTAMP)", uuid.NewString(), sftpLeft+name, siteID); err != nil {
			return err
		}
	}
	return nil
}

// SFTPLeftOut names them until somebody adds an account to the site.
func (s *Store) SFTPLeftOut(siteID string) (out []string, err error) {
	rows, err := s.db.Query("SELECT DISTINCT operation FROM jobs WHERE target=? AND operation GLOB '"+sftpLeft+"*' ORDER BY operation", siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		if name = strings.TrimPrefix(name, sftpLeft); accountName.MatchString(name) {
			out = append(out, name)
		}
	}
	return out, rows.Err()
}

func (s *Store) oneSFTP(siteID, query string, args ...any) error {
	return s.changeSFTP(siteID, func(tx *sql.Tx) error {
		r, err := tx.Exec(query, args...)
		return accountChanged(r, err, SFTPMissing)
	})
}

// changeSFTP runs one short change for a site that is not retired.
func (s *Store) changeSFTP(siteID string, fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = protectionReady(tx); err != nil {
		return err
	}
	var there bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sites WHERE id=? AND domain NOT LIKE '@%')", siteID).Scan(&there); err != nil {
		return err
	}
	if !there {
		return site.ErrMissing
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func accountChanged(r sql.Result, err, refusal error) error {
	if err != nil {
		return err
	}
	if n, e := r.RowsAffected(); e != nil || n != 1 {
		return errors.Join(e, refusal)
	}
	return nil
}

// journalSFTP says that the queued change of this request is saved.
func (s *Store) journalSFTP(tx *sql.Tx, siteID string) error {
	if s.request == "" {
		return nil
	}
	return s.journalSite(tx, siteID, SFTPOperation)
}
