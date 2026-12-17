// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
)

type Queue struct {
	mu                sync.Mutex
	store             *store
	host              Backend
	active            *Job
	priority, parked  RollbackTicket
	parkedID          string
	cancel            context.CancelFunc
	paused, stopping  bool
	blockedID, reason string
	wake              chan struct{}
}

// The caller holds the singleton agent lock until Close.
func Open(path string, key []byte, host Backend) (*Queue, error) {
	s, err := open(path, key)
	if err != nil {
		return nil, err
	}
	q := &Queue{store: s, host: host, wake: make(chan struct{}, 1)}
	if err = q.recover(); err != nil {
		s.db.Close()
		return nil, err
	}
	return q, nil
}
func (q *Queue) Close() error {
	q.releaseParked()
	q.releasePriority()
	return q.store.db.Close()
}
func (q *Queue) releaseParked() {
	if q.parked != nil {
		q.parked.Close()
		q.parked, q.parkedID = nil, ""
	}
}

func (q *Queue) releasePriority() {
	if q.priority != nil {
		q.priority.Close()
		q.priority = nil
	}
}

func (q *Queue) recover() error {
	s := q.store
	if err := s.db.QueryRow("SELECT paused FROM control").Scan(&q.paused); err != nil {
		return err
	}
	if err := s.db.QueryRow("SELECT request_id,reason FROM dispatch_block").Scan(&q.blockedID, &q.reason); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// A waiter has never passed the running commit below. Running jobs are
	// never replayed, even if the inventory transaction never began.
	if _, err := s.db.Exec("UPDATE requests SET state='queued',step='dispatch' WHERE state='waiting'"); err != nil {
		return err
	}
	// Unstarted work from other builds stays visible and cancellable.
	if _, err := s.db.Exec("UPDATE requests SET state='incompatible',step='cancel and resubmit after review' WHERE state='queued' AND version<>?", Version); err != nil {
		return err
	}

	var id string
	err := s.db.QueryRow("SELECT id FROM requests WHERE state='running'").Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	job, err := s.lookup(id)
	if err != nil {
		return err
	}
	return q.store.finish(id, q.host.Recover(job))
}

// A terminal state creates its hold atomically through the review_holds view.
func (q *Queue) acknowledge(id string, afterRestore bool) (Job, error) {
	j, err := q.lookup(id)
	if err != nil {
		return Job{}, err
	}
	if j.State != Review && j.State != Switched {
		return Job{}, errors.New("request has no review hold")
	}
	// Holds are terminal. No more operations can be appended to this request.
	// Keep inventory I/O outside the dispatch mutex.
	check := q.host.CanAcknowledge
	if afterRestore {
		check = q.host.CanAcknowledgeRestored
	}
	if err = check(j); err != nil {
		return Job{}, err
	}

	_, err = q.store.db.Exec("INSERT OR IGNORE INTO acknowledgements VALUES(?,?)", id, now())
	if err == nil {
		q.notify()
	}
	return j, err
}

func (q *Queue) rollbackAllowed(r Request) error {
	if r.Operation == "rollback" && q.reason != "" {
		return errors.New("dispatch blocked, check agent status")
	}
	if r.Operation == "rollback" && q.paused {
		return fmt.Errorf("agent paused. Inspect pending work before running keelstead site rollback %s --expected-revision=%d", r.Domain, r.ExpectedRevision)
	}
	return nil
}

func (q *Queue) notify() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *Queue) Submit(r Request) (Job, error) {
	if err := r.Validate(); err != nil {
		return Job{}, err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return Job{}, err
	}
	defer clear(data)
	if len(data) > MaxInput {
		return Job{}, errors.New("request too large")
	}
	// Resolve IDs outside the scheduler mutex. Never block stop, cancellation
	// or the running job's commit behind a read of the inventory.
	found, err := q.store.matching(r.ID, data)
	if err != nil {
		return Job{}, err
	}
	if found {
		return q.store.lookup(r.ID)
	}
	prior, err := q.host.Prior(r, q.store.mac("input", data))
	if err != nil {
		return Job{}, err
	}
	if prior.ID != "" {
		q.mu.Lock()
		defer q.mu.Unlock()
		if err = q.store.remember(prior, data); err != nil {
			return Job{}, err
		}
		return q.store.lookup(r.ID)
	}
	q.mu.Lock()
	err = q.rollbackAllowed(r)
	var backupID string
	if q.active != nil && q.active.Operation == "backup" && q.active.State == "running" {
		backupID = q.active.ID
	}
	q.mu.Unlock()
	if err != nil {
		return Job{}, err
	}
	binding, err := q.host.Bind(r)
	if err != nil {
		return Job{}, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopping {
		return Job{}, errors.New("agent stopping")
	}
	if ok, e := q.store.matching(r.ID, data); e != nil {
		return Job{}, e
	} else if ok {
		return q.store.lookup(r.ID)
	}
	if err = q.rollbackAllowed(r); err != nil {
		return Job{}, err
	}
	reserved := false
	if r.Operation == "rollback" && q.priority == nil {
		q.priority, err = q.host.ReserveRollback()
		if err != nil {
			return Job{}, err
		}
		reserved = true
	}
	if err = q.store.insert(r, binding, data); err != nil {
		if reserved {
			q.releasePriority()
		}
		return Job{}, err
	}
	if r.Operation == "rollback" && q.active != nil && (q.active.State == "waiting" && q.active.Priority == 0 || q.active.ID == backupID) {
		q.cancel()
	}
	q.notify()
	return q.store.lookup(r.ID)
}

func (q *Queue) Cancel(id string) (Job, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	j, err := q.store.lookup(id)
	if err != nil {
		return Job{}, err
	}
	if j.Finished != "" {
		return j, nil
	}
	if j.State == "running" {
		if j.Operation != "backup" || q.active == nil || q.active.ID != id {
			return j, errors.New("cannot cancel a running change")
		}
		q.cancel()
		j.Step = "cancellation requested"
		return j, nil
	}
	if err = q.store.finish(id, Result{Cancelled, "cancelled before execution"}); err != nil {
		return j, err
	}
	if q.active != nil && q.active.ID == id {
		q.cancel()
	}
	if id == q.parkedID {
		q.releaseParked()
	}
	if j.Operation == "rollback" && q.priority != nil {
		var pending bool
		err = q.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM requests WHERE state='queued' AND operation='rollback')").Scan(&pending)
		if err != nil || !pending {
			q.releasePriority()
		}
		if err != nil {
			return j, err
		}
	}
	return q.store.lookup(id)
}

type Hold struct{ ID, Domain, Environment, StageID string }

type Status struct {
	BlockedID, BlockReason string
	Paused, Stopping       bool
	Holds                  []Hold
	Active                 *Job
	Queued                 int
	Incompatible           int
	OldestIncompatible     string
}

func (q *Queue) status() (Status, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	s := Status{Paused: q.paused, Stopping: q.stopping, BlockedID: q.blockedID, BlockReason: q.reason}
	if q.active != nil {
		j := *q.active
		s.Active = &j
	}
	err := q.store.db.QueryRow("SELECT count(*) FROM requests WHERE state='queued'").Scan(&s.Queued)
	if err != nil {
		return s, err
	}
	if err = q.store.db.QueryRow(`SELECT count(*),coalesce((SELECT id FROM requests WHERE state='incompatible' ORDER BY rowid LIMIT 1),'') FROM requests WHERE state='incompatible'`).Scan(&s.Incompatible, &s.OldestIncompatible); err != nil {
		return s, err
	}
	rows, err := q.store.db.Query("SELECT id,domain,environment,stage FROM review_holds ORDER BY id")
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		var h Hold
		if err := rows.Scan(&h.ID, &h.Domain, &h.Environment, &h.StageID); err != nil {
			return s, err
		}
		s.Holds = append(s.Holds, h)
	}
	return s, rows.Err()
}
func (q *Queue) pause(paused bool) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopping {
		return errors.New("agent stopping")
	}
	if _, err := q.store.db.Exec("UPDATE control SET paused=?", paused); err != nil {
		return err
	}
	q.paused = paused
	if paused {
		q.releaseParked()
		q.releasePriority()
	}
	if !paused {
		if _, err := q.store.db.Exec("DELETE FROM dispatch_block"); err != nil {
			return err
		}
		q.blockedID, q.reason = "", ""
	}
	if paused && q.active != nil && q.active.State == "waiting" {
		q.cancel()
	}
	q.notify()
	return nil
}
func (q *Queue) stop() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.stopping = true
	q.releaseParked()
	q.releasePriority()
	if q.active != nil && q.active.State == "waiting" {
		q.cancel()
	}
	q.notify()
}

// Only the dispatcher calls runOne. The mutex serializes admission with
// pause, priority and cancellation, and is released for all host operations.
func (q *Queue) runOne() (bool, error) {
	q.mu.Lock()
	if q.stopping || q.paused || q.reason != "" {
		q.mu.Unlock()
		return false, nil
	}
	s := q.store
	j, err := s.next()
	if err != nil || j.Operation != "rollback" && j.ID != q.parkedID {
		q.releaseParked()
	}
	if err != nil || j.Operation != "rollback" {
		q.releasePriority()
	}
	if err != nil {
		q.mu.Unlock()
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	req, err := s.load(&j)
	if err != nil || j.Version != Version {
		q.releaseParked()
		q.releasePriority()
		err = q.store.finish(j.ID, Result{Review, "version or sealed request mismatch"})
		q.mu.Unlock()
		return true, err
	}
	if _, err = s.db.Exec("UPDATE requests SET state='waiting',step='host writer' WHERE id=?", j.ID); err != nil {
		q.mu.Unlock()
		return false, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if q.priority != nil {
		ctx = q.priority.Attach(ctx)
		defer q.priority.Close()
		q.priority = nil
	}
	if j.ID == q.parkedID {
		parked := q.parked
		ctx = parked.Attach(ctx)
		defer func() {
			q.mu.Lock()
			defer q.mu.Unlock()
			if q.parked != parked {
				parked.Close()
			}
		}()
		q.parked, q.parkedID = nil, ""
	}
	ctx = context.WithValue(ctx, parkKey{}, func(ticket RollbackTicket) bool {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.priority == nil || j.Priority != 0 || j.State != "waiting" || q.paused || q.stopping {
			return false
		}
		current, err := s.lookup(j.ID)
		if err != nil || current.State != "waiting" {
			return false
		}
		q.parked, q.parkedID = ticket, j.ID
		return true
	})
	j.State, j.Step = "waiting", "host writer"
	q.active, q.cancel = &j, cancel
	q.mu.Unlock()
	ctx = WithProgress(ctx, func(reason string) {
		q.mu.Lock()
		defer q.mu.Unlock()
		if j.State == "waiting" {
			j.Step = reason
		}
	})

	var startErr error
	result := q.host.Execute(ctx, j, req, func() bool {
		q.mu.Lock()
		defer q.mu.Unlock()
		if ctx.Err() != nil || q.stopping || q.paused || j.State != "waiting" {
			return false
		}
		j.Started = now()
		_, startErr = s.db.Exec("UPDATE requests SET state='running',step=?,started=? WHERE id=?", j.Operation, j.Started, j.ID)
		if startErr != nil {
			return false
		}
		j.State, j.Step = "running", j.Operation
		return true
	})
	q.mu.Lock()
	defer q.mu.Unlock()
	q.active, q.cancel = nil, nil
	if startErr != nil {
		return false, startErr
	}
	if j.State == "waiting" && result.State == Blocked && ctx.Err() == nil {
		// Persist the reason before requeueing. Recovery requeues a waiting
		// request if the process dies between the two statements.
		if _, err = s.db.Exec("INSERT INTO dispatch_block VALUES(1,?,?)", j.ID, result.Info); err != nil {
			return false, err
		}
		q.releasePriority()
		q.blockedID, q.reason = j.ID, result.Info
		q.releaseParked()
	}
	if j.State == "waiting" && (ctx.Err() != nil || result.State == "waiting" || result.State == Blocked) {
		_, err = s.db.Exec("UPDATE requests SET state='queued',step='dispatch' WHERE id=? AND state='waiting'", j.ID)
		return true, err
	}
	return true, q.store.finish(j.ID, result)
}

func (q *Queue) run(ctx context.Context) error {
	for ctx.Err() == nil {
		did, err := q.runOne()
		if err != nil {
			return err
		}
		if !did {
			select {
			case <-ctx.Done():
				return nil
			case <-q.wake:
			case <-time.After(time.Minute):
			}
		}
	}
	return nil
}

func (q *Queue) history() ([]Job, error) {
	rows, err := q.store.db.Query("SELECT id FROM requests ORDER BY rowid DESC LIMIT 50")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	list := make([]Job, 0, len(ids))
	for _, id := range ids {
		j, e := q.store.lookup(id)
		if e != nil {
			return nil, e
		}
		list = append(list, j)
	}
	return list, nil
}

func (q *Queue) lookup(id string) (Job, error) {
	if !backup.ValidID(id) {
		return Job{}, errors.New("invalid request ID")
	}
	return q.store.lookup(id)
}
