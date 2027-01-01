// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"errors"
	"github.com/keelstead/keelstead/internal/management"
	"time"
)

// ArchiveWork owns only archive pins, never an inventory writer or slot.
type ArchiveWork interface {
	Run(context.Context, func() bool) Result
	Close()
}
type timerHost interface {
	TimerAction(context.Context, Job, Request, func() bool, bool) Result
}
type archiveHost interface {
	ArchiveAction(context.Context, Job, Request, func() bool) (Result, ArchiveWork)
	RecoverArchive(Job, Request) Result
}
type transfer struct {
	id       string
	deadline time.Time
	work     ArchiveWork
}

func (q *Queue) runArchive(t transfer) Result {
	defer t.work.Close()
	ctx, cancel := context.WithDeadline(context.Background(), t.deadline)
	defer cancel()
	return t.work.Run(ctx, func() bool { return q.store.allowSend(ctx, t.id) })
}

// Only the I/O executor consumes handoffs. The two-action limit bounds
// this list, with one pin per surviving archive. No second capture.
func (q *Queue) resumeTransfer() (bool, error) {
	q.mu.Lock()
	if q.stopping || len(q.transfers) == 0 {
		q.mu.Unlock()
		return false, nil
	}
	t := q.transfers[0]
	ok, e := q.store.claimTransfer(context.Background(), t.id)
	if e != nil {
		q.mu.Unlock()
		return false, e
	}
	q.transfers = q.transfers[1:]
	q.mu.Unlock()
	result := Result{Failed, CopyFailed}
	if ok {
		result = q.runArchive(t)
	} else {
		t.work.Close()
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return true, q.store.finish(t.id, result)
}

// Only enable verbs with an installed host implementation. Unlike runOne,
// leave a waiter cancellable in queued until the host has the writer and
// validates the review. Poll in bounded attempts so pause, stop, withdraw
// and earlier holds cannot leave a ticket behind.
func (q *Queue) dataCandidate(ctx context.Context, state blockers, lane string) (Job, Request, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopping || q.paused || q.reason != "" {
		return Job{}, Request{}, sql.ErrNoRows
	}
	var id string
	verbs := ioOps
	switch lane {
	case "capture":
		verbs = captureOps
	case "update":
		verbs = updateOps
	}
	err := q.store.db.QueryRowContext(ctx, dispatchSQL+`SELECT id FROM candidates
 WHERE operation IN (`+verbs+`) AND executor IS NULL AND earlier IS NULL AND reserved IS NULL AND hold IS NULL
 ORDER BY position LIMIT 1`, state.json()).Scan(&id)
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
	return q.runLane(ctx, "io")
}
func (q *Queue) runLane(ctx context.Context, lane string) (bool, error) {
	capture := lane == "capture"
	if lane == "io" {
		if did, e := q.resumeTransfer(); did || e != nil {
			return did, e
		}
	}
	seen := q.blockers()
	j, r, err := q.dataCandidate(ctx, seen, lane)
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
	var deadline time.Time
	claim := func() bool {
		q.mu.Lock()
		defer q.mu.Unlock()
		if claimed || q.paused || q.stopping || q.reason != "" || wait.Err() != nil {
			return false
		}
		// Recheck holds that a different lane may have created during
		// writer admission. The host already owns the physical reservation.
		var eligible bool
		claimErr = q.store.db.QueryRowContext(wait, dispatchSQL+`SELECT EXISTS(SELECT 1 FROM candidates WHERE id=? AND hold IS NULL AND earlier IS NULL AND executor IS NULL)`, blockers{Open: seen.Open}.json(), j.ID).Scan(&eligible)
		if claimErr == nil && eligible {
			// Not with wait: SQLite can save a change and still report that the
			// context ended. Nobody would work on a job claimed that way.
			claimed, claimErr = q.store.claimData(context.Background(), j.ID, j.Operation)
		}
		if claimed {
			limit := 6 * time.Hour
			if j.Operation == "site-verify" || j.Operation == "host-verify" {
				limit = time.Hour
			}
			deadline = time.Now().Add(limit)
		}
		return claimed
	}
	var result Result
	if management.BackupAction(j.Operation) {
		h, ok := q.host.(archiveHost)
		if !ok {
			return false, errors.New("missing archive executor")
		}
		var work ArchiveWork
		result, work = h.ArchiveAction(wait, j, r, claim)
		if work != nil {
			if !claimed {
				work.Close()
				return false, errAction
			}
			t := transfer{j.ID, deadline, work}
			if capture {
				q.mu.Lock()
				defer q.mu.Unlock()
				ok, e := q.store.published(context.Background(), j.ID)
				if !ok || e != nil {
					work.Close()
					return false, errors.Join(e, errAction)
				}
				q.transfers = append(q.transfers, t)
				q.notify()
				return true, nil
			}
			result = q.runArchive(t)
		}
	} else if management.ScheduleAction(j.Operation) {
		h, ok := q.host.(timerHost)
		if !ok {
			return false, errors.New("missing timer executor")
		}
		result = h.TimerAction(wait, j, r, claim, false)
	} else {
		result = q.host.Execute(wait, j, r, claim)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if claimErr != nil && !errors.Is(claimErr, context.DeadlineExceeded) && !errors.Is(claimErr, context.Canceled) && !locked(claimErr) {
		return false, claimErr
	}
	if !claimed {
		if claimErr != nil || wait.Err() != nil || result.State == "waiting" || result.State == Blocked || q.paused || q.stopping || q.reason != "" {
			return false, nil
		}
		if result.State != Failed {
			return false, nil
		}
	} else if result.State != Cancelled && result.State != Success && result.State != Failed && result.State != Review && (lane != "update" || result.State != Switched) {
		result = Result{Review, "interrupted background job"}
	}
	q.notify()
	return true, q.store.finish(j.ID, result)
}

func (q *Queue) dataLoop(ctx context.Context, lane string) error {
	for ctx.Err() == nil {
		did, e := q.runLane(ctx, lane)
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

// CopyFailed is the result of a copy that did not reach its destination. The
// attempt of the backup has the reason.
const CopyFailed = "copy_failed"
