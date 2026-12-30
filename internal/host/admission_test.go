// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// scaledWait is for calls that are expected to run out of time. A call that must
// succeed takes the ordinary limits, or a busy computer lets it fail.
func scaledWait(ctx context.Context) context.Context {
	return context.WithValue(ctx, limitsKey{}, waitLimits{interactive: 80 * time.Millisecond, ci: 160 * time.Millisecond, timerWriter: 240 * time.Millisecond, timerTotal: 4 * time.Second, margin: 20 * time.Millisecond, poll: 3 * time.Millisecond})
}

func ticketsAt(t *testing.T, data string, n int) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for {
		files, err := os.ReadDir(filepath.Join(data, ".admission"))
		if err == nil && len(files) == n {
			return
		}
		if time.Now().After(until) {
			t.Fatalf("wanted %d tickets, got %v (%v)", n, files, err)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestAdmissionFIFO(t *testing.T) {
	dir := t.TempDir()
	guard, err := lock(dir)
	must(t, err)
	defer guard.Close()
	out := make(chan caller, 5)
	order := []caller{ciWriter, agentWriter, nightlyCopy, interactive, agentCopy}
	for i, kind := range order {
		go func() {
			g, e := waitLock(asCaller(t.Context(), kind), dir)
			if e != nil {
				t.Error(e)
				out <- ""
				return
			}
			out <- kind
			g.Close()
		}()
		ticketsAt(t, dir, i+1)
	}
	must(t, guard.Close())
	for _, kind := range order {
		if got := <-out; got != kind {
			t.Errorf("wanted %s, got %s", kind, got)
		}
	}
	ticketsAt(t, dir, 0)
}

// Two that wait must not look again at the same moment each time, or the one
// behind can hold the gate whenever the first one asks. A fixed pause never
// ends early, so one shorter than the usual pause proves that they differ.
func TestAdmissionPausesDiffer(t *testing.T) {
	dir := t.TempDir()
	guard, err := lock(dir)
	must(t, err)
	defer guard.Close()
	limits := budgets(t.Context())
	ctx, stop := context.WithCancel(context.WithValue(asCaller(t.Context(), agentWriter), limitsKey{}, limits))
	defer stop()
	var last time.Time
	var shorter, looks int
	ctx = WithWaitReporter(ctx, func(string) error {
		now := time.Now()
		if pause := now.Sub(last); !last.IsZero() && pause < limits.poll/2 {
			t.Errorf("looked again after %s", pause)
		} else if !last.IsZero() && pause < limits.poll {
			shorter++
		}
		last = now
		if looks++; shorter == 3 || looks == 200 {
			stop()
		}
		return nil
	})
	if _, err = waitLock(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if shorter < 3 {
		t.Errorf("%d of %d pauses were shorter than %s", shorter, looks, limits.poll)
	}
}

func TestThreeTimersSeparateBudgets(t *testing.T) {
	m, _ := backupFixture(t)
	s, err := m.Create(site.Spec{Domain: "timer.test", Type: "static", Health: "/"})
	must(t, err)
	limits := budgets(scaledWait(t.Context()))
	limits.timerTotal = time.Minute // Only the limit for the writer is short here.
	ctx := context.WithValue(t.Context(), limitsKey{}, limits)
	// Hold the first timer inside its copy beyond the scaled writer limit.
	// Later timers must not start their writer clocks while waiting for its slot.
	first := make(chan struct{})
	release := make(chan struct{})
	results := make(chan error, 3)
	go func() {
		results <- m.inventoryContext(asCaller(ctx, nightlyCopy), true, func(db *inventory.Store, h inventory.Server) error {
			close(first)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
			_, e := m.captureLocked(ctx, db, h, "", "test", "")
			return e
		})
	}()
	select {
	case <-first:
	case <-time.After(3 * time.Second):
		t.Fatal("first timer did not start")
	}
	for i := range 2 {
		go func() { _, e := m.ScheduledBackup(ctx, s.ServerID, "host", "test"); results <- e }()
		ticketsAt(t, m.host.data, i+2)
	}
	time.Sleep(budgets(ctx).timerWriter + 60*time.Millisecond)
	close(release)
	for range 3 {
		must(t, <-results)
	}
	sets, e := m.localReceipts(s.ServerID)
	must(t, e)
	if len(sets) != 3 {
		t.Fatal(sets)
	}
	for _, r := range sets {
		_, e = m.VerifyBackup(r.ID)
		must(t, e)
	}
}

func TestAdmissionDeadlines(t *testing.T) {
	m, _ := backupFixture(t)
	s, e := m.Create(site.Spec{Domain: "timer.test", Type: "static", Health: "/"})
	must(t, e)
	w := budgets(t.Context())
	if w.interactive != 5*time.Second || w.ci != 10*time.Minute || w.timerWriter != 30*time.Minute || w.timerTotal != 6*time.Hour {
		t.Fatal(w)
	}
	ctx := scaledWait(t.Context())
	g, e := lock(m.host.data)
	must(t, e)
	defer g.Close()
	for _, kind := range []caller{interactive, ciWriter, nightlyCopy} {
		var err error
		switch kind {
		case nightlyCopy:
			_, err = m.ScheduledBackup(ctx, s.ServerID, "host", "test")
		case ciWriter:
			_, err = m.DeployCI(ctx, Grant{Domain: s.Domain}, "", 0)
		default:
			_, err = waitLock(ctx, m.host.data)
		}
		if !errors.Is(err, ErrAdmissionTimeout) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(kind, err)
		}
		ticketsAt(t, m.host.data, 0)
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, e = m.DeployCI(short, Grant{Domain: s.Domain}, "", 0); !errors.Is(e, context.DeadlineExceeded) || errors.Is(e, ErrAdmissionTimeout) {
		t.Fatal("ignored caller deadline", e)
	}
	h, e := m.BackupHistory()
	must(t, e)
	if len(h) != 1 || h[0].State != "failed" {
		t.Fatal(h)
	}
}

func TestExclusiveOwnerExit(t *testing.T) {
	if dir := os.Getenv("KS_EXCLUSIVE_WAITER"); dir != "" {
		_, err := waitLock(asCaller(t.Context(), exclusive), dir)
		t.Fatal(err)
	}
	for _, kill := range []bool{false, true} {
		dir := t.TempDir()
		guard, e := lock(dir)
		must(t, e)
		defer guard.Close()
		var cmd *exec.Cmd
		done := make(chan error, 1)
		if kill {
			cmd = exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestExclusiveOwnerExit$")
			cmd.Env = append(os.Environ(), "KS_EXCLUSIVE_WAITER="+dir)
			must(t, cmd.Start())
			defer cmd.Process.Kill()
		} else {
			// The timer must see this waiter before it gives up, also on a busy computer.
			ctx := scaledWait(t.Context())
			limits := budgets(ctx)
			limits.interactive = time.Second
			ctx = context.WithValue(ctx, limitsKey{}, limits)
			go func() { _, err := waitLock(asCaller(ctx, exclusive), dir); done <- err }()
		}
		ticketsAt(t, dir, 1)
		blocked := make(chan string, 1)
		result := make(chan error, 1)
		go func() {
			ctx := WithWaitReporter(asCaller(t.Context(), nightlyCopy), func(b string) error {
				// An exclusive waiter may still be assigning its ticket.
				// Only assert the blocker after the first completed scan.
				if b == "admission" {
					return nil
				}
				select {
				case blocked <- b:
				default:
				}
				return nil
			})
			g, err := waitLock(ctx, dir)
			if err == nil {
				err = g.Close()
			}
			result <- err
		}()
		select {
		case b := <-blocked:
			if !strings.Contains(b, "exclusive") {
				t.Fatal(b)
			}
		case err := <-result:
			t.Fatal("timer returned before observing exclusive waiter", err)
		case <-time.After(3 * time.Second):
			t.Fatal("no completed admission scan")
		}
		if kill {
			must(t, cmd.Process.Kill())
			_ = cmd.Wait()
		} else if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		must(t, guard.Close())
		must(t, <-result)
		ticketsAt(t, dir, 0)
	}
}

func TestAdmissionTicketStillUnsafe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "00000000000000000001-agent-1")
	must(t, os.WriteFile(path, nil, 0600))
	must(t, os.Link(path, filepath.Join(dir, "other")))
	if _, err := liveTickets(dir); err == nil || !strings.Contains(err.Error(), "unsafe owner") {
		t.Fatal("accepted hard-linked ticket", err)
	}
}

func TestAdmissionProcesses(t *testing.T) {
	if dir := os.Getenv("KS_ADMISSION_STRESS"); dir != "" {
		ctx, cancel := context.WithTimeout(scaledWait(t.Context()), 20*time.Second)
		defer cancel()
		w := budgets(ctx)
		w.poll, w.interactive, w.timerWriter = 250*time.Microsecond, 10*time.Second, 10*time.Second
		ctx = context.WithValue(ctx, limitsKey{}, w)
		kinds := []caller{agentWriter, exclusive, manualCopy, nightlyCopy}
		rounds := 120
		if os.Getenv("KS_ADMISSION_KILLED") != "" {
			rounds = 1 << 30 // It works until it is killed, however fast the disk is.
		}
		for i := range rounds {
			a, err := waitLock(asCaller(ctx, kinds[i%len(kinds)]), dir)
			must(t, err)
			if f, err := tryLock(dir); err != nil || f != nil {
				t.Fatal("writer not held", err)
			}
			must(t, a.Close())
		}
		return
	}
	dir := t.TempDir()
	type child struct {
		cmd *exec.Cmd
		log bytes.Buffer
	}
	start := func(more ...string) *child {
		c := &child{cmd: exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestAdmissionProcesses$")}
		c.cmd.Env = append(append(os.Environ(), "KS_ADMISSION_STRESS="+dir), more...)
		c.cmd.Stdout, c.cmd.Stderr = &c.log, &c.log
		must(t, c.cmd.Start())
		return c
	}
	var workers []*child
	for range 4 {
		workers = append(workers, start())
	}
	for range 10 {
		c := start("KS_ADMISSION_KILLED=1")
		time.Sleep(12 * time.Millisecond)
		must(t, c.cmd.Process.Kill())
		if err := c.cmd.Wait(); err == nil || c.cmd.ProcessState.ExitCode() != -1 {
			t.Errorf("unexpected child exit %v %s", err, &c.log)
		}
	}
	for _, c := range workers {
		if err := c.cmd.Wait(); err != nil {
			t.Errorf("%v %s", err, &c.log)
		}
	}
	g, err := waitLock(t.Context(), dir)
	must(t, err)
	must(t, g.Close())
	ticketsAt(t, dir, 0)
}

func TestAdmissionCloseWaitsForScan(t *testing.T) {
	dir := t.TempDir()
	g, err := waitLock(t.Context(), dir)
	must(t, err)
	path := g.path
	gate, err := lock(filepath.Dir(path))
	must(t, err)
	defer gate.Close()
	done := make(chan error, 1)
	go func() { done <- g.Close() }()
	select {
	case <-time.After(20 * time.Millisecond):
	case <-done:
		t.Fatal("ticket removed during inspection")
	}
	must(t, private(path, false))
	must(t, gate.Close())
	must(t, <-done)
	ticketsAt(t, dir, 0)
}

func TestAdmissionWorkAndCapture(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	a := site.Site{Spec: site.Spec{Domain: "a.test"}, ID: "one"}
	b := site.Site{Spec: site.Spec{Domain: "b.test"}, ID: "two"}
	acquire := func(kind caller, domain string) *admission {
		g, e := waitLock(asCaller(targets(ctx, domain), kind), dir)
		must(t, e)
		return g
	}
	g := acquire(agentWriter, a.Domain)
	defer g.Close()
	g.scope.Request = "work"
	must(t, g.handoff(ctx, []site.Site{a}, ".work"))
	copy := acquire(agentCopy, b.Domain)
	defer copy.Close()
	copy.scope.Request = "backup"
	must(t, copy.detach(ctx, []site.Site{b}))
	l := layout{data: dir}
	v, e := l.reservations(ctx)
	must(t, e)
	if v.WorkRequest != "work" || v.Request != "backup" || !v.has(a.Domain) || !v.has(b.Domain) {
		t.Fatal(v)
	}
	for _, d := range []string{a.Domain, b.Domain} {
		if _, err := waitLock(asCaller(targets(ctx, d), agentWriter), dir); !errors.Is(err, errReserved) {
			t.Fatal(err)
		}
	}
	for _, k := range []caller{interactive, emergency, agentWriter} {
		must(t, acquire(k, "unrelated.test").Close())
	}
	must(t, copy.Close())
	if _, err := waitLock(scaledWait(asCaller(ctx, manualCopy)), dir); err == nil {
		t.Fatal("whole capture admitted")
	}
	if _, err := waitLock(scaledWait(targets(ctx, a.Domain)), dir); err == nil {
		t.Fatal("CLI changed reserved environment")
	}
	must(t, g.Close())
	must(t, acquire(interactive, a.Domain).Close())
}
