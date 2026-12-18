// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const pageSize = 25

// No mutation, raw inventory, CLI job or arbitrary database interface.
type managementReader interface {
	ManagementList(context.Context, string, int) ([]management.Summary, error)
	ManagementEnvironment(context.Context, string) (management.Environment, error)
	ManagementTarget(context.Context, string, string, string, string) error
}

func (a *authenticator) cursor(actor, id string) string {
	return id + "." + base64.RawURLEncoding.EncodeToString(a.s.mac("cursor/"+actor, []byte(id)))
}

func (a *authenticator) read(ctx context.Context, r management.Request) (management.Response, error) {
	var res management.Response
	d := digest(r.Session)
	actor, _, err := a.authenticated(ctx, d, true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return res, err
	}
	if !backup.ValidID(actor) {
		return a.deny(ctx, "session"), nil
	}
	reader, ok := a.queue.host.(managementReader)
	if !ok {
		return res, errors.New("inventory unavailable")
	}
	if len(r.Password) != 0 || r.Action != "environments" && r.Cursor != "" || r.Action == "environments" && r.Target != "" {
		return a.deny(ctx, "invalid"), nil
	}
	if r.Action != "environments" && !backup.ValidID(r.Target) {
		return a.deny(ctx, "invalid"), nil
	}
	switch r.Action {
	case "environments":
		var after string
		if r.Cursor != "" {
			after, _, _ = strings.Cut(r.Cursor, ".")
			if !backup.ValidID(after) || !hmac.Equal([]byte(r.Cursor), []byte(a.cursor(actor, after))) {
				return a.deny(ctx, "invalid"), nil
			}
		}
		var page management.Page
		page.Items, err = reader.ManagementList(ctx, after, pageSize+1)
		if len(page.Items) > pageSize {
			page.Items = page.Items[:pageSize]
			page.NextCursor = a.cursor(actor, page.Items[pageSize-1].ID)
		}
		if page.Items == nil {
			page.Items = []management.Summary{}
		}
		res.Page = &page
	case "environment":
		var env management.Environment
		env, err = reader.ManagementEnvironment(ctx, r.Target)
		if err == nil && env.ID != r.Target {
			err = site.ErrMissing
		}
		res.Environment = &env
	case "job":
		res.Job, err = a.queue.managementJob(ctx, reader, actor, r.Target)
	}
	if errors.Is(err, site.ErrMissing) {
		return a.deny(ctx, "not_found"), nil
	}
	if err != nil {
		return management.Response{}, err
	}
	// Drop a result if the operator logged out, reset access or disabled
	// management while Docker or the inventory was being inspected.
	current, _, err := a.authenticated(ctx, d, false)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (current != actor || a.authority() != r.Host) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return management.Response{}, err
	}
	res.Code = r.Action
	return res, nil
}

func resultCodes(state string) (string, string) {
	switch state {
	case "queued", "waiting", "running":
		return state, "pending"
	case Success:
		return state, "completed"
	case Failed:
		return state, "failed"
	case Cancelled:
		return state, "cancelled"
	case Review, Switched, "incompatible":
		return state, "review_required"
	default:
		return "unknown", "unknown"
	}
}

func (q *Queue) lockForRead(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	for !q.mu.TryLock() {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
	}
	return true
}

func (q *Queue) managementJob(ctx context.Context, reader managementReader, actor, id string) (*management.JobStatus, error) {
	var domain, state string
	var storage bool
	var b Binding
	out := management.JobStatus{ID: id, WaitCode: "none"}
	err := q.store.db.QueryRowContext(ctx, `SELECT domain,state,result=?,revision,
 json_extract(binding,'$.Server'),json_extract(binding,'$.Inventory'),json_extract(binding,'$.Environment')
 FROM requests WHERE id=? AND actor=? AND operation='backup'
 UNION ALL SELECT domain,state,0,revision,server,inventory,environment FROM api_backups WHERE job=? AND actor=? LIMIT 1`, BackupStorageFailure, id, actor, id, actor).Scan(&domain, &state, &storage, &out.Revision, &b.Server, &b.Inventory, &b.Environment)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, site.ErrMissing
	}
	if err != nil {
		return nil, err
	}
	if !backup.ValidID(b.Server) || !backup.ValidID(b.Inventory) || !backup.ValidID(b.Environment) || domain == "" {
		return nil, site.ErrMissing
	}
	if err = reader.ManagementTarget(ctx, b.Server, b.Inventory, b.Environment, domain); err != nil {
		return nil, err
	}
	out.EnvironmentID = b.Environment
	out.State, out.ResultCode = resultCodes(state)
	if state == Failed && storage {
		out.ResultCode = "storage"
	}
	switch state {
	case "queued":
		out.BlocksLaterChanges = true
		err = q.queuedRead(ctx, actor, b, &out)
	case "waiting":
		out.BlocksLaterChanges = true
		if !q.lockForRead(ctx) {
			return nil, errors.New("dispatcher busy")
		}
		out.WaitCode = "unknown"
		if q.capture != nil && q.capture.ID == id {
			switch q.captureWait {
			case "writer", "backup_slot":
				out.WaitCode = q.captureWait
			}
		}
		q.mu.Unlock()
	case "running":
		_, out.BlocksLaterChanges = q.reservations()[b.Environment]
	case Review, Switched:
		err = q.store.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM review_holds WHERE id=?)", id).Scan(&out.BlocksLaterChanges)
		if out.BlocksLaterChanges {
			out.HoldID = id
			out.WaitCode = "review_hold"
		}
	case "incompatible":
		out.WaitCode = "unknown"
	case Success, Failed, Cancelled:
	default:
		out.BlocksLaterChanges = true
		out.WaitCode = "unknown"
	}
	return &out, err
}

func (q *Queue) queuedRead(ctx context.Context, actor string, b Binding, out *management.JobStatus) error {
	reserved := q.reservations()
	busy, err := json.Marshal(reserved)
	if err != nil {
		return err
	}
	var hold string
	var own, earlier, siteBusy, executor bool
	err = q.store.db.QueryRowContext(ctx, dispatchSQL+`SELECT coalesce(hold,''),
 EXISTS(SELECT 1 FROM requests h WHERE h.id=c.hold AND h.actor=? AND h.operation='backup'
 AND json_extract(h.binding,'$.Server')=? AND json_extract(h.binding,'$.Inventory')=?
 AND json_extract(h.binding,'$.Environment')=? AND h.domain=(SELECT domain FROM requests WHERE id=c.id)),
 earlier IS NOT NULL,reserved IS NOT NULL,executor IS NOT NULL FROM candidates c WHERE id=?`, string(busy), actor, b.Server, b.Inventory, b.Environment, out.ID).Scan(&hold, &own, &earlier, &siteBusy, &executor)
	if errors.Is(err, sql.ErrNoRows) {
		out.WaitCode = "unknown"
		return nil
	}
	if err != nil {
		return err
	}
	if !q.lockForRead(ctx) {
		return errors.New("dispatcher busy")
	}
	defer q.mu.Unlock()
	switch {
	case hold != "":
		out.WaitCode = "review_hold"
		if own && backup.ValidID(hold) {
			out.HoldID = hold
		}
	case earlier:
		out.WaitCode = "older_job"
	case siteBusy:
		out.WaitCode = "site_reserved"
	case executor:
		out.WaitCode = "backup_slot"
	case q.stopping:
		out.WaitCode = "unknown"
	case q.paused:
		out.WaitCode = "paused"
	case q.reason != "":
		out.WaitCode = "dispatch_blocked"
	}
	return nil
}

// The coordinator reports the resource directly. The CLI's human-readable
// admission message is neither persisted here nor used to infer a wait code.
type captureWaitKey struct{}

func ReportCaptureWait(ctx context.Context, slotAcquired bool) {
	if fn, ok := ctx.Value(captureWaitKey{}).(func(bool)); ok {
		fn(slotAcquired)
	}
}
