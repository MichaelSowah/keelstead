// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const diskPath = "environments/" + filesID + "/disk/"

func TestDiskPaths(t *testing.T) {
	five := int64(5)
	for _, c := range []struct {
		verb, body, view string
		number           *int64
	}{
		{"places", `{}`, "places", nil},
		{"list", `{"id":"x","sort":"size","descending":true,"from":200,"query":"a"}`, "list", nil},
		{"directories", `{}`, "directories", nil},
		{"targets", `{}`, "targets", nil},
		{"look", `{"ids":["x","y"]}`, "look", nil},
		{"trash-open", `{"id":"x"}`, "trash-open", nil},
		{"read", `{"id":"x","version":"1-2-3","at":0}`, "read", nil},
		{"trash", `{"ids":["x"]}`, "trash", nil},
		{"upload", `{"to":"x","name":"a","size":0,"how":"new"}`, "upload", nil},
		{"upload", `{"to":"x","name":"a","size":1,"how":"edit","id":"y","version":"1-2-3"}`, "upload", nil},
		{"finish", `{"task":"` + filesID + `"}`, "finish", nil},
		{"pieces/" + filesID + "/5", "\xff\x00", "piece", &five},

		{"places", ``, "", nil},
		{"places", `{"x":1}`, "", nil},
		{"list", `{}`, "", nil},
		{"list", `{"id":"x","from":-1}`, "", nil},
		{"list", `{"id":"x","sort":"owner"}`, "", nil},
		{"trash", `{"ids":[]}`, "", nil},
		{"look", `{"ids":[]}`, "", nil},
		{"trash", `{"ids":[""]}`, "", nil},
		{"trash", `{"ids":["x"` + strings.Repeat(`,"x"`, MaxDiskItems) + `]}`, "", nil},
		{"create", `{"to":"x","name":"a","kind":"link"}`, "", nil},
		{"upload", `{"to":"x","name":"a","size":-1,"how":"new"}`, "", nil},
		{"upload", `{"to":"x","name":"a","size":1,"how":"edit"}`, "", nil},
		{"upload", `{"to":"x","name":"a","size":1,"how":"new","version":"1"}`, "", nil},
		{"finish", `{"task":"x"}`, "", nil},
		{"pieces/" + filesID + "/05", "x", "", nil},
		{"pieces/x/5", "x", "", nil},
		{"pieces/" + filesID + "/5", strings.Repeat("x", PieceSize+1), "", nil},
		{"other", `{}`, "", nil},
	} {
		var got *Request
		w := setupPostAs(diskPath+c.verb, []byte(c.body), strings.HasPrefix(c.verb, "pieces/"), func(q *Request) Response {
			seen := *q
			seen.Body = bytes.Clone(q.Body)
			got = &seen
			return Response{Code: "not_found", ID: "one"}
		})
		if c.view == "" {
			if got != nil && got.Action != "invalid_post" {
				t.Errorf("%s %.80s: %+v", c.verb, c.body, got)
			}
			continue
		}
		if got == nil || got.Action != Disk || got.View != c.view || got.Target != filesID || string(got.Body) != c.body || (got.Revision == nil) != (c.number == nil) || c.number != nil && *got.Revision != *c.number {
			t.Errorf("%s %.80s: %+v %d", c.verb, c.body, got, w.Code)
		}
	}
}

// What is in a file stays data, whatever the file is.
func TestDiskContent(t *testing.T) {
	for _, body := range []string{"<script>alert(1)</script>", "<svg onload=alert(1)>", ""} {
		data := []byte(body)
		w := setupPost(diskPath+"read", "", []byte(`{"id":"x","version":"1","at":0}`), func(*Request) Response {
			return Response{Code: Disk, ID: "one", DiskData: &data}
		})
		h := w.Header()
		if w.Code != http.StatusOK || w.Body.String() != body || h.Get("Content-Type") != "application/octet-stream" || h.Get("Content-Disposition") != "attachment" ||
			h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") || h.Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code, h, w.Body)
		}
	}
	w := setupPost(diskPath+"open", "", []byte(`{"id":"x"}`), func(*Request) Response {
		return Response{Code: Disk, ID: "one", Disk: []byte(`{"text":"\u003cb\u003e"}`)}
	})
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatal(w.Code, w.Header(), w.Body)
	}
	// Reading has no address that a page could link to.
	w = httptest.NewRecorder()
	sessionHTTP(func(q *Request) Response {
		if q.Action == Disk {
			t.Error("took a GET")
		}
		return Response{Code: "not_found", ID: "one"}
	}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/"+diskPath+"read", nil))
	if w.Code == http.StatusOK {
		t.Fatal(w.Code)
	}
}

func TestDiskRefusals(t *testing.T) {
	for code, status := range map[string]int{"files_busy": 409, "read_only": 409, "file_changed": 409, "name_taken": 409, "bad_archive": 409, "task_limit": 409, "too_large": 413, "disk_full": 507, "not_found": 404, "upgrade_required": 409, "helper_missing": 409, "piece_order": 409, "folder_gone": 409} {
		w := setupPost(diskPath+"trash", "", []byte(`{"ids":["x"]}`), func(*Request) Response {
			return Response{Code: code, ID: "one", Refusal: &CheckRefusal{Code: code, Reason: "staging", Command: "keelstead inventory upgrade"}}
		})
		if body := w.Body.String(); w.Code != status || !strings.Contains(body, `"code":"`+code+`"`) || !strings.Contains(body, `"command":"keelstead inventory upgrade"`) {
			t.Error(code, w.Code, body)
		}
	}
}

func TestDiskMode(t *testing.T) {
	for text, want := range map[string]int{"0750": 0750, "0000": 0, "0777": 0777, "750": -1, "1777": -1, "0888": -1, "+750": -1, "": -1} {
		if got, ok := ParseDiskMode(text); ok != (want >= 0) || ok && int(got) != want {
			t.Error(text, got, ok)
		}
	}
}

// The audit page leaves out what it does not know.
func TestDiskEvents(t *testing.T) {
	events := []string{"disk.open", "disk.download"}
	for verb := range diskFields {
		// An upload has one event, when it begins.
		if !DiskReads(verb) && !slices.Contains([]string{DiskFinish, DiskCancel, DiskClear}, verb) {
			events = append(events, "disk."+verb)
		}
	}
	for _, event := range events {
		if !AuditEvents[event] {
			t.Error(event)
		}
	}
}
