// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"golang.org/x/sys/unix"
)

const emergency caller = "rollback"

type preflightKey struct{}
type reservedKey struct{}
type captureKey struct{}

var errYield = errors.New("backup stopped for emergency rollback")

// The owner lock dies with the process. A different writer, even on the
// same site, cannot vouch for the abandoned operation.
func (a *admission) claimOperation(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	gate, err := gateLock(ctx, filepath.Dir(a.path))
	if err != nil {
		return err
	}
	defer gate.Close()
	a.scope.OperationID = id
	return a.saveScope()
}

func (l layout) ownsOperation(id string) (bool, error) {
	dir := filepath.Join(l.data, ".admission")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	gate, err := gateLock(ctx, dir)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer gate.Close()
	tickets, err := liveTickets(dir)
	if err != nil {
		return false, err
	}
	for _, t := range tickets {
		if t.active && t.scope.OperationID == id {
			return true, nil
		}
	}
	return false, nil
}

// Only rollback preflight may defer a settlement check. Never hold the
// ticket gate across a SQLite read. If the owner finished between reads,
// recheck the journal before calling the operation abandoned.
func (l layout) settledOrOwned(db *inventory.Store) error {
	var checked string
	for {
		err := requireSettled(db)
		var pending *unfinishedOperation
		if !errors.As(err, &pending) || pending.id == checked {
			return err
		}
		live, e := l.ownsOperation(pending.id)
		if e != nil {
			return e
		}
		if live {
			return nil
		}
		checked = pending.id
	}
}

// The signal is scoped to a single writer ticket. It cannot reach a later
// capture, a protected promotion, or a process that reused an old PID.
func requestYield(ctx context.Context, path string) error {
	check, ok := ctx.Value(preflightKey{}).(func() error)
	if !ok {
		return errors.New("missing rollback eligibility check")
	}
	// A promotion can cross its intent boundary while we inspect the
	// inventory. Only act on the check if this exact copy can still yield.
	checkErr := check()
	if !agent.CanYieldToRollback(ctx) {
		return errStaleBinding
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// The site might have been released while the preflight ran.
	gate, err := gateLock(ctx, filepath.Dir(path))
	if err != nil {
		return err
	}
	defer gate.Close()
	var scope ticketScope
	if err = readScope(path, &scope); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	domains, _ := ctx.Value(targetKey{}).([]string)
	// The final decision may have committed during preflight. An active
	// writer may only be signalled inside its explicit safety window.
	if !scope.Safety && (filepath.Ext(path) != ".copy" || !scope.overlap(ticketScope{Domains: domains})) {
		return nil
	}
	if checkErr != nil {
		return checkErr
	}

	f, err := os.OpenFile(path, os.O_WRONLY|unix.O_NOFOLLOW, 0)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteAt([]byte{1}, 0)
	return err
}

func (m SiteManager) rollbackWait(ctx context.Context, r agent.Request, bound *agent.Binding) context.Context {
	return context.WithValue(asCaller(ctx, emergency), preflightKey{}, func() error {
		_, err := m.bindContext(ctx, r, bound, requireSettled)
		return err
	})
}

// Pass the outer writer ticket to the nested backup or promotion call.
type captureOwner struct {
	file    *os.File
	guard   *admission
	request string
}

func standalone(ctx context.Context, kind caller) context.Context {
	return context.WithValue(asCaller(ctx, kind), captureKey{}, &captureOwner{})
}
func watchCapture(parent context.Context) (context.Context, func()) {
	owner := parent.Value(captureKey{}).(*captureOwner)
	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(budgets(ctx).poll)
		defer tick.Stop()
		for {
			if agent.PromotionInterrupted(parent) {
				cancel(errYield)
				return
			}
			var flag [1]byte
			_, err := owner.file.ReadAt(flag[:], 0)
			if err != nil && err != io.EOF {
				cancel(err)
				return
			}
			if flag[0] == 1 {
				cancel(errYield)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return ctx, func() { cancel(nil); <-done }
}

// Register the agent's next rollback before it gives up its current writer.
// No host operation or queue I/O runs with the admission gate held.
func (m SiteManager) ReserveRollback() (agent.RollbackTicket, error) {
	dir := filepath.Join(m.host.data, ".admission")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	if err := private(dir, true); err != nil {
		return nil, err
	}
	until := time.Now().Add(time.Second)
	for {
		gate, err := tryLock(dir)
		if err != nil {
			return nil, err
		}
		if gate != nil {
			defer gate.Close()
			entries, err := liveTickets(dir)
			if err != nil {
				return nil, err
			}
			a := new(admission)
			if err = a.register(dir, emergency, entries); err != nil {
				// We already hold the gate that Close would acquire.
				if a.owner != nil {
					os.Remove(a.path)
					a.owner.Close()
				}
				return nil, err
			}
			return a, nil
		}
		if time.Now().After(until) {
			return nil, errors.New("rollback admission busy, retry submission")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
func (a *admission) Attach(ctx context.Context) context.Context {
	return context.WithValue(ctx, reservedKey{}, a)
}

// The retry gets a fresh ticket only after the urgent work has drained.
// Dead owners are reaped by the same check used for initial admission.
func (m SiteManager) waitForRollback(ctx context.Context) error {
	dir := filepath.Join(m.host.data, ".admission")
	deadline, _ := ctx.Deadline()
	limits := budgets(ctx)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Until(deadline) <= limits.margin {
			return context.DeadlineExceeded
		}
		gate, err := tryLock(dir)
		if err != nil {
			return err
		}
		if gate != nil {
			tickets, err := liveTickets(dir)
			gate.Close()
			if err != nil {
				return err
			}
			found := false
			for _, t := range tickets {
				if t.kind == emergency {
					found = true
					break
				}
			}
			if !found {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(limits.poll):
		}
	}
}
