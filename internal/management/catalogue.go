// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/keelstead/keelstead/internal/backup"
)

type CatalogueRow struct {
	Job     string `json:"jobId,omitempty"`
	Skipped string `json:"skipped,omitempty"`
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Scope   string `json:"scope"`
	State   string `json:"state"`
	// Reason is the code of a copy that failed.
	Reason    string `json:"reason,omitempty"`
	At        string `json:"at,omitempty"`
	Finished  string `json:"finished,omitempty"`
	Bytes     int64  `json:"bytes,omitempty"`
	Archive   string `json:"archive,omitempty"`
	RetryOf   string `json:"retryOf,omitempty"`
	Check     string `json:"check,omitempty"`
	CheckedAt string `json:"checkedAt,omitempty"`
	SentAt    string `json:"sentAt,omitempty"`
}
type CataloguePage struct {
	Items       []CatalogueRow `json:"items"`
	Total       int            `json:"total"`
	Destination string         `json:"destination,omitempty"`
	NextCursor  string         `json:"nextCursor,omitempty"`
}
type BackupCapacity struct {
	DataFree      uint64 `json:"dataFree"`
	BackupFree    uint64 `json:"backupFree"`
	DataReserve   uint64 `json:"dataReserve"`
	BackupReserve uint64 `json:"backupReserve"`
	Shared        bool   `json:"shared"`
	Ready         bool   `json:"ready"`
}

func CatalogueRead(action string) bool {
	switch action {
	case "catalogue", "host_catalogue", "retention", "backup_capacity":
		return true
	}
	return false
}
func (r Request) CatalogueInput() (int, bool) {
	if !CatalogueRead(r.Action) || r.Action == "catalogue" && !backup.ValidID(r.Target) || r.Action != "catalogue" && r.Target != "" || r.Action == "backup_capacity" && r.Cursor != "" {
		return 0, false
	}
	if r.Cursor != "" && (len(r.Cursor) > 64 || strings.ContainsAny(r.Cursor, "&;=%+ ")) {
		return 0, false
	}
	if r.Action != "retention" {
		return 0, r.View == ""
	}
	keep, e := strconv.Atoi(r.View)
	return keep, e == nil && keep >= 2 && keep <= 999 && strconv.Itoa(keep) == r.View
}

func parseCatalogue(r *http.Request, req *Request) bool {
	var a Request
	raw := r.URL.RawQuery
	switch r.URL.Path {
	case "/api/v1/server/catalogue":
		a.Action = "host_catalogue"
	case "/api/v1/server/retention":
		a.Action = "retention"
		var ok bool
		raw, ok = strings.CutPrefix(raw, "keep=")
		if !ok {
			return true
		}
		a.View, raw, ok = strings.Cut(raw, "&")
		if ok && raw == "" {
			return true
		}
	case "/api/v1/server/backup-capacity":
		a.Action = "backup_capacity"
	default:
		path, ok := strings.CutPrefix(r.URL.Path, "/api/v1/environments/")
		if !ok || !strings.HasSuffix(path, "/catalogue") {
			return false
		}
		a.Target = strings.TrimSuffix(path, "/catalogue")
		a.Action = "catalogue"
	}
	if raw != "" {
		cursor, ok := strings.CutPrefix(raw, "cursor=")
		if !ok || cursor == "" {
			return true
		}
		a.Cursor = cursor
	}
	if _, ok := a.CatalogueInput(); ok {
		req.Action, req.Target, req.Cursor, req.View = a.Action, a.Target, a.Cursor, a.View
	}
	return true
}
