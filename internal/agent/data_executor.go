// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Only enable verbs with an installed host implementation. Unlike runOne,
// leave a waiter cancellable in queued until the host has the writer and
// validates the review. Poll in bounded attempts so pause, stop, withdraw
// and earlier holds cannot leave a ticket behind.
func (q *Queue) dataCandidate(ctx context.Context, reserved map[string]string) (Job, Request, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopping || q.paused || q.reason != "" {
		return Job{}, Request{}, sql.ErrNoRows
	}
	busy, _ := json.Marshal(reserved)
	var id string
	err := q.store.db.QueryRowContext(ctx, dispatchSQL+`SELECT id FROM candidates
 WHERE operation='database-create' AND executor IS NULL AND earlier IS NULL AND reserved IS NULL AND hold IS NULL
 ORDER BY position LIMIT 1`, string(busy)).Scan(&id)
	if err != nil {
		return Job{}, Request{}, err
	}
	j, err := q.store.lookup(id)
	if err != nil {
		return Job{}, Request{}, err
	}
	r, err := q.store.load(&j)
	if err != nil || j.Version != Version {
		result := Result{Review, "version or sealed request mismatch"}
		if errors.Is(err, errAction) {
			result = Result{Failed, "authorization expired"}
		}
		return Job{}, Request{}, q.store.finish(id, result)
	}
	return j, r, nil
}

func (q *Queue) runData(ctx context.Context) (bool, error) {
	j, r, err := q.dataCandidate(ctx, q.reservations())
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil || j.ID == "" {
		return false, err
	}
	wait, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var claimed bool
	var claimErr error
	result := q.host.Execute(wait, j, r, func() bool {
		q.mu.Lock()
		defer q.mu.Unlock()
		if claimed || q.paused || q.stopping || q.reason != "" || wait.Err() != nil {
			return false
		}
		// Recheck holds that a different lane may have created during
		// writer admission. The host already owns the physical reservation.
		var eligible bool
		claimErr = q.store.db.QueryRowContext(wait, dispatchSQL+`SELECT EXISTS(SELECT 1 FROM candidates WHERE id=? AND hold IS NULL AND earlier IS NULL AND executor IS NULL)`, "{}", j.ID).Scan(&eligible)
		if claimErr == nil && eligible {
			claimed, claimErr = q.store.claimData(wait, j.ID, j.Operation)
		}
		return claimed
	})
	q.mu.Lock()
	defer q.mu.Unlock()
	if claimErr != nil && !errors.Is(claimErr, context.DeadlineExceeded) && !errors.Is(claimErr, context.Canceled) {
		return false, claimErr
	}
	if !claimed {
		if claimErr != nil || wait.Err() != nil || result.State == "waiting" || result.State == Blocked || q.paused || q.stopping || q.reason != "" {
			return false, nil
		}
		if result.State != Failed {
			return false, nil
		}
	} else if result.State != Success && result.State != Failed && result.State != Review {
		result = Result{Review, "interrupted background job"}
	}
	q.notify()
	return true, q.store.finish(j.ID, result)
}

func (q *Queue) dataLoop(ctx context.Context) error {
	for ctx.Err() == nil {
		did, e := q.runData(ctx)
		if e != nil && ctx.Err() == nil {
			return e
		}
		if !did {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(150 * time.Millisecond):
			}
		}
	}
	return nil
}
