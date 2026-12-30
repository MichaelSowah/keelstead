// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestLogRequests(t *testing.T) {
	id := uuid.NewString()
	const search = `{"source":"access","day":"2026-12-29","search":"GET /a","lines":100,"cursor":""}`
	const export = `{"source":"all","day":"2026-12-29","search":"","format":"json"}`
	page := `{"exportId":"` + id + `","offset":2097152}`
	for _, tc := range []struct{ path, key, body, action, field string }{
		{"search", "", search, LogSearch, ""},
		{"search", setupKey, search, "invalid_post", ""},
		{"search", "", strings.Replace(search, `,"cursor":""`, "", 1), "invalid_post", ""},
		{"search", "", strings.Replace(search, `""}`, `"x"}`, 1), "invalid_post", ""},
		{"search", "", strings.Replace(search, "access", "root", 1), "invalid_post", "source"},
		{"search", "", strings.Replace(search, "2026-12-29", "today", 1), "invalid_post", "day"},
		{"search", "", strings.Replace(search, "2026-12-29", "2026-02-30", 1), "invalid_post", "day"},
		{"search", "", strings.Replace(search, "100", "101", 1), "invalid_post", "lines"},
		{"search", "", strings.Replace(search, "GET /a", strings.Repeat("a", 201), 1), "invalid_post", "search"},
		{"search", "", strings.Replace(search, "GET /a", `a\u0000`, 1), "invalid_post", "search"},
		{"export", "", export, LogExport, ""},
		{"export", "", strings.Replace(export, `"json"`, `"csv"`, 1), "invalid_post", "format"},
		{"export", "", search, "invalid_post", ""},
		{"export/page", "", page, LogExportPage, ""},
		{"export/page", "", strings.Replace(page, "2097152", "-1", 1), "invalid_post", ""},
		{"export/page", "", strings.Replace(page, id, "x", 1), "invalid_post", ""},
		{"export/stop", "", `{"exportId":"` + id + `"}`, LogExportStop, ""},
		{"export/stop", "", page, "invalid_post", ""},
		{"other", "", search, "invalid_post", ""},
	} {
		w := setupPost("environments/"+routingSite+"/logs/"+tc.path, tc.key, []byte(tc.body), func(q *Request) Response {
			if q.Action != tc.action || q.Action != "invalid_post" && (q.Target != routingSite || !bytes.Equal(q.Body, []byte(tc.body))) {
				t.Errorf("%s %s: %s", tc.path, tc.body, q.Action)
			}
			return Response{Code: "invalid"}
		})
		if strings.Contains(w.Body.String(), `"field"`) != (tc.field != "") || !strings.Contains(w.Body.String(), tc.field) {
			t.Errorf("%s: %s", tc.body, w.Body)
		}
	}
	for code, status := range map[string]int{LogSearch: 200, LogExportPage: 200, "logs_slow": 409, "export_incomplete": 409, "export_too_large": 413} {
		w := setupPost("environments/"+routingSite+"/logs/search", "", []byte(search), func(*Request) Response {
			return Response{Code: code, LogRows: &LogRows{Status: "ok"}, LogExport: &LogExportState{State: "ready", Data: []byte("a")}}
		})
		if w.Code != status {
			t.Errorf("%s: %d %s", code, w.Code, w.Body)
		}
	}
}

// The largest answers fit into one reply of the agent.
func TestLogReplies(t *testing.T) {
	rows := &LogRows{Status: "ok", NextCursor: strings.Repeat("0", LogCursorSize)}
	for range 10000 {
		rows.Rows = append(rows.Rows, LogRow{Time: "2026-12-20T23:59:59.999999999Z", Source: ApplicationLogs, Status: "err", Text: strings.Repeat("<", LogBytes/6/10000)})
	}
	for _, r := range []Response{{LogRows: rows}, {LogExport: &LogExportState{ID: uuid.NewString(), Data: make([]byte, LogPiece)}}} {
		if b, err := json.Marshal(r); err != nil || len(b) >= MaxReply-1024 {
			t.Error(len(b), err)
		}
	}
}
