// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/base64"
	"errors"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
)

// historyScan bounds the queue rows one history page may examine, so a
// filtered view of a long queue stays cheap without a new index.
const historyScan = 1000

// historyBudget bounds one page, inventory check included. A 100,000-row
// queue measured under 3 ms per page.
const historyBudget = 2 * time.Second

// The main administrator sees every queue job. Roles added later must
// filter these reads by site authority before shipping.
type siteBatchReader interface {
	ManagementActive(context.Context, []management.Target) ([]bool, error)
}

// Only small columns: never payloads, commands, step or result text.
const historySelect = `SELECT r.rowid,r.id,r.operation,r.actor,r.domain,r.revision,r.state,
 r.submitted,r.started,r.finished,r.result=?,
 EXISTS(SELECT 1 FROM acknowledgements k WHERE k.id=r.id),
 coalesce(json_extract(r.binding,'$.Server'),''),coalesce(json_extract(r.binding,'$.Inventory'),''),
 coalesce(json_extract(r.binding,'$.Environment'),'') FROM requests r`

type historyRow struct {
	rowid                               int64
	id, operation, actor, domain        string
	revision                            int64
	state, submitted, started, finished string
	storage, acked                      bool
	server, inventory, environment      string
}

func (h *historyRow) dest() []any {
	return []any{&h.rowid, &h.id, &h.operation, &h.actor, &h.domain, &h.revision, &h.state,
		&h.submitted, &h.started, &h.finished, &h.storage, &h.acked, &h.server, &h.inventory, &h.environment}
}

func (h historyRow) target() (management.Target, bool) {
	t := management.Target{Server: h.server, Inventory: h.inventory, Environment: h.environment, Domain: h.domain}
	return t, h.domain != "" && backup.ValidID(t.Server) && backup.ValidID(t.Inventory) && backup.ValidID(t.Environment)
}

func stamp(v string) string {
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// summary projects a queue row onto fixed codes. The environment and domain
// are disclosed only after the inventory confirms the site is still active.
func (h historyRow) summary(active bool) management.JobSummary {
	s := management.JobSummary{ID: h.id, Operation: "other", Scope: "site", Revision: h.revision,
		Source: "dashboard", Acknowledged: h.acked, SubmittedAt: stamp(h.submitted),
		StartedAt: stamp(h.started), FinishedAt: stamp(h.finished)}
	switch h.operation {
	case "backup", "deploy", "rollback", "promote", "migrate", "discard":
		s.Operation = h.operation
	}
	if h.domain == "" {
		s.Scope = "server"
	}
	if h.actor == localActor {
		s.Source = "terminal"
	}
	s.State, s.ResultCode = resultCodes(h.state)
	if h.state == Failed && h.storage {
		s.ResultCode = "storage"
	}
	if active {
		s.EnvironmentID, s.Domain, s.SiteActive = h.environment, h.domain, true
	}
	return s
}

func viewMatch(view string, h historyRow) bool {
	held := h.state == Review || h.state == Switched || h.state == "incompatible"
	switch view {
	case "active":
		return h.state == "queued" || h.state == "waiting" || h.state == "running"
	case "review":
		return held && !h.acked
	case "finished":
		return h.state == Success || h.state == Failed || h.state == Cancelled || held && h.acked
	}
	return true
}

// jobCursor binds the last examined job to the session and view.
func (a *authenticator) jobCursor(session [32]byte, view, id string) string {
	msg := make([]byte, 0, len(session)+len(id))
	msg = append(append(msg, session[:]...), id...)
	return id + "." + base64.RawURLEncoding.EncodeToString(a.s.mac("jobs/"+view, msg))
}

// jobHistory returns up to pageSize matching rows older than before, newest
// first, examining at most historyScan rows. sign builds the next cursor.
func (q *Queue) jobHistory(ctx context.Context, reader managementReader, view string, before int64, sign func(string) string) (*management.JobPage, error) {
	batch, ok := reader.(siteBatchReader)
	if !ok {
		return nil, errors.New("inventory unavailable")
	}
	rows, err := q.store.db.QueryContext(ctx, historySelect+` WHERE r.rowid<? ORDER BY r.rowid DESC LIMIT ?`,
		BackupStorageFailure, before, historyScan+1)
	if err != nil {
		return nil, err
	}
	var picked []historyRow
	var last string
	examined, more := 0, false
	for rows.Next() {
		if examined == historyScan || len(picked) == pageSize {
			more = true
			break
		}
		var h historyRow
		if err = rows.Scan(h.dest()...); err != nil {
			rows.Close()
			return nil, err
		}
		examined++
		last = h.id
		if viewMatch(view, h) {
			picked = append(picked, h)
		}
	}
	if err = rows.Close(); err == nil {
		err = rows.Err()
	}
	if err != nil {
		return nil, err
	}
	var targets []management.Target
	var index []int
	for i, h := range picked {
		if t, ok := h.target(); ok {
			targets, index = append(targets, t), append(index, i)
		}
	}
	active := make([]bool, len(picked))
	if len(targets) > 0 {
		found, err := batch.ManagementActive(ctx, targets)
		if err != nil {
			return nil, err
		}
		if len(found) != len(targets) {
			return nil, errors.New("inventory reply mismatch")
		}
		for i, ok := range found {
			active[index[i]] = ok
		}
	}
	page := &management.JobPage{Items: make([]management.JobSummary, 0, len(picked))}
	for i, h := range picked {
		page.Items = append(page.Items, h.summary(active[i]))
	}
	if more && backup.ValidID(last) {
		page.NextCursor = sign(last)
	}
	return page, nil
}
