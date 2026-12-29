// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/management"
)

type Queue struct {
	intentID          string
	transfers         []transfer
	captureWait       string
	mu                sync.Mutex
	store             *store
	host              Backend
	active, capture   *Job
	cancelCapture     context.CancelFunc
	promotion         *promotionSignal
	priority, parked  RollbackTicket
	parkedID          string
	cancel            context.CancelFunc
	paused, stopping  bool
	blockedID, reason string
	wake              chan struct{}
	keys              enteredKeys
	late              []Job
}

// The caller holds the singleton agent lock until Close.
func Open(path string, key []byte, host Backend) (*Queue, error) {
	s, err := open(path, key)
	if err != nil {
		return nil, err
	}
	if err = checkActions(s); err != nil {
		s.db.Close()
		return nil, err
	}
	q := &Queue{store: s, host: host, wake: make(chan struct{}, 1)}
	if err = q.recover(); err != nil {
		s.db.Close()
		return nil, err
	}
	// Failure leaves two-factor login off, and everything else as before.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err = q.moveQueue(ctx); err != nil && !errors.Is(err, errFactorUpgrade) {
		fmt.Fprintln(os.Stderr, "two-factor login unavailable:", err)
	}
	q.store.denied.start(s.db)
	return q, nil
}
func (q *Queue) Close() error {
	q.releaseParked()
	q.releasePriority()
	return errors.Join(q.store.denied.stop(), q.store.db.Close())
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
	if _, err := s.db.Exec(endPushes, now(), Version); err != nil {
		return err
	}
	// Unstarted work from other builds stays visible and cancellable.
	if _, err := s.db.Exec("UPDATE requests SET state='incompatible',step='cancel and resubmit after review' WHERE state='queued' AND version<>?", Version); err != nil {
		return err
	}

	for after := 0; ; {
		var id string
		err := s.db.QueryRow("SELECT id,rowid FROM requests WHERE state IN "+claimedStates+" AND rowid>? ORDER BY rowid LIMIT 1", after).Scan(&id, &after)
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
		var result Result
		if job.State == background && !management.DatabaseAction(job.Operation) && job.Operation != copyUploads && claimPhase(job.Operation) != "update" {
			// No replay after the claim. Until a verb can prove an exact
			// result from its evidence it must retain a review hold.
			result = Result{Review, "interrupted background job"}
			if h, ok := q.host.(timerHost); ok && management.ScheduleAction(job.Operation) {
				if r, e := s.decodeRequest(&job); e == nil {
					ctx, cancel := context.WithTimeout(context.Background(), time.Second)
					result = h.TimerAction(ctx, job, r, func() bool {
						var yes bool
						return s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM requests WHERE id=? AND state='background' AND step='io' AND `+authorizedData+`)`, id).Scan(&yes) == nil && yes
					}, true)
					cancel()
				}
			}
			if h, ok := q.host.(archiveHost); ok && management.BackupAction(job.Operation) {
				if r, e := s.decodeRequest(&job); e == nil {
					result = h.RecoverArchive(job, r)
				}
			}
		} else if q.leave(job) {
			continue
		} else {
			result = q.host.Recover(job)
		}
		if err = q.store.finish(id, result); err != nil {
			return err
		}
	}
}

// A terminal state creates its hold atomically through the review_holds view.
func (q *Queue) acknowledge(id string, afterRestore bool) (Job, error) {
	j, err := q.lookup(id)
	if err != nil {
		return Job{}, err
	}
	if j.Actor != localActor && j.Operation != "backup" && !runnableAction(j.Operation) && dataPhase(j.Operation) == "" {
		return Job{}, errAction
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

	// Keep the status snapshot of waits and review holds consistent.
	q.mu.Lock()
	defer q.mu.Unlock()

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
	prior, err := q.host.Prior(r, q.store.mac("input", data), localActor)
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
	// Validate outside the queue mutex. If a promotion acquired the
	// writer during preflight, the rollback must qualify on that inventory
	// before it can signal the newly running promotion.
	var binding Binding
	for {
		q.mu.Lock()
		err = q.rollbackAllowed(r)
		active := q.promotion
		q.mu.Unlock()
		if err != nil {
			return Job{}, err
		}
		binding, err = q.host.Bind(r)
		if err != nil {
			return Job{}, err
		}
		q.mu.Lock()
		if r.Operation != "rollback" || q.promotion == nil || q.promotion == active {
			break
		}
		q.mu.Unlock()
	}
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
	if err = q.store.insert(context.Background(), q.store.db, localActor, r, binding, data); err != nil {
		if reserved {
			q.releasePriority()
		}
		return Job{}, err
	}
	if r.Operation == "rollback" {
		q.signalRollback()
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
	if j.State == "running" || j.State == background {
		if j.Operation != "backup" || q.capture == nil || q.capture.ID != id {
			return j, errors.New("cannot cancel a running change")
		}
		q.cancelCapture()
		j.Step = "cancellation requested"
		return j, nil
	}
	return q.withdraw(j, func() error { return q.store.finish(id, Result{Cancelled, "cancelled before execution"}) })
}

// Caller owns q.mu. Complete the conditional state transition before
// releasing shared waits or rollback priority.
func (q *Queue) withdraw(j Job, finish func() error) (Job, error) {
	id := j.ID
	if err := finish(); err != nil {
		return j, err
	}
	if q.capture != nil && q.capture.ID == id {
		q.cancelCapture()
	}
	if q.active != nil && q.active.ID == id {
		q.cancel()
	}
	if id == q.parkedID {
		q.releaseParked()
	}
	if j.Operation == "rollback" && q.priority != nil {
		var pending bool
		err := q.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM requests WHERE state='queued' AND operation='rollback')").Scan(&pending)
		if err != nil || !pending {
			q.releasePriority()
		}
		if err != nil {
			return j, err
		}
	}
	q.notify()
	return q.store.lookup(id)
}

type Hold struct{ ID, Domain, Environment, StageID string }

// JobWait describes the current blocker without exposing the sealed request.
type JobWait struct{ ID, WaitReason string }

type Status struct {
	Waits                  []JobWait `json:",omitempty"`
	BlockedID, BlockReason string
	Paused, Stopping       bool
	Holds                  []Hold
	Active                 *Job
	Backup                 *Job  `json:",omitempty"`
	Background             []Job `json:",omitempty"`
	Queued                 int
	Incompatible           int
	OldestIncompatible     string
}

// Sample host tickets before taking q.mu, as in runOne. The host rechecks
// reservations at admission. A wait reason is never persisted or replayed.
func (q *Queue) reservations() map[string]string {
	if h, ok := q.host.(interface{ ReservedEnvironments() map[string]string }); ok {
		return h.ReservedEnvironments()
	}
	return nil
}

// blockers is what only the host knows about the sites in the queue. Sample
// it before taking q.mu.
type blockers struct {
	Reserved map[string]string `json:"reserved,omitempty"`
	Open     map[string]bool   `json:"open,omitempty"`
}

func (b blockers) json() string {
	data, _ := json.Marshal(b)
	return string(data)
}

func (q *Queue) blockers() blockers {
	return blockers{Reserved: q.reservations(), Open: q.openReleases()}
}

// openReleases reads the host only while a changed variable is queued.
func (q *Queue) openReleases() map[string]bool {
	h, ok := q.host.(interface {
		OpenReleases([]string) (map[string]bool, error)
	})
	if !ok {
		return nil
	}
	rows, err := q.store.db.Query("SELECT DISTINCT json_extract(binding,'$.Environment') FROM requests WHERE state='queued' AND operation IN (" + variableOps + ")")
	if err != nil {
		return nil // The dispatcher reports an unreadable queue itself.
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) != nil {
			return nil
		}
		ids = append(ids, id)
	}
	if rows.Err() != nil || len(ids) == 0 {
		return nil
	}
	open, err := h.OpenReleases(ids)
	if err != nil {
		// Keep waiting until the host can tell.
		open = map[string]bool{}
		for _, id := range ids {
			open[id] = true
		}
	}
	return open
}

// Caller holds q.mu. A blank id returns the whole queue in request order.
func (q *Queue) waits(state blockers, id string) ([]JobWait, error) {
	rows, err := q.store.db.Query(dispatchSQL+`SELECT id,operation,env,domain,held,
 coalesce(hold,''),coalesce(earlier,''),coalesce(reserved,''),coalesce(executor,'')
 FROM candidates WHERE ?='' OR id=? ORDER BY position`, state.json(), id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var waits []JobWait
	for rows.Next() {
		var w JobWait
		var op, env, name, hold, earlier, domain, executor string
		var held bool
		if err := rows.Scan(&w.ID, &op, &env, &name, &held, &hold, &earlier, &domain, &executor); err != nil {
			return nil, err
		}
		switch {
		case hold != "":
			w.WaitReason = "review hold " + hold + ". Resolve it, then run keelstead job ack " + hold
			if op == "backup" && env == "" {
				w.WaitReason += ". Alternatively, cancel this full backup with keelstead job cancel " + w.ID
			}
		case held:
			w.WaitReason = "waiting for the deployment of " + name + " to finish"
		case earlier != "":
			w.WaitReason = "waiting for earlier job " + earlier
		case domain != "":
			w.WaitReason = "site " + domain + " is reserved by a backup"
		case executor != "":
			w.WaitReason = "executor busy with job " + executor
		case q.stopping:
			w.WaitReason = "agent stopping"
		case q.paused:
			w.WaitReason = "agent paused"
		case q.reason != "":
			w.WaitReason = q.reason
		default:
			w.WaitReason = "ready for dispatch"
		}
		waits = append(waits, w)
	}
	return waits, rows.Err()
}

// Once an executor takes a job, its admission progress replaces the
// queue dependency. A running agent change owns the writer until it exits.
func (q *Queue) liveJob(active *Job) Job {
	j := *active
	if j.State == "waiting" {
		j.WaitReason = j.Step
		if active == q.capture && q.active != nil && q.active.State == "running" {
			j.WaitReason = "waiting for host writer held by job " + q.active.ID
		}
	}
	return j
}

func (q *Queue) status() (Status, error) {
	seen := q.blockers()
	q.mu.Lock()
	defer q.mu.Unlock()
	s := Status{Paused: q.paused, Stopping: q.stopping, BlockedID: q.blockedID, BlockReason: q.reason}
	if q.active != nil {
		j := q.liveJob(q.active)
		s.Active = &j
	}
	if q.capture != nil {
		j := q.liveJob(q.capture)
		if s.Active == nil {
			s.Active = &j
		} else {
			s.Backup = &j
		}
	}
	var err error
	s.Waits, err = q.waits(seen, "")
	if err != nil {
		return s, err
	}
	s.Queued = len(s.Waits)
	ids, e := q.store.backgroundIDs()
	if e != nil {
		return s, e
	}
	for _, id := range ids {
		j, e := q.store.lookup(id)
		if e != nil {
			return s, e
		}
		s.Background = append(s.Background, j)
	}
	if err = q.store.db.QueryRow(`SELECT count(*),coalesce((SELECT id FROM requests WHERE state='incompatible' ORDER BY rowid LIMIT 1),'') FROM requests WHERE state='incompatible'`).Scan(&s.Incompatible, &s.OldestIncompatible); err != nil {
		return s, err
	}
	rows, err := q.store.db.Query("SELECT id,domain,environment,coalesce(stage,'') FROM (" + holdsSQL + ") ORDER BY id")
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
	if paused && q.capture != nil && q.capture.State == "waiting" {
		q.cancelCapture()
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
	if q.capture != nil && q.capture.State == "waiting" {
		q.cancelCapture()
	}
	q.releaseParked()
	q.releasePriority()
	if q.active != nil && q.active.State == "waiting" {
		q.cancel()
	}
	q.notify()
}

// The backup and change executors share selection. The mutex serializes admission with
// pause, priority and cancellation, and is released for all host operations.
func (q *Queue) runOne() (bool, error) {
	seen := q.blockers()
	q.mu.Lock()
	q.dropKeys()
	if q.reason != "" && q.blockedID != "" {
		var cancelled bool
		if q.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM requests WHERE id=? AND state='cancelled')", q.blockedID).Scan(&cancelled) == nil && cancelled {
			q.reason, q.blockedID = "", ""
		}
	}
	if q.stopping || q.paused || q.reason != "" {
		q.mu.Unlock()
		return false, nil
	}
	s := q.store
	j, err := s.next(seen)
	if err == nil && ((q.capture != nil && j.Operation == "backup") || (q.active != nil && j.Operation != "backup")) {
		q.mu.Unlock()
		return false, nil
	}
	if q.active != nil && (err != nil || q.priority != nil) {
		q.mu.Unlock()
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return false, err
	}
	if err != nil || (j.Operation != "backup" && j.Operation != "rollback" && j.ID != q.parkedID) {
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
	q.attachKey(&req)
	waiting, err := s.db.Exec(claimWaiting, j.ID)
	if err != nil {
		q.mu.Unlock()
		return false, err
	}
	if n, e := waiting.RowsAffected(); e != nil || n == 0 {
		q.mu.Unlock()
		return true, e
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
		if q.priority == nil || j.Operation == "backup" || j.Priority != 0 || j.State != "waiting" || q.paused || q.stopping {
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
	var promotion *promotionSignal
	if j.Operation == "promote" || j.Operation == "stage-promote" {
		promotion = &promotionSignal{}
		ctx = context.WithValue(ctx, promotionKey{}, promotion)
	}
	isCapture := j.Operation == "backup"
	if isCapture {
		q.capture, q.cancelCapture = &j, cancel
		q.captureWait = "unknown"
		ctx = context.WithValue(ctx, captureWaitKey{}, func(slot bool) {
			q.mu.Lock()
			defer q.mu.Unlock()
			if q.capture == &j && j.State == "waiting" {
				q.captureWait = "backup_slot"
				if slot {
					q.captureWait = "writer"
				}
			}
		})
	} else {
		q.active, q.cancel = &j, cancel
	}
	q.mu.Unlock()
	ctx = WithProgress(ctx, func(reason string) {
		q.mu.Lock()
		defer q.mu.Unlock()
		if j.State == "waiting" || ((isCapture || promotion != nil) && reason != "") {
			j.Step = reason
		}
	})

	if j.Actor != localActor {
		if j.Operation == "rollback" {
			parent := ctx
			ctx = context.WithValue(ctx, yieldCheckKey{}, func() bool { return s.waitingRollback(parent, j) })
		}
		done := make(chan struct{})
		go func() { defer close(done); s.watchAdmission(ctx, j.ID, cancel) }()
		defer func() { cancel(); <-done }()
	}
	if j.Operation == timedRetire && req.Selection != nil && req.Selection.Policy != "" {
		ctx = context.WithValue(ctx, intentGateKey{}, intentGate(func(commit func() error) error {
			at := time.Now()
			if !clockSynced() || !stableExpiryClock(at) {
				return errAction
			}
			return q.expiryIntent(j, req, at.Unix(), commit)
		}))
	}
	var startErr error
	result := q.host.Execute(ctx, j, req, func() bool {
		q.mu.Lock()
		defer q.mu.Unlock()
		if ctx.Err() != nil || q.stopping || q.paused || j.State != "waiting" {
			return false
		}
		j.Started = now()
		var started bool
		started, startErr = s.startJob(j)
		if !started || startErr != nil {
			return false
		}
		j.State, j.Step = "running", j.Operation
		if promotion != nil {
			q.promotion = promotion
		}
		q.notify()
		return true
	})
	q.mu.Lock()
	defer q.mu.Unlock()
	if isCapture {
		q.capture, q.cancelCapture = nil, nil
	} else {
		q.active, q.cancel, q.promotion = nil, nil, nil
	}
	q.notify()
	if startErr != nil {
		return false, startErr
	}
	if j.Actor != localActor && j.State == "waiting" {
		current, e := s.lookup(j.ID)
		if e != nil {
			return false, e
		}
		if current.Finished != "" {
			return true, nil
		}
	}
	if j.State == "waiting" && result.State == Blocked && ctx.Err() == nil && q.reason != "" {
		result.State = "waiting"
	}
	if j.State == "waiting" && result.State == Blocked && ctx.Err() == nil {
		if q.active != nil && q.active.State == "waiting" {
			q.cancel()
		}
		if q.capture != nil && q.capture.State == "waiting" {
			q.cancelCapture()
		}
		// Persist the reason before requeueing. Recovery requeues a waiting
		// request if the process dies between the two statements.
		if _, err = s.db.Exec("INSERT INTO dispatch_block SELECT 1,id,? FROM requests WHERE id=? AND state='waiting'", result.Info, j.ID); err != nil {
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
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 7)
	go func() { done <- q.finishLate(ctx) }()
	go func() { done <- q.expiryLoop(ctx) }()
	for _, lane := range []string{"capture", "io", "update"} {
		go func() { done <- q.dataLoop(ctx, lane) }()
	}
	for range 2 {
		go func() { done <- q.dispatch(ctx) }()
	}
	first := <-done
	cancel()
	q.stop()
	err := errors.Join(first, <-done, <-done, <-done, <-done, <-done, <-done)
	for _, t := range q.transfers {
		t.work.Close()
	}
	q.transfers = nil
	return err
}

func (q *Queue) dispatch(ctx context.Context) error {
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
			case <-time.After(250 * time.Millisecond):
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
	seen := q.blockers()
	q.mu.Lock()
	defer q.mu.Unlock()
	j, err := q.store.lookup(id)
	if err != nil {
		return Job{}, err
	}
	if j.State == "queued" {
		waits, e := q.waits(seen, id)
		if e != nil {
			return Job{}, e
		}
		if len(waits) > 0 {
			j.WaitReason = waits[0].WaitReason
		}
	} else if j.State == "waiting" {
		for _, active := range []*Job{q.active, q.capture} {
			if active != nil && active.ID == id {
				j.WaitReason = q.liveJob(active).WaitReason
			}
		}
	}
	return j, nil
}

func (q *Queue) signalRollback() {
	if q.promotion != nil {
		q.promotion.request()
	}
	if q.active != nil && q.active.State == "waiting" && q.active.Priority == 0 {
		q.cancel()
	}
}

// Refuse unfamiliar active work before recovery can claim, cancel or replay it.
func checkActions(s *store) error {
	if err := actionPairs(context.Background(), inspect.Queries(s.db)); err != nil {
		return err
	}
	rows, err := s.db.Query(actionJobs)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if _, err = verifiedRow(rows, s); err != nil {
			return err
		}
	}
	return rows.Err()
}
