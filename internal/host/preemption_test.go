// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/site"
)

func TestRollbackAheadOfExclusive(t *testing.T) {
	for _, queued := range []bool{false, true} {
		m, _, o := promotionFixture(t, "docker", "")
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		_, err := m.Promote(ctx, previewPromotion(t, m, o), io.Discard)
		must(t, err)
		// The current writer remains non-preemptible. Both requests wait for it.
		g, e := waitLock(asCaller(ctx, agentWriter), m.host.data)
		must(t, e)
		defer g.Close()
		long := budgets(ctx)
		long.interactive = time.Minute
		// No limit of others ends the wait of a rollback.
		short := scaledWait(ctx)
		other := make(chan int64, 1)
		go func() {
			guard, err := waitLock(asCaller(context.WithValue(ctx, limitsKey{}, long), exclusive), m.host.data)
			if err != nil {
				t.Error(err)
				other <- 0
				return
			}
			defer guard.Close()
			s, e := m.recorded(stageSource)
			if e != nil {
				t.Error(e)
			}
			other <- s.Revision
		}()
		ticketsAt(t, m.host.data, 2)
		done := make(chan error, 1)
		var a agentLab
		id := uuid.NewString()
		if queued {
			a, _ = labAgent(t, m)
			a.call("submit", "", &agent.Request{ID: id, Operation: "rollback", Domain: stageSource, ExpectedRevision: 2})
		} else {
			go func() { done <- m.Rollback(short, stageSource, 2) }()
		}
		ticketsAt(t, m.host.data, 3)
		time.Sleep(2 * budgets(short).interactive)
		must(t, g.Close())
		if queued {
			a.wait(id, agent.Success)
		} else {
			must(t, <-done)
		}
		if got := <-other; got != 3 {
			t.Fatal("exclusive ran before rollback", got)
		}
	}
}

func TestRollbackRefusesStaleBeforeWaiting(t *testing.T) {
	m, _, _ := promotionFixture(t, "docker", "")
	g, err := waitLock(asCaller(t.Context(), ciWriter), m.host.data)
	must(t, err)
	defer g.Close()
	ctx := WithWaitReporter(t.Context(), func(string) error { t.Fatal("stale request entered line"); return context.Canceled })
	if err = m.Rollback(ctx, stageSource, 99); err == nil {
		t.Fatal("invalid revision")
	}
	ticketsAt(t, m.host.data, 1)
}

func TestRollbackWithdrawal(t *testing.T) {
	m, _, o := promotionFixture(t, "docker", "")
	_, err := m.Promote(t.Context(), previewPromotion(t, m, o), io.Discard)
	must(t, err)
	g, e := waitLock(asCaller(t.Context(), agentWriter), m.host.data)
	must(t, e)
	defer g.Close()
	for _, disconnect := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		var reason string
		ctx = WithWaitReporter(ctx, func(b string) error {
			reason = b
			if disconnect {
				return io.ErrClosedPipe
			}
			cancel()
			return nil
		})
		err := m.Rollback(ctx, stageSource, 2)
		cancel()
		if reason != "active agent" || disconnect && !errors.Is(err, io.ErrClosedPipe) || !disconnect && !errors.Is(err, context.Canceled) {
			t.Fatal(reason, err)
		}
		ticketsAt(t, m.host.data, 1)
	}
}

func TestRollbackDisconnectAtHandoff(t *testing.T) {
	m, _, o := promotionFixture(t, "docker", "")
	_, err := m.Promote(t.Context(), previewPromotion(t, m, o), io.Discard)
	must(t, err)
	g, err := waitLock(asCaller(t.Context(), agentWriter), m.host.data)
	must(t, err)
	defer g.Close()
	ctx := WithWaitReporter(t.Context(), func(reason string) error {
		if reason == "" {
			return io.ErrClosedPipe
		}
		return g.Close()
	})
	if err := m.Rollback(ctx, stageSource, 2); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	ticketsAt(t, m.host.data, 0)
	s, err := m.recorded(stageSource)
	must(t, err)
	if s.Revision != 2 {
		t.Fatal("disconnected rollback changed revision", s.Revision)
	}
}

func TestRollbackPreemptsOnlyEligibleCapture(t *testing.T) {
	m, _, o := promotionFixture(t, "docker", "")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	_, e := m.Promote(ctx, previewPromotion(t, m, o), io.Discard)
	must(t, e)
	g, err := waitLock(asCaller(ctx, manualCopy), m.host.data)
	must(t, err)
	defer g.Close()
	s, err := m.recorded(stageSource)
	must(t, err)
	must(t, g.detach(ctx, []site.Site{s}))
	watched, stop := watchCapture(context.WithValue(ctx, captureKey{}, &captureOwner{file: g.owner}))
	defer stop()
	if m.Rollback(ctx, stageSource, 1) == nil || m.Rollback(ctx, stageSource, 3) == nil {
		t.Fatal("invalid rollback admitted")
	}
	r := agent.Request{Operation: "rollback", Domain: stageSource, ExpectedRevision: 2}
	b, e := m.Bind(r)
	must(t, e)
	b.Inventory = uuid.NewString()
	result := m.Execute(ctx, agent.Job{Binding: b}, r, func() bool { t.Fatal("stale rollback started"); return false })
	if result.State != agent.Failed {
		t.Fatal("stale queued rollback held dispatch", result)
	}

	time.Sleep(3 * budgets(ctx).poll)
	if watched.Err() != nil {
		t.Fatal("stale rollback cancelled backup")
	}
	done := make(chan error, 1)
	go func() { done <- m.Rollback(ctx, stageSource, 2) }()
	<-watched.Done()
	if context.Cause(watched) != errYield {
		t.Fatal(context.Cause(watched))
	}
	select {
	case <-done:
		t.Fatal("rollback skipped backup cleanup")
	default:
	}
	stop()
	must(t, g.Close())
	must(t, <-done)
}

func TestQueuedBackupKeepsPlaceAfterRollback(t *testing.T) {
	m, _, o := promotionFixture(t, "docker", "")
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	_, err := m.Promote(ctx, previewPromotion(t, m, o), io.Discard)
	must(t, err)
	g, err := waitLock(asCaller(ctx, ciWriter), m.host.data)
	must(t, err)
	defer g.Close()
	a, _ := labAgent(t, m)
	b := agent.Request{ID: uuid.NewString(), Operation: "backup"}
	a.call("submit", "", &b)
	ticketsAt(t, m.host.data, 2)
	later := make(chan bool, 1)
	go func() {
		w, err := waitLock(ctx, m.host.data)
		if err != nil {
			later <- false
			return
		}
		defer w.Close()
		log, err := m.BackupHistory()
		for _, item := range log {
			if err == nil && item.RequestID == b.ID {
				later <- true
				return
			}
		}
		later <- false
	}()
	ticketsAt(t, m.host.data, 3)
	r := agent.Request{ID: uuid.NewString(), Operation: "rollback", Domain: stageSource, ExpectedRevision: 2}
	a.call("submit", "", &r)
	ticketsAt(t, m.host.data, 4)
	must(t, g.Close())
	a.wait(r.ID, agent.Success)
	a.wait(b.ID, agent.Success)
	if !<-later {
		t.Fatal("direct writer passed older queued backup")
	}
}

func TestArchiveHashStopsAfterYield(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	src := bytes.NewReader(make([]byte, 1<<20))
	r := archiveReader{ctx, src}
	_, err := r.Read(make([]byte, 4096))
	must(t, err)
	cancel()
	left := src.Len()
	if _, err = io.Copy(io.Discard, r); !errors.Is(err, context.Canceled) || src.Len() != left {
		t.Fatal("read past cancellation", err, src.Len())
	}
}
