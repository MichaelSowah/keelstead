// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
)

// errRemoving says that a version which never went online is not removed yet,
// because Docker did not do it. The agent tries it again by itself.
const errRemoving = agent.Refusal("removal_pending")

func removing(db *inventory.Store, domain string) bool {
	s, err := db.Site(domain)
	return err == nil && s.Candidate.Step == "removing"
}

// removeLeft removes the private releases that nobody waits for: those of a
// request that was stopped, and those that Docker did not remove. It leaves the
// host alone while a request works, and as long as Docker does not answer.
func (m SiteManager) removeLeft(ctx context.Context) error {
	left := false
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		items, err := db.Sites()
		if err != nil {
			return err
		}
		for _, s := range items {
			if s.Candidate.Open() && !left {
				waits, err := waitsForOperator(db, s.Candidate)
				if err != nil {
					return err
				}
				left = !waits
			}
		}
		if !left {
			return nil
		}
		return m.answers(ctx, h.ID)
	})
	if err != nil || !left {
		return err
	}
	short, cancel := context.WithTimeout(asCaller(ctx, agentWriter), time.Second)
	defer cancel()
	return m.inventoryContext(short, true, func(db *inventory.Store, h inventory.Server) error {
		if err := requireSettled(db); err != nil {
			return err
		}
		if p, err := db.PendingRetirement(); err != nil || p.ID != "" {
			return err
		}
		busy, err := m.host.reservations(short)
		if err != nil {
			return err
		}
		return m.reconcileCandidates(db, h, busy)
	})
}

// answers asks Docker for something small, so that nobody holds the host while
// Docker is away.
func (m SiteManager) answers(ctx context.Context, server string) error {
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	if f, ok := d.(commandFinder); ok {
		short, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		_, err = f.LeftCommands(short, server)
	}
	return err
}

// A request that its agent did not end waits so long for Docker. The queue keeps
// its place meanwhile.
var dockerWait, dockerPoll = 2 * time.Minute, time.Second

// needsDocker reports that the end of a request can only be found with Docker,
// and that Docker does not answer. After a start it can still be on its way.
func (m SiteManager) needsDocker(ctx context.Context, j agent.Job) bool {
	server := ""
	if m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		s, err := db.Site(j.Domain)
		if err != nil || !s.Container() {
			return err
		}
		if state, _, err := db.RequestOutcome(j.ID); err != nil || state != "started" {
			return err
		}
		server = h.ID
		return nil
	}) != nil || server == "" {
		return false
	}
	return m.answers(ctx, server) != nil
}

// waitForDocker returns when Docker answers, or when it is time to give up.
func (m SiteManager) waitForDocker(ctx context.Context, j agent.Job) {
	for until := time.Now().Add(dockerWait); time.Now().Before(until) && m.needsDocker(ctx, j); {
		select {
		case <-ctx.Done():
			return
		case <-time.After(dockerPoll):
		}
	}
}

// clearedNow tries it for somebody who looks at the site. If it takes longer, it
// goes on and the next look finds the result.
func (m SiteManager) clearedNow(ctx context.Context) bool {
	if !m.settles {
		return false // Only the agent changes something without being told.
	}
	done := make(chan error, 1)
	go func() { done <- m.removeLeft(context.WithoutCancel(ctx)) }()
	select {
	case err := <-done:
		return err == nil
	case <-time.After(2 * time.Second):
	case <-ctx.Done():
	}
	return false
}

// keepClearing does so at once and at every tick, for as long as the agent runs.
func (m SiteManager) keepClearing(ctx context.Context, tick <-chan time.Time) {
	for {
		if err := m.removeLeft(ctx); errors.Is(err, context.Canceled) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
	}
}
