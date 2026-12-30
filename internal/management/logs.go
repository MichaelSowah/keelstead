// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The logs of a site are read and exported with a POST, so that the text of a
// search is in no address and in no log. An export changes nothing. It is
// written once on the server and handed out in pieces, because an answer has
// to be finished within a minute.
const (
	LogSearch     = "logs_search"
	LogExport     = "logs_export"
	LogExportPage = "logs_export_page"
	LogExportStop = "logs_export_stop"
)

// The sources of the logs of a site. AllLogs is every one of them in one order
// of time.
const (
	AllLogs         = "all"
	ApplicationLogs = "application"
	AccessLogs      = "access"
	ErrorLogs       = "errors"
	CaddyLogs       = "caddy"
	WorkerLogs      = "worker"
	CronSource      = "cron"
)

// LogNames is how a page and an exported file call a source.
var LogNames = map[string]string{
	ApplicationLogs: "Application", AccessLogs: "Access", ErrorLogs: "Error logs",
	CaddyLogs: "Caddy", WorkerLogs: "Worker", CronSource: "Cron jobs",
}

// The logs routes of a site, by the end of their path.
var logPaths = map[string]string{
	"logs/search": LogSearch, "logs/export": LogExport,
	"logs/export/page": LogExportPage, "logs/export/stop": LogExportStop,
}

// LogExportEvent is how the audit trail calls an export. The source is part of
// it. The day stands in the column for the request.
func LogExportEvent(source string) string { return "logs-export." + source }

func LogAction(op string) bool {
	return op == LogSearch || op == LogExport || op == LogExportPage || op == LogExportStop
}

// MaxLogExport is the size of the largest file an export makes.
const MaxLogExport = 100_000_000

// LogPiece is the part of an export that one answer has.
const LogPiece = 2 << 20

const maxLogSearch = 200

// LogQuery is the body of all four requests. Lines and Cursor belong to a
// search, Format to the start of an export, and ID and Offset to its pieces.
type LogQuery struct {
	Source string `json:"source"`
	Day    string `json:"day"`
	Search string `json:"search"`
	Lines  int    `json:"lines"`
	Cursor string `json:"cursor"`
	Format string `json:"format"`
	ID     string `json:"exportId"`
	Offset int64  `json:"offset"`
}

// Start is the first moment of the day, in UTC.
func (q LogQuery) Start() time.Time {
	at, _ := time.Parse(time.DateOnly, q.Day)
	return at
}

// LogRow is one line. Status is the answer of an access or error log, "out" or
// "err" for a container, and the level of a line of Caddy.
type LogRow struct {
	Time   string `json:"time"`
	Source string `json:"source"`
	Status string `json:"status"`
	Text   string `json:"text"`
}

// LogRows is one page, oldest line first. Status is "ok", or for one source why
// it has nothing: "off", "container_only", "not_deployed", "missing" or
// "no_workers". Sources has the days that each source keeps, and 0 for one
// that is off. Only the first page has it. NextCursor reads older lines of the
// same day. A page can be short or empty and still have one.
type LogRows struct {
	Status     string         `json:"status"`
	Sources    map[string]int `json:"sources,omitempty"`
	Rows       []LogRow       `json:"rows"`
	NextCursor string         `json:"nextCursor"`
}

// LogExportState is one answer to an export. State is "preparing" while the
// file is written, and "ready" once its size is known. Data is the piece at the
// offset. End says that nothing comes after it.
type LogExportState struct {
	ID     string `json:"exportId"`
	State  string `json:"state"`
	Offset int64  `json:"offset"`
	Total  int64  `json:"total"`
	Data   []byte `json:"data"`
	End    bool   `json:"end"`
}

// ParseLogs reads a body strictly. Field names the part that is wrong.
func ParseLogs(op string, raw []byte) (q LogQuery, field string, ok bool) {
	want := map[string][]string{
		LogSearch:     {"source", "day", "search", "lines", "cursor"},
		LogExport:     {"source", "day", "search", "format"},
		LogExportPage: {"exportId", "offset"},
		LogExportStop: {"exportId"},
	}[op]
	f := exactObject(raw, &q)
	if want == nil || len(f) != len(want) {
		return q, "", false
	}
	for _, name := range want {
		if !f[name] {
			return q, "", false
		}
	}
	if f["exportId"] {
		return q, "", len(q.ID) == 36 && q.Offset >= 0 && q.Offset <= MaxLogExport
	}
	day, err := time.Parse(time.DateOnly, q.Day)
	switch {
	case q.Source != AllLogs && LogNames[q.Source] == "":
		return q, "source", false
	case err != nil || day.Year() < 2000 || day.Year() > 2200:
		return q, "day", false
	case !searchable(q.Search):
		return q, "search", false
	case op == LogSearch && !validLines(q.Lines):
		return q, "lines", false
	case op == LogSearch && q.Cursor != "" && len(q.Cursor) != LogCursorSize:
		return q, "", false
	case op == LogExport && q.Format != "text" && q.Format != "json":
		return q, "format", false
	}
	return q, "", true
}

func validLines(n int) bool {
	for _, v := range LogLimits {
		if v == n {
			return true
		}
	}
	return false
}

func searchable(text string) bool {
	return len(text) <= maxLogSearch && utf8.ValidString(text) && !strings.ContainsFunc(text, unicode.IsControl)
}
