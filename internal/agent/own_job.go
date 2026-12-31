// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
)

// OwnActor stands for Keelstead itself in the queue, for a security release of
// WordPress. Like CIActor it has the form of an ID. The host decides again, when
// the job starts, that such a job may do no more than that.
const OwnActor = "c1000000-0000-4000-8000-000000000002"

// Accepts reports whether the queue takes work now. It does not while somebody
// upgrades this server.
func (q *Queue) Accepts() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return !q.paused && !q.stopping && q.reason == ""
}

// SubmitOwn queues a reviewed update of files that are ready. It never waits behind
// another change of the site.
func (q *Queue) SubmitOwn(r Request, b Binding) (Job, error) {
	if r.Operation != "update" || r.Selection == nil || !backup.ValidID(r.Selection.Prepared) || !r.Selection.Backup || r.Publish || !validSealed(r, OwnActor) ||
		b.Action != "" || !backup.ValidID(b.Server) || !backup.ValidID(b.Inventory) || !backup.ValidID(b.Environment) {
		return Job{}, errAction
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
	s := q.store
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback()
	if err = siteFree(ctx, tx, r.Operation, b.Environment, r.Domain, b, open); err != nil {
		return Job{}, err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return Job{}, err
	}
	v := actionRow{Actor: OwnActor, KeyHash: s.mac("own/request", []byte(r.ID)), Job: r.ID, Generation: 1, Operation: r.Operation, Server: b.Server, Inventory: b.Inventory,
		Environment: &b.Environment, Domain: r.Domain, Revision: r.ExpectedRevision, Inputs: s.mac("own/input", data), Accepted: time.Now().Unix(), State: "queued"}
	if delay, e := actionDelay(ctx, tx, v, b, open); e != nil {
		return Job{}, e
	} else if delay > 0 {
		return Job{}, Refusal("change_pending")
	}
	v.Fingerprint = s.requestFingerprint(v.Actor, b.Environment, r, data)
	b.Action = v.stamp(s)
	if err = errors.Join(v.insert(ctx, tx), s.insert(ctx, tx, v.Actor, r, b, data)); err != nil {
		return Job{}, err
	}
	if err = tx.Commit(); err != nil {
		return Job{}, err
	}
	q.notify()
	return s.lookup(r.ID)
}
