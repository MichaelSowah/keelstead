// SPDX-License-Identifier: AGPL-3.0-only
package agent

import (
	"bytes"
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
)

// Only numeric bounds travel in the cursor. Revalidate the session at
// both ends of every bounded read. No transaction crosses an HTTP call.
type exportBounds struct {
	Cutoff, Until          int64
	Last, End, Count, Sent [2]int64
}

func (a *authenticator) exportCursor(d [32]byte, win exportBounds) string {
	data, _ := json.Marshal(win)
	sig := a.s.mac("audit/window/v1", append(d[:], data...))
	return base64.RawURLEncoding.EncodeToString(append(sig, data...))
}
func (a *authenticator) exportWindow(ctx context.Context, d [32]byte, r management.Request) (exportBounds, error) {
	var w exportBounds
	if r.Action == "export_page" {
		raw, e := base64.RawURLEncoding.DecodeString(r.Cursor)
		if e != nil || len(raw) <= 32 || json.Unmarshal(raw[32:], &w) != nil || !hmac.Equal([]byte(a.exportCursor(d, w)), []byte(r.Cursor)) || w.Until <= a.now().Unix() {
			return w, errAction
		}
		return w, nil
	}
	tx, e := a.s.db.BeginTx(ctx, nil)
	if e != nil {
		return w, e
	}
	defer tx.Rollback()
	v, ok := visiting(ctx)
	if !ok {
		return w, errAction
	}
	gen, e := stillAllowed(ctx, tx, d, v.id, a.now().Unix())
	if e != nil {
		return w, e
	}
	a.mu.Lock()
	valid := a.validGrantLocked(d, gen, false, r.Key, "audit-export", r.Target, r.Cursor)
	if valid {
		delete(a.grants, d)
		a.dropReviewLocked(d)
	}
	a.mu.Unlock()
	if !valid {
		return w, errAction
	}
	if e = tx.QueryRowContext(ctx, "SELECT unixepoch()").Scan(&w.Cutoff); e != nil {
		return w, e
	}
	w.Until = a.now().Add(5 * time.Minute).Unix()
	for n, query := range []string{
		"SELECT coalesce(max(seq),0),count(*) FROM audit WHERE at>?-7776000 AND " + ownAudit("?2", "?3"),
		"SELECT coalesce(max(rowid),0),count(*) FROM denials WHERE minute>?/60-1440 AND ?2 AND ?3=?3",
	} {
		if e = tx.QueryRowContext(ctx, query, w.Cutoff, v.administrator(), v.ownList()).Scan(&w.End[n], &w.Count[n]); e != nil {
			return w, e
		}
	}
	return w, tx.Commit()
}
func (a *authenticator) exportRows(ctx context.Context, d [32]byte, w exportBounds) (*management.ExportChunk, error) {
	var buf bytes.Buffer
	v, ok := visiting(ctx)
	if !ok {
		return nil, errAction
	}
	who, e := a.s.people(ctx)
	if e != nil {
		return nil, e
	}
	for n, query := range []string{
		"SELECT seq,at,actor,event,target,revision,request,job,outcome,0 FROM audit WHERE seq>? AND seq<=? AND at>?-7776000 AND " + ownAudit("?4", "?5") + " ORDER BY seq LIMIT 64",
		"SELECT rowid,minute*60,'anonymous','denial','',0,'','',reason,total FROM denials WHERE rowid>? AND rowid<=? AND minute>?/60-1440 AND ?4 AND ?5=?5 ORDER BY rowid LIMIT 64",
	} {
		if w.Sent[n] == w.Count[n] {
			continue
		}
		rows, e := a.s.db.QueryContext(ctx, query, w.Last[n], w.End[n], w.Cutoff, v.administrator(), v.ownList())
		if e != nil {
			return nil, e
		}
		before := w.Sent[n]
		for rows.Next() {
			var r auditRow
			var seq, at int64
			if e = rows.Scan(&seq, &at, &r.Actor, &r.Event, &r.Target, &r.Revision, &r.Request, &r.Job, &r.Outcome, &r.Count); e != nil {
				rows.Close()
				return nil, e
			}
			r.name()
			r.names(who)
			r.Time = time.Unix(at, 0).UTC().Format(time.RFC3339)
			line, e := json.Marshal(r)
			if e != nil || len(line) > 2048 {
				rows.Close()
				return nil, errAction
			}
			if buf.Len()+len(line)+1 > 8000 {
				break
			}
			buf.Write(line)
			buf.WriteByte('\n')
			w.Last[n] = seq
			w.Sent[n]++
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return nil, e
		}
		if w.Sent[n] == before || w.Sent[n] > w.Count[n] || (w.Sent[n] == w.Count[n]) != (w.Last[n] == w.End[n]) {
			return nil, errAction
		}
		break
	}
	page := &management.ExportChunk{Text: buf.String(), Total: w.Count[0] + w.Count[1], Sent: w.Sent[0] + w.Sent[1]}
	if page.Sent < page.Total {
		page.Cursor = a.exportCursor(d, w)
	}
	return page, nil
}
func (a *authenticator) dashboardExport(ctx context.Context, r management.Request) (management.Response, error) {
	var out management.Response
	d := digest(r.Session)
	actor, _, e := a.authenticated(ctx, d, true)
	if errors.Is(e, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if e != nil {
		return out, e
	}
	if !hmac.Equal([]byte(a.proof("session", r.Session)), []byte(r.Proof)) {
		return a.deny(ctx, "csrf"), nil
	}
	if len(r.Body) > 0 || len(r.Password) > 0 || r.Revision != nil || len(r.Cursor) > 1024 {
		return a.deny(ctx, "invalid"), nil
	}
	switch r.Action {
	case "export_preview":
		if r.Target != "" || r.Cursor != "" || r.Key != "" {
			return a.deny(ctx, "invalid"), nil
		}
		id := uuid.NewString()
		plan := hex.EncodeToString(a.s.mac("audit/export/v1", append(d[:], id...)))
		a.reviewed(d, id, "audit-export", plan)
		return management.Response{Code: "audit_chunk", Export: &management.ExportChunk{ID: id, Plan: plan}}, nil
	case "export_start":
		if !backup.ValidID(r.Target) || !backup.ValidID(r.Key) || !management.PlanHash.MatchString(r.Cursor) {
			return a.deny(ctx, "invalid"), nil
		}
	case "export_page":
		if r.Target != "" || r.Key != "" || r.Cursor == "" {
			return a.deny(ctx, "invalid"), nil
		}
	default:
		return a.deny(ctx, "invalid"), nil
	}
	w, e := a.exportWindow(ctx, d, r)
	if e == nil {
		out.Export, e = a.exportRows(ctx, d, w)
	}
	if errors.Is(e, errAction) {
		return a.deny(ctx, "stale_plan"), nil
	}
	if e != nil {
		return out, e
	}
	if current, _, e := a.authenticated(ctx, d, false); e != nil || actor != current || r.Host != a.authority() || w.Until <= a.now().Unix() {
		return a.deny(ctx, "session"), nil
	}
	out.Code = "audit_chunk"
	return out, nil
}
