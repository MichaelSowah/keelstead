// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/vault"
)

// outlived has a command that goes on when the agent stops.
type outlived struct {
	fake
	job   string
	ends  chan struct{}
	waits chan struct{}
}

func (o *outlived) StillRuns(j Job) bool { return j.ID == o.job }
func (o *outlived) WaitLate(ctx context.Context, j Job) (Result, bool) {
	o.waits <- struct{}{}
	select {
	case <-ctx.Done():
		return Result{}, false
	case <-o.ends:
		return Result{Failed, "command_failed"}, true
	}
}

// A new agent serves at once and keeps the job in its place until the command
// has ended. If it stops first, the next one waits again.
func TestCommandOutlivesAgent(t *testing.T) {
	path, key := filepath.Join(t.TempDir(), "queue.db"), vault.Generate()
	host := &outlived{ends: make(chan struct{}), waits: make(chan struct{}, 1), fake: fake{recovered: Result{Review, "other"}}}
	q, err := Open(path, key, host)
	must(t, err)
	late, other := submit(t, q, request("backup")).ID, submit(t, q, request("backup")).ID
	_, err = q.store.db.Exec("UPDATE requests SET state='background',step='update',started='x' WHERE id=?", late)
	must(t, err)
	_, err = q.store.db.Exec("UPDATE requests SET state='running',step='backup',started='x' WHERE id=?", other)
	must(t, err)
	must(t, q.Close())
	host.job = late
	for _, ends := range []bool{false, true} {
		q, err = Open(path, key, host)
		must(t, err)
		state(t, q, late, "background")
		state(t, q, other, Review)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- q.run(ctx) }()
		<-host.waits
		if ends {
			host.ends <- struct{}{}
			for limit := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				if j, e := q.lookup(late); e == nil && j.Finished != "" {
					break
				}
				if time.Now().After(limit) {
					t.Fatal("not finished")
				}
			}
			state(t, q, late, Failed)
		}
		cancel()
		must(t, <-done)
		if !ends {
			state(t, q, late, "background")
		}
		must(t, q.Close())
	}
}
