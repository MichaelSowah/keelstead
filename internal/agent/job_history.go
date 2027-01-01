// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
)

// historyBudget includes the exact matching count and the inventory check.
const historyBudget = 2 * time.Second

type siteBatchReader interface {
	ManagementActive(context.Context, []management.Target) ([]bool, error)
}

// jobSite is the site or the copy of a job.
const jobSite = `coalesce(CASE WHEN r.operation='register' AND r.state='succeeded' THEN r.result ELSE json_extract(r.binding,'$.Environment') END,'')`

// Only small columns: never payloads, commands, step or result text.
const historySelect = `SELECT r.rowid,r.id,r.operation,r.actor,r.domain,r.revision,r.state,
 r.submitted,r.started,r.finished,r.result=?,
 EXISTS(SELECT 1 FROM acknowledgements k WHERE k.id=r.id),
 coalesce(json_extract(r.binding,'$.Server'),''),coalesce(json_extract(r.binding,'$.Inventory'),''),
 ` + jobSite + ` AS environment FROM requests r`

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
	return t, !serverAction(h.operation) && h.domain != "" && backup.ValidID(t.Server) && backup.ValidID(t.Inventory) && backup.ValidID(t.Environment)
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
func (h historyRow) summary(active bool, who people) management.JobSummary {
	s := management.JobSummary{ID: h.id, Operation: "other", Scope: "site", Revision: h.revision,
		Source: "dashboard", Person: who.ref(h.actor), Acknowledged: h.acked, SubmittedAt: stamp(h.submitted),
		StartedAt: stamp(h.started), FinishedAt: stamp(h.finished)}
	switch h.operation {
	case "register", "backup", "deploy", "rollback", "promote", "migrate", "discard", FollowAddress:
		s.Operation = h.operation
	}
	if management.DeploymentAction(h.operation) {
		s.Operation = h.operation
	}
	if h.domain == "" || serverAction(h.operation) {
		s.Scope = "server"
	}
	switch h.actor {
	case localActor:
		s.Source = "terminal"
		if h.operation == FollowAddress {
			s.Source = "keelstead"
		}
	case CIActor:
		s.Source = "ci"
	case OwnActor:
		s.Source = "keelstead"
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

// jobCursor binds the last returned job to the session, view and page size.
func (a *authenticator) jobCursor(session [32]byte, view, id string) string {
	msg := make([]byte, 0, len(session)+len(id))
	msg = append(append(msg, session[:]...), id...)
	return id + "." + base64.RawURLEncoding.EncodeToString(a.s.mac("jobs/"+view, msg))
}

// A page counts the same rows it selects, including on sparse views.
// These are fixed SQL fragments. Request strings never enter the query.
func historyPredicate(view string) string {
	const held = `r.state IN ('review','switched','incompatible')`
	const acked = `EXISTS(SELECT 1 FROM acknowledgements k WHERE k.id=r.id)`
	switch view {
	case "all":
		return "1"
	case "active":
		return `r.state IN ` + activeStates
	case "review":
		return held + " AND NOT " + acked
	case "finished":
		return `r.state IN ('succeeded','failed','cancelled') OR (` + held + " AND " + acked + ")"
	default:
		return "0"
	}
}

// Finish the read transaction before consulting the inventory. The queue
// uses a single connection, and site inspection may need to wait.
func (q *Queue) historyRows(ctx context.Context, v visitor, view string, size int, before int64, page *management.JobPage) ([]historyRow, string, error) {
	tx, err := q.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	predicate := historyPredicate(view)
	var whose []any
	if !v.administrator() {
		predicate = "(" + predicate + ") AND " + ownJobs(jobSite, "?1", "?2", "?3")
		whose = []any{v.ownList(), v.id, v.knownList()}
	}
	count := "SELECT count(*) FROM requests r"
	if predicate != "1" {
		count += " WHERE " + predicate
	}
	if err = tx.QueryRowContext(ctx, count, whose...).Scan(&page.Total); err != nil {
		return nil, "", err
	}
	query := historySelect
	// Finished is normally most of the queue. Walk rowid in order instead
	// of sorting the full union of matching state-index entries.
	if view == "finished" {
		query += " NOT INDEXED"
	}
	// The numbers 1 to 3 belong to the predicate, also where it does not use them.
	if whose == nil {
		whose = []any{nil, nil, nil}
	}
	query = strings.Replace(query, "r.result=?", "r.result=?4", 1)
	rows, err := tx.QueryContext(ctx, query+` WHERE r.rowid<?5 AND (`+predicate+`) ORDER BY r.rowid DESC LIMIT ?6`,
		append(whose, BackupStorageFailure, before, size+1)...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var picked []historyRow
	for rows.Next() {
		if len(picked) == size {
			return picked, picked[size-1].id, rows.Err()
		}
		var h historyRow
		if err = rows.Scan(h.dest()...); err != nil {
			return nil, "", err
		}
		picked = append(picked, h)
	}
	return picked, "", rows.Err()
}

func (q *Queue) jobHistory(ctx context.Context, reader managementReader, v visitor, view string, size int, before int64, sign func(string) string) (*management.JobPage, error) {
	page := &management.JobPage{}
	picked, last, err := q.historyRows(ctx, v, view, size, before, page)
	if err != nil {
		return nil, err
	}
	if page.Items, err = q.projectJobs(ctx, reader, picked); err != nil {
		return nil, err
	}
	if backup.ValidID(last) {
		page.NextCursor = sign(last)
	}
	return page, nil
}

// siteActivity is the short list on a site's overview.
func (q *Queue) siteActivity(ctx context.Context, reader managementReader, environment string) (*management.JobPage, error) {
	rows, err := q.store.db.QueryContext(ctx, `SELECT * FROM (`+historySelect+`) WHERE environment=? ORDER BY rowid DESC LIMIT 4`, BackupStorageFailure, environment)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var picked []historyRow
	for rows.Next() {
		var h historyRow
		if err = rows.Scan(h.dest()...); err != nil {
			return nil, err
		}
		picked = append(picked, h)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	page := &management.JobPage{Total: len(picked)}
	page.Items, err = q.projectJobs(ctx, reader, picked)
	return page, err
}

func (q *Queue) projectJobs(ctx context.Context, reader managementReader, picked []historyRow) ([]management.JobSummary, error) {
	batch, ok := reader.(siteBatchReader)
	if !ok {
		return nil, errors.New("inventory unavailable")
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
	who, err := q.store.people(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]management.JobSummary, 0, len(picked))
	for i, h := range picked {
		items = append(items, h.summary(active[i], who))
	}
	return items, nil
}
