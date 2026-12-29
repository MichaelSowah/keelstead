// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// States of a key. A removed one stays only to keep its fingerprint blocked.
const (
	KeyWaiting = "waiting"
	KeyActive  = "active"
	KeyStopped = "stopped"
	KeyRemoved = "removed"
)

// KeyWentOnline is why Put online stopped a key.
const KeyWentOnline = "went_online"

// The limits of one site, and how long a key waits for its installation.
const (
	MaxWaitingKeys = 5
	MaxActiveKeys  = 10
	keyWaits       = "+24 hours"
)

// CIRefusal is the code of a refusal about a key, for the dashboard and for CI.
type CIRefusal string

const (
	CIStoppedKey  CIRefusal = "stopped_key"
	CIKeyKnown    CIRefusal = "key_known"
	CIKeyMissing  CIRefusal = "key_missing"
	CIKeyNotReady CIRefusal = "key_not_waiting"
	CITooWaiting  CIRefusal = "too_many_waiting"
	CITooActive   CIRefusal = "too_many_keys"
	CIUpgrade     CIRefusal = "upgrade_needed"
	// These stop a command that can change data right before it starts.
	CISwitchedOff   CIRefusal = "commands_off"
	CIBackupMissing CIRefusal = "backup_missing"
	CICopyNotReady  CIRefusal = "copy_not_ready"
	CINoRecord      CIRefusal = "not_found"
)

func (r CIRefusal) Error() string {
	switch r {
	case CIStoppedKey:
		return "this key was stopped"
	case CIKeyKnown:
		return "this key was already used in Keelstead; make a new one"
	case CIKeyMissing:
		return "no such key for this site"
	case CIKeyNotReady:
		return "this key does not wait for its installation, or its 24 hours are over; make a new key in the dashboard"
	case CITooWaiting:
		return fmt.Sprintf("%d keys wait already; discard one", MaxWaitingKeys)
	case CITooActive:
		return fmt.Sprintf("this site has %d active keys already; stop one", MaxActiveKeys)
	case CIUpgrade:
		return fmt.Sprintf("keys in the dashboard need inventory schema %d", CISchemaVersion)
	case CISwitchedOff:
		return "the owner turned off that CI runs commands that can change data"
	case CIBackupMissing:
		return "commands that can change data need a finished backup of this deployment first"
	case CICopyNotReady:
		return "this staging copy is being promoted, restored or deleted, or its records are not complete"
	case CINoRecord:
		return "Keelstead has no record of this site or of this version of it"
	}
	return string(r)
}

// CIKey is one entry of the list. Old means that its line was written by hand
// or before schema 34. Times are in UTC, as SQLite writes them.
type CIKey struct {
	SiteID, Domain, Fingerprint, Name, PublicKey string
	State, Reason                                string
	Old, Installed                               bool
	Ends, LastUse                                string
}

// A key whose 24 hours are over is no longer there. The next change deletes it.
const ciKeyColumns = `SELECT k.site_id,s.domain,k.fingerprint,k.name,k.public_key,k.state,k.reason,k.old,k.installed,COALESCE(k.ends_at,''),COALESCE(k.last_use,'')
 FROM ci_keys k JOIN sites s ON s.id=k.site_id WHERE (k.ends_at IS NULL OR k.ends_at>CURRENT_TIMESTAMP)`

func scanCIKey(row interface{ Scan(...any) error }) (k CIKey, err error) {
	err = row.Scan(&k.SiteID, &k.Domain, &k.Fingerprint, &k.Name, &k.PublicKey, &k.State, &k.Reason, &k.Old, &k.Installed, &k.Ends, &k.LastUse)
	return
}

// CIKeys lists the keys of a site, or of every site without an ID. Removed ones
// are included, since a line in root's file may still name them.
func (s *Store) CIKeys(siteID string) (keys []CIKey, err error) {
	if ready, e := s.CIReady(); e != nil || !ready {
		return nil, e
	}
	err = s.each(ciKeyColumns+" AND (?1='' OR k.site_id=?1) AND s.domain NOT LIKE '@%' ORDER BY s.domain,k.created_at,k.fingerprint", siteID, func(rows *sql.Rows) error {
		k, e := scanCIKey(rows)
		keys = append(keys, k)
		return e
	})
	return
}

// CIKey returns the entry of one key, or CIKeyMissing.
func (s *Store) CIKey(siteID, fingerprint string) (CIKey, error) {
	if ready, err := s.CIReady(); err != nil {
		return CIKey{}, err
	} else if !ready {
		return CIKey{}, CIUpgrade
	}
	k, err := scanCIKey(s.db.QueryRow(ciKeyColumns+" AND k.site_id=? AND k.fingerprint=?", siteID, fingerprint))
	if errors.Is(err, sql.ErrNoRows) {
		err = CIKeyMissing
	}
	return k, err
}

// ListedCIKey reports a key that the dashboard gave to a site, whichever it is
// and whatever became of it. No old line may be made for one.
func (s *Store) ListedCIKey(fingerprint string) (listed bool, err error) {
	if ready, e := s.CIReady(); e != nil || !ready {
		return false, e
	}
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM ci_keys WHERE fingerprint=? AND old=0)", fingerprint).Scan(&listed)
	return
}

// CIOperation is the journal entry of a change that waited in the queue.
const CIOperation = "site.ci"

func (s *Store) journalCI(tx *sql.Tx, siteID string) error {
	if s.request == "" {
		return nil
	}
	return s.journalSite(tx, siteID, CIOperation)
}

func (s *Store) journalSite(tx *sql.Tx, siteID, operation string) error {
	job := uuid.NewString()
	if err := change(tx, "INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?,?,?,'complete',CURRENT_TIMESTAMP)", job, operation, siteID); err != nil {
		return err
	}
	if err := s.linkJob(tx, job); err != nil {
		return err
	}
	if s.claimOperation != nil {
		return s.claimOperation(job)
	}
	return nil
}

// changeCI runs one short change of keys, without a job: it must also work
// while a deployment holds the server.
func (s *Store) changeCI(fn func(*sql.Tx) error) error {
	if ready, err := s.CIReady(); err != nil {
		return err
	} else if !ready {
		return CIUpgrade
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM ci_keys WHERE state='waiting' AND ends_at<=CURRENT_TIMESTAMP"); err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// keyRoom counts the keys of the dashboard. Old ones came without a limit.
func keyRoom(tx *sql.Tx, siteID, state string) error {
	var n int
	if err := tx.QueryRow("SELECT count(*) FROM ci_keys WHERE site_id=? AND state=? AND old=0", siteID, state).Scan(&n); err != nil {
		return err
	}
	if state == KeyWaiting && n >= MaxWaitingKeys {
		return CITooWaiting
	}
	if state == KeyActive && n >= MaxActiveKeys {
		return CITooActive
	}
	return nil
}

// changed reports a refusal if the change found nothing to do.
func changed(result sql.Result, err error, refusal CIRefusal) error {
	if err != nil {
		return err
	}
	if n, e := result.RowsAffected(); e != nil || n == 0 {
		return errors.Join(e, refusal)
	}
	return nil
}

// AddCIKey records the public half of a new key. It opens nothing yet.
func (s *Store) AddCIKey(item site.Site, name, publicKey, fingerprint string) error {
	return s.changeCI(func(tx *sql.Tx) error {
		var known bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM ci_keys WHERE fingerprint=?)", fingerprint).Scan(&known); err != nil {
			return err
		}
		if known {
			return CIKeyKnown
		}
		if err := keyRoom(tx, item.ID, KeyWaiting); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO ci_keys(site_id,fingerprint,name,public_key,state,old,installed,ends_at) VALUES(?,?,?,?,'waiting',0,0,datetime('now',?))",
			item.ID, fingerprint, name, publicKey, keyWaits)
		return err
	})
}

// DiscardCIKey forgets a key that was never installed.
func (s *Store) DiscardCIKey(siteID, fingerprint string) error {
	return s.changeCI(func(tx *sql.Tx) error {
		r, err := tx.Exec("DELETE FROM ci_keys WHERE site_id=? AND fingerprint=? AND state='waiting'", siteID, fingerprint)
		return changed(r, err, CIKeyMissing)
	})
}

// InstallCIKey activates a key after its line is in root's file. If record
// fails, the key goes on waiting.
func (s *Store) InstallCIKey(siteID, fingerprint string, record func() error) error {
	return s.changeCI(func(tx *sql.Tx) error {
		if err := keyRoom(tx, siteID, KeyActive); err != nil {
			return err
		}
		r, err := tx.Exec("UPDATE ci_keys SET state='active',installed=1,ends_at=NULL WHERE site_id=? AND fingerprint=? AND state='waiting'", siteID, fingerprint)
		if err = changed(r, err, CIKeyNotReady); err != nil || record == nil {
			return err
		}
		return record()
	})
}

// StopCIKey blocks a key at once. With line, the caller has found one for a key
// that may have no entry yet.
func (s *Store) StopCIKey(siteID, fingerprint string, line bool) error {
	return s.blockCIKey(siteID, fingerprint, KeyStopped, line)
}

// RemoveCIKey blocks a key for good. Its line is out of root's file, but it may
// come back by hand or with a restored file.
func (s *Store) RemoveCIKey(siteID, fingerprint string, line bool) error {
	return s.blockCIKey(siteID, fingerprint, KeyRemoved, line)
}

func (s *Store) blockCIKey(siteID, fingerprint, state string, line bool) error {
	return s.changeCI(func(tx *sql.Tx) error {
		if line {
			if err := knownCIKey(tx, siteID, fingerprint); err != nil {
				return err
			}
		}
		r, err := tx.Exec(`UPDATE ci_keys SET state=?3,reason=CASE ?3 WHEN 'stopped' THEN reason ELSE '' END,ends_at=NULL
 WHERE site_id=?1 AND fingerprint=?2 AND (?3='removed' OR state IN ('active','stopped'))`, siteID, fingerprint, state)
		return changed(r, err, CIKeyMissing)
	})
}

// knownCIKey gives an old key its entry, when it has none. After a restore it
// is one of a line that is over.
func knownCIKey(tx *sql.Tx, siteID, fingerprint string) error {
	_, err := tx.Exec(`INSERT INTO ci_keys(site_id,fingerprint,name,public_key,state,old,installed)
 VALUES(?1,?2,'','',CASE WHEN EXISTS(SELECT 1 FROM jobs WHERE operation='`+ciEnded+`' AND target=?1) THEN 'removed' ELSE 'active' END,1,1)
 ON CONFLICT(site_id,fingerprint) DO NOTHING`, siteID, fingerprint)
	return err
}

// CILinesEnded reports that a restore ended the earlier lines of a site.
func (s *Store) CILinesEnded(siteID string) (ended bool, err error) {
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM jobs WHERE operation=? AND target=?)", ciEnded, siteID).Scan(&ended)
	return
}

// CILineEnded reports it for a line without an entry in the list.
func (s *Store) CILineEnded(siteID, fingerprint string) (bool, error) {
	ended, err := s.CILinesEnded(siteID)
	if err != nil || !ended {
		return false, err
	}
	var written bool
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM jobs WHERE operation=? AND target=?)", ciWritten, siteID+"/"+fingerprint).Scan(&written)
	return !written, err
}

// WriteCILine lets the line work that root writes for a restored site. Before
// schema 34 only the journal can say so, and the upgrade reads it. If record
// fails, the line opens nothing.
func (s *Store) WriteCILine(siteID, fingerprint string, record func() error) error {
	ready, err := s.CIReady()
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var r sql.Result
	if ready {
		r, err = tx.Exec(`INSERT INTO ci_keys(site_id,fingerprint,name,public_key,state,old,installed) VALUES(?,?,'','','active',1,1)
 ON CONFLICT(site_id,fingerprint) DO NOTHING`, siteID, fingerprint)
	} else {
		r, err = tx.Exec(`INSERT INTO jobs(id,operation,target,step,finished_at) SELECT ?1,?2,?3,'complete',CURRENT_TIMESTAMP
 WHERE NOT EXISTS(SELECT 1 FROM jobs WHERE operation=?2 AND target=?3)`, uuid.NewString(), ciWritten, siteID+"/"+fingerprint)
	}
	if err != nil {
		return err
	}
	if n, e := r.RowsAffected(); e != nil || n == 0 {
		return e
	}
	if err = record(); err != nil {
		return err
	}
	return tx.Commit()
}

// AllowCIKey gives a stopped key its right back. One that was stopped before its
// installation waits again. The caller has checked the password.
func (s *Store) AllowCIKey(siteID, fingerprint string) error {
	return s.changeCI(func(tx *sql.Tx) error {
		var installed, old bool
		err := tx.QueryRow("SELECT installed,old FROM ci_keys WHERE site_id=? AND fingerprint=? AND state='stopped'", siteID, fingerprint).Scan(&installed, &old)
		if errors.Is(err, sql.ErrNoRows) {
			return CIKeyMissing
		}
		if err != nil {
			return err
		}
		state := KeyWaiting
		if installed {
			state = KeyActive
		}
		if !old {
			if err = keyRoom(tx, siteID, state); err != nil {
				return err
			}
		}
		if err = change(tx, "UPDATE ci_keys SET state=?3,reason='',ends_at=CASE ?3 WHEN 'waiting' THEN datetime('now',?4) END WHERE site_id=?1 AND fingerprint=?2",
			siteID, fingerprint, state, keyWaits); err != nil {
			return err
		}
		return s.journalCI(tx, siteID)
	})
}

// useCIKey records a deployment by a key and refuses one that may not deploy.
// The host has already found the active entry of a new line. An old line can
// arrive without one, and then gets it.
func useCIKey(tx *sql.Tx, siteID, actor string) error {
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v < CISchemaVersion || !site.Fingerprint(actor) {
		return err
	}
	if err := knownCIKey(tx, siteID, actor); err != nil {
		return err
	}
	r, err := tx.Exec("UPDATE ci_keys SET last_use=CURRENT_TIMESTAMP WHERE site_id=? AND fingerprint=? AND state='active'", siteID, actor)
	return changed(r, err, CIStoppedKey)
}

// keyStillWorks refuses to put a version online whose key was stopped since. The
// transaction has written already, so a stop comes either before this question,
// or after the version is online. A job of the dashboard is the decision of its
// owner, also about a version that CI left behind.
func keyStillWorks(tx *sql.Tx, job, candidateID string) error {
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v < CISchemaVersion {
		return err
	}
	var stopped bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM ci_requests q JOIN candidates c ON c.job_id=q.job_id
 JOIN ci_keys k ON k.site_id=c.site_id AND k.fingerprint=q.actor WHERE q.job_id=?2 AND k.state<>'active')
 AND NOT EXISTS(SELECT 1 FROM jobs WHERE id=?1 AND request_id IS NOT NULL AND request_id NOT IN (SELECT id FROM ci_files))`, job, candidateID).Scan(&stopped)
	if err == nil && stopped {
		err = CIStoppedKey
	}
	return err
}

// mayRunCommand asks what a job of CI needs before a command that can change
// data, in the transaction that records its start: an active key, the switch of the
// owner, and a backup of this deployment. Only a staging copy goes without one. What the site is comes
// from its record at this moment, never from the request or the review. The
// transaction has written already.
func (s *Store) mayRunCommand(tx *sql.Tx, version string) error {
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v < CISchemaVersion || s.request == "" {
		return err
	}
	var siteID, name string
	var works, own, allowed bool
	err := tx.QueryRow(`SELECT f.site_id,EXISTS(SELECT 1 FROM ci_keys k WHERE k.site_id=f.site_id AND k.fingerprint=f.fingerprint AND k.state='active'),
 EXISTS(SELECT 1 FROM release_commands r WHERE r.version=? AND r.site_id=f.site_id),
 EXISTS(SELECT 1 FROM ci_commands c WHERE c.site_id=f.site_id AND c.allowed=1) FROM ci_files f WHERE f.id=?`, version, s.request).Scan(&siteID, &works, &own, &allowed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // Not a job of CI.
	}
	if err != nil {
		return err
	}
	if !works {
		return CIStoppedKey
	}
	if !own {
		return CINoRecord
	}
	if !allowed {
		return CISwitchedOff
	}
	err = tx.QueryRow("SELECT name FROM environments WHERE id=?", siteID).Scan(&name)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return CINoRecord
	case err != nil:
		return err
	case name == "staging":
		return copyReady(tx, siteID, s.request)
	}
	var saved bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM planned_changes c JOIN planned_stages p ON p.change_id=c.id
 WHERE c.id=? AND c.site_id=? AND p.stage='backup' AND p.state='done')`, s.request, siteID).Scan(&saved)
	if err == nil && !saved {
		err = CIBackupMissing
	}
	return err
}

// CopyReady refuses a site whose commands may not run without a backup now.
func (s *Store) CopyReady(siteID string) error { return copyReady(s.db, siteID, s.request) }

// copyReady is true only for a staging copy that is nothing else at the moment:
// not deleted, restored or on its way into production, and with its whole
// database. A request that began and has no end counts too, after a crash.
func copyReady(q interface{ QueryRow(string, ...any) *sql.Row }, siteID, request string) error {
	var ready bool
	err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM environments e JOIN sites s ON s.id=e.id
 JOIN clone_baselines b ON b.job_id=e.baseline_id AND b.production_id=e.application_id AND b.retired=0
 JOIN environments p ON p.id=e.application_id AND p.name='production' AND p.retired=0
 WHERE e.id=?1 AND e.name='staging' AND e.retired=0 AND s.domain NOT LIKE '@%'
 AND NOT EXISTS(SELECT 1 FROM restored_sites r WHERE r.site_id IN (e.id,p.id))
 AND NOT EXISTS(SELECT 1 FROM (SELECT id,site_id FROM databases UNION ALL SELECT id,site_id FROM further_databases) d JOIN jobs j ON j.id=d.id
  WHERE d.site_id=e.id AND j.step<>'complete')
 AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.operation='site.delete' AND j.finished_at IS NULL AND j.target IN (e.id,p.id))
 AND NOT EXISTS(SELECT 1 FROM request_journal r WHERE r.state='started' AND r.id<>?2 AND r.target IN (e.id,p.id)
  AND r.operation IN ('promote','stage-promote','retire','stage-retire','stage-create','stage-seed'))
 AND NOT EXISTS(SELECT 1 FROM promotions x JOIN jobs j ON j.id=x.candidate_id WHERE x.stage_id=e.id AND j.step NOT IN ('failed','discarded')
  AND NOT EXISTS(SELECT 1 FROM route_changes r WHERE r.candidate_id=x.candidate_id AND r.committed=1)))`, siteID, request).Scan(&ready)
	if err == nil && !ready {
		err = CICopyNotReady
	}
	return err
}

// stopPrivateKeys ends the keys that were made while only the owner saw the
// site, in the transaction that opens it to everyone. An old line names what
// visitors see itself, so one for a site that was never online may put it there.
func stopPrivateKeys(tx *sql.Tx, p Change, siteID string) error {
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v < CISchemaVersion || p.Mode != "public" {
		return err
	}
	var before string
	err := tx.QueryRow("SELECT mode FROM route_changes WHERE site_id=? AND revision=? AND committed=1", siteID, p.Revision-1).Scan(&before)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if before == "public" {
		return nil
	}
	_, err = tx.Exec("UPDATE ci_keys SET state='stopped',reason='went_online',ends_at=NULL WHERE site_id=? AND state IN ('waiting','active') AND (old=0 OR ?='local')", siteID, before)
	return err
}

// CICommands reports whether CI may run the saved commands of a site.
func (s *Store) CICommands(siteID string) (allowed bool, err error) {
	if ready, e := s.CIReady(); e != nil || !ready {
		return false, e
	}
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM ci_commands WHERE site_id=? AND allowed=1)", siteID).Scan(&allowed)
	return
}

// SetCICommands changes that. The caller has checked the password for on.
func (s *Store) SetCICommands(siteID string, on bool) error {
	return s.changeCI(func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO ci_commands(site_id,allowed) VALUES(?,?) ON CONFLICT(site_id) DO UPDATE SET allowed=excluded.allowed", siteID, on)
		if err != nil {
			return err
		}
		return s.journalCI(tx, siteID)
	})
}

// CIAddress is what GitHub uses to reach this server. It is empty until
// somebody saved one.
func (s *Store) CIAddress() (host string, port int, err error) {
	if ready, e := s.CIReady(); e != nil || !ready {
		return "", 0, e
	}
	err = s.db.QueryRow("SELECT host,port FROM ci_address").Scan(&host, &port)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

func (s *Store) SetCIAddress(host string, port int) error {
	return s.changeCI(func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO ci_address(singleton,host,port) VALUES(1,?,?) ON CONFLICT(singleton) DO UPDATE SET host=excluded.host,port=excluded.port", host, port)
		return err
	})
}
