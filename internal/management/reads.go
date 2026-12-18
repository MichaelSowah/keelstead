// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/http"
	"strings"
)

// These are the entire public read contract. Keep the socket payloads
// separate from internal inventory records, runtime inspection and CLI jobs.
type Summary struct {
	ID       string `json:"id"`
	Domain   string `json:"domain"`
	Type     string `json:"type"`
	Revision int64  `json:"revision"`
}
type Page struct {
	Items      []Summary `json:"items"`
	NextCursor string    `json:"nextCursor"`
}
type Worker struct {
	Group   string `json:"group"`
	Desired int    `json:"desired"`
	Running int    `json:"running"`
}
type Environment struct {
	Summary
	State          string   `json:"state"`
	SchedulerState string   `json:"schedulerState"`
	LastBackupAt   *string  `json:"lastBackupAt"`
	Workers        []Worker `json:"workers"`
}
type JobStatus struct {
	ID                 string `json:"id"`
	EnvironmentID      string `json:"environmentId"`
	Revision           int64  `json:"revision"`
	State              string `json:"state"`
	ResultCode         string `json:"resultCode"`
	WaitCode           string `json:"waitCode"`
	BlocksLaterChanges bool   `json:"blocksLaterChanges"`
	HoldID             string `json:"holdId,omitempty"`
}

func parseRead(r *http.Request, req *Request) {
	if r.Method != "GET" || r.ContentLength != 0 || r.URL.RawPath != "" || r.URL.ForceQuery {
		return
	}
	const list = "/api/v1/environments"
	if r.URL.Path == list {
		if raw := r.URL.RawQuery; raw != "" {
			cursor, ok := strings.CutPrefix(raw, "cursor=")
			if !ok || len(cursor) != 80 || strings.ContainsAny(cursor, "&;=%") {
				return
			}
			req.Cursor = cursor
		}
		req.Action = "environments"
		return
	}
	if r.URL.RawQuery != "" {
		return
	}
	for prefix, action := range map[string]string{list + "/": "environment", "/api/v1/jobs/": "job"} {
		if id, ok := strings.CutPrefix(r.URL.Path, prefix); ok && len(id) == 36 && !strings.Contains(id, "/") {
			req.Action, req.Target = action, id
			return
		}
	}
}
