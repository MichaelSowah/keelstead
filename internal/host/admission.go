// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"golang.org/x/sys/unix"
)

// Tickets live outside the inventory. The coordinator directory lock protects
// only ticket assignment and nonblocking lock attempts, never host operations.
type caller string

const (
	interactive caller = "interactive"
	apiDisable  caller = "apiDisable"
	ciWriter    caller = "ci"
	agentWriter caller = "agent"
	exclusive   caller = "exclusive"
	manualCopy  caller = "backup"
	agentCopy   caller = "queuedBackup"
	nightlyCopy caller = "timer"
)

func (c caller) backup() bool { return c == manualCopy || c == agentCopy || c == nightlyCopy }

type callerKey struct{}

func asCaller(ctx context.Context, c caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// Wait status is advisory. It contains only the blocker class.
type reportKey struct{}

func WithWaitReporter(ctx context.Context, report func(string) error) context.Context {
	return context.WithValue(ctx, reportKey{}, report)
}

var errReserved = errors.New("agent target reserved for capture")

var ErrAdmissionTimeout = errors.New("admission timed out")

func admissionTimeout(blocker string) error {
	return fmt.Errorf("%w waiting for %s: %w", ErrAdmissionTimeout, blocker, context.DeadlineExceeded)
}

type waitLimits struct {
	interactive, ci, timerWriter, timerTotal, margin, poll time.Duration
}
type limitsKey struct{}

// pause is half to one and a half times the poll. If all waited equally long,
// two that look at the same moment would do so each time, and the one behind
// could keep the gate from the first.
func (w waitLimits) pause() time.Duration {
	return w.poll/2 + rand.N(w.poll)
}

func budgets(ctx context.Context) waitLimits {
	if w, ok := ctx.Value(limitsKey{}).(waitLimits); ok {
		return w
	}
	return waitLimits{5 * time.Second, 10 * time.Minute, 30 * time.Minute, 6 * time.Hour, 5 * time.Second, 25 * time.Millisecond}
}

type admission struct {
	purge                  bool
	owner, slot, writer    *os.File
	scope                  ticketScope
	path                   string
	blockedCopy, signalled string
}

func (a *admission) Close() error {
	var err error
	if a.owner != nil {
		// Keep the name stable throughout another process's ticket scan.
		// On failure, dropping the owner lock lets the next scan reap it.
		gate, e := os.Open(filepath.Dir(a.path))
		if e == nil {
			if e = unix.Flock(int(gate.Fd()), unix.LOCK_EX); e == nil {
				e = os.Remove(a.path)
			}
			gate.Close()
		}
		err = errors.Join(err, e, a.owner.Close())
	}
	// Withdraw the operation claim before handing the writer to anyone else.
	if a.writer != nil {
		err = errors.Join(err, a.writer.Close())
	}
	if a.slot != nil {
		err = errors.Join(err, a.slot.Close())
	}
	*a = admission{}
	return err
}

type ticket struct {
	name    string
	number  int64
	kind    caller
	active  bool
	copying bool
	working bool
	turn    bool
	scope   ticketScope
}

// The OS drops flock on process exit. No PID reuse, clock-based eviction or
// running agent is required to retire a dead waiter.
func liveTickets(dir string) ([]ticket, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var tickets []ticket
	for _, e := range entries {
		fields := strings.Split(e.Name(), "-")
		if len(fields) != 3 || len(fields[0]) != 20 {
			continue
		}
		n, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			return nil, err
		}
		path := filepath.Join(dir, e.Name())
		if err = private(path, false); err != nil {
			// Older callers can unlink without the gate. Lstat may see
			// a zero link count just before the name disappears.
			if _, again := os.Lstat(path); os.IsNotExist(again) {
				continue
			}
			return nil, err
		}
		f, err := lock(path)
		switch {
		case err == nil:
			if strings.HasSuffix(e.Name(), ".work") {
				var s ticketScope
				if err = readScope(path, &s); err != nil {
					f.Close()
					return nil, err
				}
				// A two-site work ticket protects an interrupted upload copy.
				if len(s.IDs) == 2 {
					tickets = append(tickets, ticket{name: e.Name(), number: n, kind: caller(fields[1]), working: true, scope: s})
					f.Close()
					continue
				}
			}
			err = os.Remove(path)
			f.Close()
			if err != nil && !os.IsNotExist(err) {
				return nil, err
			}
		case errors.Is(err, unix.EWOULDBLOCK):
			t := ticket{name: e.Name(), number: n, kind: caller(fields[1]), active: strings.HasSuffix(fields[2], ".active"), copying: strings.HasSuffix(fields[2], ".copy"), working: strings.HasSuffix(fields[2], ".work"), turn: strings.HasSuffix(fields[2], ".turn")}
			if err := readScope(path, &t.scope); os.IsNotExist(err) {
				continue
			} else if err != nil {
				return nil, err
			}
			tickets = append(tickets, t)
		case !os.IsNotExist(err):
			return nil, err
		}
	}
	return tickets, nil
}

func (a *admission) register(dir string, c caller, tickets []ticket) error {
	n := time.Now().UnixNano()
	if len(tickets) > 0 {
		n = max(n, tickets[len(tickets)-1].number+1)
	}
	f, err := os.CreateTemp(dir, fmt.Sprintf("%020d-%s-", n, c))
	if err != nil {
		return err
	}
	a.owner, a.path = f, f.Name()
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return err
	}
	return a.saveScope()
}

func tryLock(path string) (*os.File, error) {
	f, err := lock(path)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return nil, nil
	}
	return f, err
}

func (a *admission) attempt(dir, data string, c caller) (string, error) {
	gate, err := tryLock(dir)
	if err != nil || gate == nil {
		return "admission", err
	}
	defer gate.Close()
	tickets, err := liveTickets(dir)
	if err != nil {
		return "", err
	}
	if a.owner == nil {
		if err = a.register(dir, c, tickets); err != nil {
			return "", err
		}
	}
	name := filepath.Base(a.path)
	var copy, work *ticket
	for i := range tickets {
		if tickets[i].copying {
			copy = &tickets[i]
		}
		if tickets[i].working {
			if work != nil {
				return "", errors.New("multiple background reservations")
			}
			work = &tickets[i]
		}
	}
	a.blockedCopy = ""
	// The oldest rollback bypasses ordinary and exclusive waiters. It never
	// bypasses an active writer, even when that writer is cancelling.
	for _, t := range tickets {
		if t.kind == emergency && (c != emergency || t.name < name) {
			return "emergency rollback", nil
		}
	}
	// A promotion holds the writer even during an unrelated standalone
	// copy. Let it release the writer first so the copy can finish cleanup.
	if c == emergency {
		for _, t := range tickets {
			if t.active && t.scope.Safety {
				a.blockedCopy = filepath.Join(dir, t.name)
				return "promotion safety backup", nil
			}
		}
		// A protected writer may leave an unfinished operation. Let it
		// finish before deciding whether to interrupt a standalone capture.
		for _, t := range tickets {
			if t.active {
				return "active " + string(t.kind), nil
			}
		}
	}

	// An update stepped aside for a rollback only. It takes the host back
	// before anyone else.
	for _, t := range tickets {
		if t.turn && c != emergency {
			return "update in progress", nil
		}
	}

	// A detached provisioning operation protects its own site. A whole
	// capture must not snapshot a partially provisioned database. No
	// other site has to wait for the PostgreSQL helper.
	if work != nil && (work.scope.overlap(a.scope) || c == exclusive || c.backup() && len(a.scope.Domains) == 0 || a.purge) {
		if c == agentWriter {
			return "", errReserved
		}
		return "site reserved by background work", nil
	}
	if copy != nil && copy.blocks(c, a.scope) {
		if c == emergency {
			a.blockedCopy = filepath.Join(dir, copy.name)
		}
		if c == agentWriter {
			// An earlier admission raced the snapshot. Return the unstarted
			// job to the queue so another eligible change can use this lane.
			return "", errReserved
		}
		return "reserved by " + string(copy.kind), nil
	}

	// A waiter blocked on production also protects its staging target.
	// Carry conflicts forward so a chain of waiting changes still lets
	// unrelated work through. Slot waiters have separate ordering above.
	var blocked ticketScope
	if copy != nil {
		blocked.Domains = append(blocked.Domains, copy.scope.Domains...)
	}
	if work != nil {
		blocked.Domains = append(blocked.Domains, work.scope.Domains...)
	}
	var ahead string
	for _, t := range tickets {
		if c == emergency || t.name == name {
			break
		}
		// A queued backup still waiting for its slot precedes later
		// agent changes to its sites. Timer waits carry no such ordering.
		if c == agentWriter && t.kind == agentCopy && !t.copying && (len(t.scope.Domains) == 0 || t.scope.overlap(a.scope)) {
			return "earlier queued backup", nil
		}
		if t.working || t.copying || copy != nil && (t.kind.backup() || t.kind == exclusive) || work != nil && (t.kind == exclusive || t.kind.backup() && len(t.scope.Domains) == 0) {
			continue
		}
		if blocked.overlap(t.scope) {
			if t.scope.overlap(a.scope) {
				return "earlier change to shared site", nil
			}
			blocked.Domains = append(blocked.Domains, t.scope.Domains...)
			continue
		}
		if c.backup() && a.slot == nil && (t.kind.backup() || t.kind == exclusive) {
			return "backup slot behind " + string(t.kind), nil
		}
		if ahead == "" {
			ahead = "host writer behind " + string(t.kind)
		}
	}
	if (c.backup() || a.purge && ahead == "") && a.slot == nil {
		root := filepath.Join(data, "backups")
		if err = os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		if err = private(root, true); err != nil {
			return "", err
		}
		a.slot, err = tryLock(root)
		if err != nil || a.slot == nil {
			return "backup slot", err
		}
	}
	if ahead != "" {
		return ahead, nil
	}
	a.writer, err = tryLock(data)
	if err != nil || a.writer == nil {
		return "host writer", err
	}
	active := a.path + ".active"
	if err = os.Rename(a.path, active); err != nil {
		return "", err
	}
	a.path = active
	return "", nil
}

func waitLock(ctx context.Context, data string) (*admission, error) {
	c, _ := ctx.Value(callerKey{}).(caller)
	if c == "" {
		c = interactive
	}
	limits := budgets(ctx)
	dir := filepath.Join(data, ".admission")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	if err := private(dir, true); err != nil {
		return nil, err
	}
	a, ok := ctx.Value(reservedKey{}).(*admission)
	if !ok {
		a = new(admission)
	}
	a.purge, _ = ctx.Value(purgeLockKey{}).(bool)
	a.scope.Domains, _ = ctx.Value(targetKey{}).([]string)
	if owner, ok := ctx.Value(captureKey{}).(*captureOwner); ok {
		a.scope.Request = owner.request
	}
	acquired := false
	defer func() {
		if !acquired {
			if ctx.Err() != nil && a.owner != nil && a.writer == nil && agent.ParkWaiter(ctx, a) {
				return
			}
			a.Close()
		}
	}()
	var deadline time.Time
	switch c {
	case agentWriter, agentCopy, emergency, apiDisable: // Keep one ticket until dispatch or withdrawal.
	case nightlyCopy:
		end, ok := ctx.Deadline()
		if !ok {
			end = time.Now().Add(limits.timerTotal)
		}
		deadline = end.Add(-limits.margin)
	case ciWriter:
		deadline = time.Now().Add(limits.ci)
	default:
		deadline = time.Now().Add(limits.interactive)
	}
	blocker := "admission"
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("waiting for %s: %w", blocker, err)
		}
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return nil, admissionTimeout(blocker)
		}
		hadSlot := a.slot != nil
		reason, err := a.attempt(dir, data, c)
		if err != nil {
			return nil, err
		}
		if c == agentCopy && reason != "" {
			agent.ReportCaptureWait(ctx, a.slot != nil)
		}
		if c == nightlyCopy && !hadSlot && a.slot != nil {
			deadline = minTime(deadline, time.Now().Add(limits.timerWriter))
		}
		if reason == "" {
			if err = ctx.Err(); err != nil {
				return nil, err
			}
			if !deadline.IsZero() && !time.Now().Before(deadline) {
				return nil, admissionTimeout(blocker)
			}
			// Check the connection again at handoff, including when a writer
			// was released between two polls. An empty reason clears the wait.
			if report, ok := ctx.Value(reportKey{}).(func(string) error); (c == emergency || c == ciWriter || c == apiDisable) && ok {
				if err = report(""); err != nil {
					return nil, err
				}
			}
			acquired = true
			return a, nil
		}
		if reason != "admission" {
			blocker = reason
		}
		if report, ok := ctx.Value(reportKey{}).(func(string) error); ok {
			if err = report(blocker); err != nil {
				return nil, err
			}
		}

		if a.blockedCopy != "" && a.blockedCopy != a.signalled {
			if err = requestYield(ctx, a.blockedCopy); err != nil {
				return nil, err
			}
			a.signalled = a.blockedCopy
		}

		next := limits.pause()
		if !deadline.IsZero() {
			next = min(next, time.Until(deadline))
		}
		select {
		case <-ctx.Done():
		case <-time.After(next):
		}
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
