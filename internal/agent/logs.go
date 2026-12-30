// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
)

type logHost interface {
	// ManagementLogSearch reads one page of the day of the query, up to, not
	// including, until. A zero time says that there are no older lines.
	ManagementLogSearch(ctx context.Context, id string, q management.LogQuery, until, now time.Time) (management.LogRows, time.Time, error)
	// ManagementLogExport writes the whole export. The caller closes the file.
	ManagementLogExport(ctx context.Context, id string, q management.LogQuery, now time.Time) (*os.File, int64, error)
}

const (
	// exportTime is how long an export may take to write.
	exportTime = 10 * time.Minute
	// exportIdle ends an export that nobody reads any more.
	exportIdle = 2 * time.Minute
)

// logExport is the one export of this server. Another session has to wait.
type logExport struct {
	id, actor, target string
	source, day       string
	session           [32]byte
	cancel            context.CancelFunc
	idle              *time.Timer
	// use keeps the file open while a piece of it is read.
	use  sync.Mutex
	done bool
	file *os.File
	size int64
	err  error
}

// close may be called more than once.
func (x *logExport) close() {
	x.cancel()
	x.idle.Stop()
	x.use.Lock()
	defer x.use.Unlock()
	if x.file != nil {
		x.file.Close()
		x.file = nil
	}
	x.done = true
}

// siteLogs reads and exports the logs of a site. The caller has checked only
// the origin.
func (a *authenticator) siteLogs(ctx context.Context, r management.Request) (management.Response, error) {
	var empty management.Response
	d := digest(r.Session)
	actor, _, err := a.authenticated(ctx, d, true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	q, _, ok := management.ParseLogs(r.Action, r.Body)
	if !ok || !backup.ValidID(actor) || !backup.ValidID(r.Target) || r.Key != "" || r.Cursor != "" || r.Revision != nil || len(r.Password) != 0 {
		return a.deny(ctx, "invalid"), nil
	}
	host, ok := a.queue.host.(logHost)
	if !ok {
		return empty, errors.New("logs unavailable")
	}
	res := management.Response{Code: r.Action}
	switch r.Action {
	case management.LogSearch:
		res.LogRows, err = a.searchLogs(ctx, host, d, r.Target, q)
	case management.LogExport:
		res.LogExport, err = a.startLogs(ctx, host, d, actor, r.Target, q)
	case management.LogExportPage:
		res.LogExport, err = a.logPiece(ctx, d, r.Target, q)
	default:
		res.LogExport, err = a.stopLogs(ctx, d, r.Target, q.ID)
	}
	if err != nil {
		res = a.deny(ctx, planError(err))
		if res.Code == "busy" {
			res.Retry = 1
		}
		return res, nil
	}
	// The session may have ended while the logs were read.
	if current, _, e := a.authenticated(ctx, d, false); e != nil || current != actor || a.authority() != r.Host {
		return a.deny(ctx, "session"), nil
	}
	return res, nil
}

// searchLogs reads one page. As for logs, a cursor is bound to the session, the
// site and everything that was asked for.
func (a *authenticator) searchLogs(ctx context.Context, host logHost, d [32]byte, target string, q management.LogQuery) (*management.LogRows, error) {
	now := a.now().UTC()
	view := strings.Join([]string{"search", q.Source, q.Day, strconv.Itoa(q.Lines), q.Search}, "/")
	until := q.Start().Add(24 * time.Hour)
	if now.Before(until) {
		until = now
	}
	if q.Cursor != "" {
		stamp, _, _ := strings.Cut(q.Cursor, ".")
		nanos, err := strconv.ParseInt(stamp, 10, 64)
		if err != nil || !hmac.Equal([]byte(q.Cursor), []byte(a.logCursor(d, target, view, nanos))) {
			return nil, Refusal("invalid")
		}
		until = time.Unix(0, nanos).UTC()
	}
	if until.Before(q.Start()) {
		return nil, Refusal("invalid")
	}
	if !a.logReads.TryLock() {
		return nil, Refusal("busy")
	}
	defer a.logReads.Unlock()
	page, before, err := host.ManagementLogSearch(ctx, target, q, until, now)
	if err != nil {
		return nil, err
	}
	if before.After(q.Start()) {
		page.NextCursor = a.logCursor(d, target, view, before.UnixNano())
	}
	return &page, nil
}

// auditLogs records an export. The row has no column for the day, which stands
// in place of the request.
func (a *authenticator) auditLogs(ctx context.Context, x *logExport, outcome string) error {
	_, err := a.s.db.ExecContext(ctx, "INSERT INTO audit(actor,event,target,request,outcome) VALUES(?,?,?,?,?)",
		x.actor, management.LogExportEvent(x.source), x.target, x.day, outcome)
	return err
}

// startLogs begins to write the export. Nothing leaves the server before the
// audit trail knows of it.
func (a *authenticator) startLogs(ctx context.Context, host logHost, d [32]byte, actor, target string, q management.LogQuery) (*management.LogExportState, error) {
	now := a.now().UTC()
	if now.Before(q.Start()) {
		return nil, Refusal("invalid")
	}
	a.exportsMu.Lock()
	defer a.exportsMu.Unlock()
	if old := a.export; old != nil {
		if old.session != d {
			return nil, Refusal("busy")
		}
		a.endLogsLocked(old, "stopped")
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), exportTime)
	x := &logExport{id: uuid.NewString(), actor: actor, target: target, source: q.Source, day: q.Day, session: d, cancel: cancel}
	if err := a.auditLogs(ctx, x, "started"); err != nil {
		cancel()
		return nil, err
	}
	x.idle = time.AfterFunc(exportIdle, func() { a.endLogs(x, "stopped") })
	a.export = x
	go func() {
		f, size, err := host.ManagementLogExport(work, target, q, now)
		x.use.Lock()
		defer x.use.Unlock()
		if x.done { // It was stopped meanwhile.
			if f != nil {
				f.Close()
			}
			return
		}
		x.done, x.file, x.size, x.err = true, f, size, err
	}()
	return &management.LogExportState{ID: x.id, State: "preparing"}, nil
}

func (a *authenticator) endLogs(x *logExport, outcome string) {
	a.exportsMu.Lock()
	defer a.exportsMu.Unlock()
	a.endLogsLocked(x, outcome)
}

// endLogsLocked records how an export ended, once.
func (a *authenticator) endLogsLocked(x *logExport, outcome string) {
	if a.export != x {
		return
	}
	a.export = nil
	x.close()
	_ = a.auditLogs(context.Background(), x, outcome)
}

// ownLogs finds the export of this session.
func (a *authenticator) ownLogs(d [32]byte, target, id string) (*logExport, error) {
	a.exportsMu.Lock()
	defer a.exportsMu.Unlock()
	if x := a.export; x != nil && x.id == id && x.session == d && x.target == target {
		x.idle.Reset(exportIdle)
		return x, nil
	}
	return nil, Refusal("export_incomplete")
}

func (a *authenticator) logPiece(_ context.Context, d [32]byte, target string, q management.LogQuery) (*management.LogExportState, error) {
	x, err := a.ownLogs(d, target, q.ID)
	if err != nil {
		return nil, err
	}
	out, outcome, err := x.piece(q.Offset)
	if outcome != "" {
		a.endLogs(x, outcome)
	}
	return out, err
}

// piece reads the part at an offset. The outcome is empty while the export
// goes on.
func (x *logExport) piece(offset int64) (*management.LogExportState, string, error) {
	x.use.Lock()
	defer x.use.Unlock()
	out := &management.LogExportState{ID: x.id, State: "preparing"}
	switch {
	case !x.done:
		return out, "", nil
	case x.err != nil:
		if code := planError(x.err); code == "export_too_large" || code == "insufficient_storage" || code == "not_found" {
			return nil, code, Refusal(code)
		}
		return nil, "failed", Refusal("export_incomplete")
	case x.file == nil:
		return nil, "", Refusal("export_incomplete")
	case offset > x.size:
		return nil, "", Refusal("invalid")
	}
	out.State, out.Offset, out.Total = "ready", offset, x.size
	out.Data = make([]byte, min(management.LogPiece, x.size-offset))
	if n, err := x.file.ReadAt(out.Data, offset); n != len(out.Data) || err != nil && err != io.EOF {
		return nil, "failed", Refusal("export_incomplete")
	}
	if out.End = offset+int64(len(out.Data)) == x.size; out.End {
		return out, "complete", nil
	}
	return out, "", nil
}

func (a *authenticator) stopLogs(_ context.Context, d [32]byte, target, id string) (*management.LogExportState, error) {
	if x, err := a.ownLogs(d, target, id); err == nil {
		a.endLogs(x, "stopped")
	}
	return &management.LogExportState{ID: id, State: "stopped"}, nil
}
