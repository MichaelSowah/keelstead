// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// FollowAddress gives a proxy that follows its service a new address of the same
// name. The agent asks for it itself, and the job checks everything again.
const FollowAddress = "proxy-address"

// Accepts reports whether the queue takes work now. It does not while somebody
// upgrades this server.
func (q *Queue) Accepts() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return !q.paused && !q.stopping && q.reason == ""
}

// SubmitFollow queues one new address. It never waits behind another change of
// the site: the next check asks again.
func (q *Queue) SubmitFollow(r Request) (Job, error) {
	if err := r.Validate(); err != nil || r.Operation != FollowAddress {
		return Job{}, errors.New("invalid queue operation or parameters")
	}
	data, err := json.Marshal(r)
	if err != nil {
		return Job{}, err
	}
	b, err := q.host.Bind(r)
	if err != nil {
		return Job{}, err
	}
	open := q.openReleases()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	q.mu.Lock()
	defer q.mu.Unlock()
	switch {
	case q.stopping:
		return Job{}, Refusal("agent_stopping")
	case q.paused:
		return Job{}, Refusal("dispatch_paused")
	case q.reason != "":
		return Job{}, Refusal("dispatch_blocked")
	}
	tx, err := q.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback()
	if err = siteFree(ctx, tx, r.Operation, b.Environment, r.Domain, b, open); err != nil {
		return Job{}, err
	}
	var busy bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM requests WHERE state IN `+unfinishedStates+`
 AND (operation='promote' OR json_extract(binding,'$.Environment')=?))`, b.Environment).Scan(&busy); err != nil {
		return Job{}, err
	}
	if busy {
		return Job{}, Refusal("change_pending")
	}
	if err = q.store.insert(ctx, tx, localActor, r, b, data); err != nil {
		return Job{}, err
	}
	if err = tx.Commit(); err != nil {
		return Job{}, err
	}
	q.notify()
	return q.store.lookup(r.ID)
}
