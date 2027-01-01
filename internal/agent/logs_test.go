// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/management"
)

type logFixture struct {
	*actionFixture
	mu     sync.Mutex
	asked  []string
	before time.Time
	text   []byte
	err    error
	hold   chan struct{}
	file   *os.File
	ended  chan error
}

func (f *logFixture) ManagementLogSearch(_ context.Context, id string, q management.LogQuery, until, now time.Time) (management.LogRows, time.Time, error) {
	f.asked = append(f.asked, fmt.Sprint(id, " ", q.Source, " ", q.Search, " ", until.Format(time.RFC3339Nano)))
	return management.LogRows{Status: "ok", Rows: []management.LogRow{}}, f.before, f.err
}

func (f *logFixture) ManagementLogExport(ctx context.Context, _ string, _ management.LogQuery, _ time.Time) (*os.File, int64, error) {
	if f.hold != nil {
		select {
		case <-f.hold:
		case <-ctx.Done():
			f.ended <- ctx.Err()
			return nil, 0, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, 0, f.err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	path := filepath.Join(os.TempDir(), fmt.Sprintf("ks-export-%p", f))
	if err := os.WriteFile(path, f.text, 0600); err != nil {
		return nil, 0, err
	}
	defer os.Remove(path)
	file, err := os.Open(path)
	f.file = file
	return file, int64(len(f.text)), err
}

func logRequests(t *testing.T) (*authLab, *logFixture, management.Request) {
	t.Helper()
	l, a, r := actionLab(t)
	f := &logFixture{actionFixture: a, ended: make(chan error, 1)}
	l.queue.host = f
	r.Key, r.Revision = "", nil
	r.Target = a.binding.Environment
	return l, f, r
}

func (l *authLab) exported(t *testing.T) string {
	t.Helper()
	rows, err := l.queue.store.db.Query("SELECT event,request,outcome FROM audit WHERE event LIKE 'logs-export.%' ORDER BY seq")
	must(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var event, day, outcome string
		must(t, rows.Scan(&event, &day, &outcome))
		out = append(out, event+" "+day+" "+outcome)
	}
	return strings.Join(out, ", ")
}

func TestLogSearch(t *testing.T) {
	l, f, r := logRequests(t)
	day := l.now().UTC().Truncate(24 * time.Hour)
	ask := func(day time.Time, search, cursor string) management.Request {
		r.Action = management.LogSearch
		r.Body = fmt.Appendf(nil, `{"source":"access","day":%q,"search":%q,"lines":100,"cursor":%q}`, day.Format(time.DateOnly), search, cursor)
		return r
	}
	if res := l.check(ask(day, "x", ""), management.LogSearch); res.LogRows.NextCursor != "" || f.asked[0] != r.Target+" access x "+l.now().UTC().Format(time.RFC3339Nano) {
		t.Fatal(f.asked, res.LogRows)
	}
	// A page of an earlier day ends with that day, and its cursor goes on there.
	old := day.AddDate(0, 0, -3)
	f.before = old.Add(time.Hour)
	next := l.check(ask(old, "x", ""), management.LogSearch).LogRows.NextCursor
	l.check(ask(old, "x", next), management.LogSearch)
	if !strings.HasSuffix(f.asked[1], old.AddDate(0, 0, 1).Format(time.RFC3339Nano)) || !strings.HasSuffix(f.asked[2], f.before.Format(time.RFC3339Nano)) {
		t.Fatal(f.asked)
	}
	l.check(ask(old, "y", next), "invalid")
	l.check(ask(day, "x", next), "invalid")
	l.check(ask(day.AddDate(0, 0, 1), "x", ""), "invalid")
	l.logReads.Lock()
	l.check(ask(day, "x", ""), "busy")
	l.logReads.Unlock()
	f.err = Refusal("logs_slow")
	l.check(ask(day, "x", ""), "logs_slow")
	bad := ask(day, "x", "")
	bad.Proof = "other"
	l.check(bad, "csrf")
	bad = ask(day, "x", "")
	bad.Session = "other"
	l.check(bad, "session")
}

func TestLogExport(t *testing.T) {
	l, f, r := logRequests(t)
	day := l.now().UTC().Format(time.DateOnly)
	start := r
	start.Action, start.Body = management.LogExport, fmt.Appendf(nil, `{"source":"access","day":%q,"search":"private text","format":"text"}`, day)
	page := func(id string, offset int) management.Request {
		r.Action, r.Body = management.LogExportPage, fmt.Appendf(nil, `{"exportId":%q,"offset":%d}`, id, offset)
		return r
	}
	ready := func(id string) *management.LogExportState {
		t.Helper()
		for range 500 {
			res := l.handle(t.Context(), page(id, 0))
			if res.LogExport == nil {
				t.Fatal(res.Code)
			}
			if res.LogExport.State == "ready" {
				return res.LogExport
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatal("never ready")
		return nil
	}
	f.text = bytes.Repeat([]byte("0123456789abcdef"), management.LogPiece/16*2)
	f.text = append(f.text, "end"...)
	id := l.check(start, management.LogExport).LogExport.ID
	first := ready(id)
	if first.Total != int64(len(f.text)) || first.End || len(first.Data) != management.LogPiece {
		t.Fatal(first.Total, first.End, len(first.Data))
	}
	got := first.Data
	for last := first; !last.End; got = append(got, last.Data...) {
		last = l.check(page(id, len(got)), management.LogExportPage).LogExport
	}
	if !bytes.Equal(got, f.text) {
		t.Fatal(len(got))
	}
	// Nothing is left of it, and the audit trail has the whole story.
	l.check(page(id, 0), "export_incomplete")
	if _, err := f.file.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
	if got := l.exported(t); got != "logs-export.access "+day+" started, logs-export.access "+day+" complete" {
		t.Fatal(got)
	}
	events, err := l.queue.store.auditEvents(t.Context(), everything, auditFilter{}, 25)
	must(t, err)
	raw, _ := json.Marshal(events)
	if bytes.Count(raw, []byte(`"logs-export.access"`)) != 2 || bytes.Contains(raw, []byte("private")) {
		t.Fatal(string(raw))
	}

	// A failed export and one that is too large give nothing.
	for _, tc := range []struct {
		err  error
		code string
	}{{errors.New("a file is broken"), "export_incomplete"}, {Refusal("export_too_large"), "export_too_large"}} {
		f.err = tc.err
		id = l.check(start, management.LogExport).LogExport.ID
		res := l.handle(t.Context(), page(id, 0))
		for i := 0; i < 500 && res.LogExport != nil; i++ {
			time.Sleep(2 * time.Millisecond)
			res = l.handle(t.Context(), page(id, 0))
		}
		if res.Code != tc.code {
			t.Fatal(res.Code)
		}
	}
	f.err = nil

	// Stopped while it is written. A second one of the same session replaces it.
	f.hold = make(chan struct{})
	id = l.check(start, management.LogExport).LogExport.ID
	r.Action, r.Body = management.LogExportStop, fmt.Appendf(nil, `{"exportId":%q}`, id)
	l.check(r, management.LogExportStop)
	if err := <-f.ended; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	l.check(page(id, 0), "export_incomplete")
	id = l.check(start, management.LogExport).LogExport.ID
	second := l.check(start, management.LogExport).LogExport.ID
	<-f.ended
	l.check(page(id, 0), "export_incomplete")
	if res := l.check(page(second, 0), management.LogExportPage); res.LogExport.State != "preparing" {
		t.Fatal(res.LogExport.State)
	}
	// Another session gets neither the file nor a place for its own.
	l.export.session[0]++
	l.check(page(second, 0), "export_incomplete")
	l.check(start, "busy")
	l.export.session[0]--
	r.Action, r.Body = management.LogExportStop, fmt.Appendf(nil, `{"exportId":%q}`, second)
	l.check(r, management.LogExportStop)
	if got := l.exported(t); !strings.HasSuffix(got, "started, logs-export.access "+day+" stopped") || strings.Count(got, "started") != 6 || strings.Count(got, ",") != 11 {
		t.Fatal(got)
	}
}
