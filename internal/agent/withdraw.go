// SPDX-License-Identifier: AGPL-3.0-only
package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
)

const ownedRequest = `actor<>'local-root' AND EXISTS(
SELECT 1 FROM operator o JOIN (
 SELECT actor,generation,job,fingerprint,state FROM api_actions
 UNION ALL SELECT actor,generation,job,fingerprint,state FROM api_backups
) x ON x.generation=o.generation AND x.actor=o.id
WHERE o.enabled=1 AND x.job=requests.id AND requests.actor=x.actor AND x.state=requests.state AND x.fingerprint=requests.fingerprint)`
const withdrawable = `state IN ('queued','waiting') AND NOT EXISTS(SELECT 1 FROM dispatch_block WHERE request_id=requests.id) AND started='' AND finished='' AND ` + ownedRequest

var errClaimed = errors.New("job already claimed")

func (a *authenticator) cancelJob(ctx context.Context, r management.Request) (management.Response, error) {
	var empty management.Response
	d := digest(r.Session)
	actor, _, err := a.authenticated(ctx, d, true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	if !backup.ValidID(r.Target) || r.Key != "" || len(r.Body) > 0 || r.Cursor != "" || r.Revision != nil || len(r.Password) > 0 {
		return a.deny(ctx, "invalid"), nil
	}
	q := a.queue
	if !q.lockForRead(ctx) {
		return empty, errors.New("dispatcher busy")
	}
	defer q.mu.Unlock()
	j, e := q.store.lookup(r.Target)
	if errors.Is(e, sql.ErrNoRows) || e == nil && j.Actor != actor {
		return a.deny(ctx, "not_found"), nil
	}
	if e != nil {
		return empty, e
	}
	ok := management.Response{Code: "job_cancelled"}
	if j.State == Cancelled && j.Result == "cancelled before execution" {
		var replay bool
		if e = q.store.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM requests WHERE id=? AND `+ownedRequest+`)`, j.ID).Scan(&replay); e != nil {
			return empty, e
		}
		if replay {
			return ok, nil
		}
	}
	if j.State != "queued" && j.State != "waiting" {
		return a.deny(ctx, "conflict"), nil
	}
	_, err = q.withdraw(j, func() error {
		t := a.now().Unix()
		// Not with ctx, which can end after the change is saved. The rest of
		// the withdrawal would then be missing.
		changed, e := changed(q.store.db.Exec(`UPDATE requests SET state='cancelled',step='done',result='cancelled before execution',finished=?,payload=NULL
 WHERE id=? AND actor=? AND EXISTS(SELECT 1 FROM sessions WHERE digest=? AND issued>? AND seen>?) AND `+withdrawable, now(), j.ID, actor, d[:], t-int64(maxLife.Seconds()), t-int64(idleLife.Seconds())))
		if e != nil {
			return e
		}
		if !changed {
			return errClaimed
		}
		return nil
	})
	if errors.Is(err, errClaimed) {
		return a.deny(ctx, "conflict"), nil
	}
	return ok, err
}
