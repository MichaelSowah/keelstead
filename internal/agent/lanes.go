// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Queue 6 indexes only waiting and running. A background claim is
// irreversible. Phase changes never requeue a published capture.
const (
	background       = "background"
	claimedValues    = "'running','" + background + "'"
	activeValues     = "'queued','waiting'," + claimedValues
	activeStates     = "(" + activeValues + ")"
	unfinishedStates = "(" + activeValues + ",'incompatible')"
	claimedStates    = "(" + claimedValues + ")"
	indexedStates    = "('waiting','running')"
	captureOps       = "'host-backup','site-backup-offsite'"
	archiveOps       = "'site-verify','host-verify','site-push','host-push'"
	mutationOps      = "'database-create','database-user-add','database-user-password','database-user-remove','site-schedule','host-schedule','site-unschedule','host-unschedule','stage-copy-uploads'"
	ioOps            = archiveOps + "," + mutationOps
	retireOps        = "'retire','stage-retire'"
	longOps          = captureOps + "," + ioOps
	// A joined update holds its site between stages, not the executor, so a
	// rollback of any other site never waits for all of it. So does a setup.
	updateOps   = "'update','setup','setup-continue'"
	newSiteOps  = "'register','setup'"
	variableOps = "'env-set','env-unset'"
	// Work that puts a version online or takes one away. A changed variable
	// waits for it.
	deploymentOps = "'deploy','launch','update','activate','discard','rollback','publish','setup-continue','promote','domain-main','runtime'," +
		"'stage-runtime','stage-launch','stage-root','stage-activate','stage-discard','stage-promote'"
	backgroundOps = longOps + "," + updateOps
	captureBusy   = `EXISTS(SELECT 1 FROM requests WHERE
 (operation='backup' AND state IN ` + indexedStates + `) OR (state='background' AND step='capture'))`
	updateBusy     = `EXISTS(SELECT 1 FROM requests WHERE state='background' AND step='update')`
	ioBusy         = `EXISTS(SELECT 1 FROM requests WHERE state='background' AND step IN ('io','transfer'))`
	authorizedData = `actor<>'local-root' AND finished='' AND payload IS NOT NULL AND EXISTS(
 SELECT 1 FROM api_actions a WHERE a.job=requests.id AND a.actor=requests.actor AND a.operation=requests.operation
 AND a.fingerprint=requests.fingerprint AND a.state=requests.state AND ` + allowedActor + `)`
	// A job needs the account that asked for it, unchanged since then. Every
	// change of an account moves its generation. What already ran at that moment
	// is in finishing and may end, unless root closed the dashboard or ended all
	// sessions. CI has no account. Its key is asked by the host, again and again.
	// The host asks for its own jobs whether they are still wanted.
	allowedActor = `(a.actor IN ('` + CIActor + `','` + OwnActor + `') OR EXISTS(SELECT 1 FROM active_accounts o WHERE o.id=a.actor AND o.generation=a.generation)
 OR EXISTS(SELECT 1 FROM finishing f JOIN access ON access.enabled=1 WHERE f.job=a.job))`
	claimAllowed = `(SELECT paused=0 FROM control WHERE singleton=1) AND NOT EXISTS(SELECT 1 FROM dispatch_block)`
)

func dataPhase(op string) string {
	if !verbPattern.MatchString(op) {
		return ""
	}
	if strings.Contains(captureOps, "'"+op+"'") {
		return "capture"
	}
	if strings.Contains(ioOps, "'"+op+"'") {
		return "io"
	}
	return ""
}

// claimPhase is the first step of any job that runs in the background.
func claimPhase(op string) string {
	if verbPattern.MatchString(op) && strings.Contains(updateOps, "'"+op+"'") {
		return "update"
	}
	return dataPhase(op)
}

// Same rules for dispatch and the conditional writer transition. The
// ordinary backup also takes the capture lane, starting at waiting.
const claimWaiting = `UPDATE requests SET state='waiting',step='host writer' WHERE id=? AND state='queued'
 AND operation NOT IN (` + backgroundOps + `) AND (operation<>'backup' OR NOT ` + captureBusy + `)`

func changed(r sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n == 1, err
}

// locked says that another program used the queue for too long. SQLite has
// then taken the change back, so it can be tried again.
func locked(err error) bool {
	var e *sqlite.Error
	return errors.As(err, &e) && e.Code()&0xff == sqlite3.SQLITE_BUSY
}

// The caller holds the admission lock and has revalidated the signed
// request, scope and reservations. No side effect may precede this update.
func (s *store) claimData(ctx context.Context, id, op string) (bool, error) {
	phase := claimPhase(op)
	if phase == "" {
		return false, errAction
	}
	return changed(s.db.ExecContext(ctx, `UPDATE requests SET state='background',step=?1,started=?2
 WHERE id=?3 AND operation=?4 AND version=?5 AND state='queued' AND started='' AND `+claimAllowed+`
 AND `+authorizedData+` AND ((?1='capture' AND NOT `+captureBusy+`) OR (?1='io' AND NOT `+ioBusy+`) OR (?1='update' AND NOT `+updateBusy+`))`, phase, now(), id, op, Version))
}

// Only after local publication. This releases capture even with all I/O
// occupied. Keep the same ID, started time and sealed request.
func (s *store) published(ctx context.Context, id string) (bool, error) {
	return changed(s.db.ExecContext(ctx, `UPDATE requests SET step='await-transfer' WHERE id=? AND state='background'
 AND operation IN (`+captureOps+`) AND step='capture' AND finished=''`, id))
}

func (s *store) claimTransfer(ctx context.Context, id string) (bool, error) {
	return changed(s.db.ExecContext(ctx, `UPDATE requests SET step='transfer' WHERE id=? AND state='background'
 AND operation IN (`+captureOps+`) AND step='await-transfer' AND `+authorizedData+` AND NOT `+ioBusy, id))
}

// Recheck immediately before sending, including after a wait for I/O.
func (s *store) allowSend(ctx context.Context, id string) bool {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM requests WHERE id=? AND state='background'
 AND ((operation IN ('host-push','site-push') AND step='io') OR (operation IN (`+captureOps+`) AND step='transfer'))
 AND `+authorizedData+`)`, id).Scan(&ok)
	return err == nil && ok
}

func (s *store) backgroundIDs() ([]string, error) {
	rows, e := s.db.Query("SELECT id FROM requests WHERE state='background' ORDER BY rowid")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			return nil, e
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// heldSQL selects the changed variables that wait for a deployment of their
// site: an earlier request, or a private release that is still open. The
// parameter holds the environments with an open release as a JSON object.
// Nothing else ever waits for such a change, least of all what ends it.
func heldSQL(open string) string {
	return `(operation IN (` + variableOps + `) AND state='queued' AND (
 EXISTS(SELECT 1 FROM json_each(` + open + `) o WHERE o.key=json_extract(requests.binding,'$.Environment'))
 OR EXISTS(SELECT 1 FROM requests d WHERE d.rowid<requests.rowid AND d.state IN ` + unfinishedStates + ` AND d.operation IN (` + deploymentOps + `)
 AND json_extract(d.binding,'$.Environment')=json_extract(requests.binding,'$.Environment'))))`
}
