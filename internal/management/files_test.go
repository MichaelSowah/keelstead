// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
)

const filesID = "17d50b48-8983-429e-baeb-7ec122d43c75"

func TestFilesPaths(t *testing.T) {
	sum := strings.Repeat("a", 64)
	piece := bytes.Repeat([]byte{0xff}, PieceSize)
	zero, last := int64(0), int64(1066)
	for _, c := range []struct {
		path, body, action, target string
		number                     *int64
	}{
		{"files/uploads", `{"name":"shop.zip","size":12}`, UploadBegin, "", nil},
		{"files/uploads/" + filesID + "/pieces/0", string(piece), UploadPiece, filesID, &zero},
		{"files/uploads/" + filesID + "/pieces/1066", "x", UploadPiece, filesID, &last},
		{"files/uploads/" + filesID + "/finish", `{"size":12,"sha256":"` + sum + `"}`, UploadFinish, filesID, nil},
		{"files/uploads/" + filesID + "/cancel", `{}`, UploadCancel, filesID, nil},
		{"files/checks", `{"source":"git","repository":"https://github.com/acme/shop","branch":"main","projectFolder":"app","phpVersion":"8.5","writableFolders":[{"path":"storage","kind":"kept"}]}`, CheckBegin, "", nil},
		{"files/checks", `{"source":"files","uploadId":"` + filesID + `","projectFolder":"app"}`, CheckBegin, "", nil},
		{"files/checks/" + filesID + "/stop", `{}`, CheckStop, filesID, nil},
		{"files/checks", `{"type":"node","source":"files","uploadId":"` + filesID + `","nodeVersion":"26","startCommand":"node dist/main.js"}`, CheckBegin, "", nil},
		{"files/checks", `{"type":"node","source":"files","uploadId":"` + filesID + `","phpVersion":"8.5"}`, "invalid_post", "", nil},
		{"files/checks", `{"type":"node","source":"git","repository":"a/b"}`, "invalid_post", "", nil},
		{"files/checks", `{"source":"files","uploadId":"` + filesID + `","nodeVersion":"26"}`, "invalid_post", "", nil},
		{"files/checks", `{"type":"static","source":"files","uploadId":"` + filesID + `","projectFolder":"site"}`, CheckBegin, "", nil},
		{"files/checks", `{"type":"static","source":"git","repository":"a/b","branch":"gh-pages"}`, CheckBegin, "", nil},
		{"files/checks", `{"type":"static","source":"files","uploadId":"` + filesID + `","phpVersion":"8.5"}`, "invalid_post", "", nil},
		{"files/checks", `{"type":"static","source":"files","uploadId":"` + filesID + `","writableFolders":[]}`, "invalid_post", "", nil},
		{"files/checks", `{"type":"static","source":"files","uploadId":"` + filesID + `","nodeVersion":"26"}`, "invalid_post", "", nil},
		{"files/checks", `{"type":"static","source":"online"}`, "invalid_post", "", nil},
		{"files/checks", `{"type":"go","source":"files","uploadId":"` + filesID + `"}`, CheckBegin, "", nil},
		{"files/checks", `{"type":"go","source":"git","repository":"acme/shop"}`, "invalid_post", "", nil},
		{"files/checks", `{"type":"go","source":"files","uploadId":"` + filesID + `","pythonVersion":"3.14"}`, "invalid_post", "", nil},
		{"files/checks", `{"type":"python","source":"git","repository":"acme/shop","pythonVersion":"3.14","packageGroups":["web"]}`, CheckBegin, "", nil},
		{"files/checks", `{"type":"python","source":"files","uploadId":"` + filesID + `","packageGroups":["a b"]}`, "invalid_post", "", nil},
		{"environments/" + filesID + "/files/check", `{"source":"files","uploadId":"` + filesID + `","startCommand":"node a.js"}`, CheckBegin, filesID, nil},
		{"environments/" + filesID + "/files/check", `{"source":"online","nodeVersion":"24"}`, CheckBegin, filesID, nil},
		{"environments/" + filesID + "/files/check", `{"type":"node","source":"files","uploadId":"` + filesID + `"}`, "invalid_post", "", nil},
		{"files/php", `{"phpVersion":"8.6"}`, PHPInstall, "", nil},
		{"files/php", `{"phpVersion":"7.4"}`, "invalid_post", "", nil},
		{"files/php", `{"phpVersion":"8.6","image":"x"}`, "invalid_post", "", nil},
		{"files/php", `{}`, "invalid_post", "", nil},
		{"files/php", `{"nodeVersion":"26"}`, PHPInstall, "", nil},
		{"files/php", `{"nodeVersion":"8.6"}`, "invalid_post", "", nil},
		{"files/php", `{"phpVersion":"8.6","nodeVersion":"26"}`, "invalid_post", "", nil},
		{"environments/" + filesID + "/files/check", `{"source":"git","commit":"` + strings.Repeat("a", 40) + `"}`, CheckBegin, filesID, nil},
		{"environments/" + filesID + "/files/commits", `{"now":true}`, CommitsLookup, filesID, nil},
		{"environments/" + filesID + "/files/commits", `{}`, CommitsLookup, filesID, nil},
		{"environments/" + filesID + "/source-save/preview", `{"source":{"repository":"acme/shop","branch":"main","projectFolder":""}}`, "source-save_preview", filesID, nil},

		{"files/uploads/" + filesID + "/pieces/0", string(piece) + "x", "invalid_post", "", nil},
		{"files/uploads/" + filesID + "/pieces/0", "", "invalid_post", "", nil},
		{"files/uploads/" + filesID + "/pieces/-1", "x", "invalid_post", "", nil},
		{"files/uploads/" + filesID + "/pieces/01", "x", "invalid_post", "", nil},
		{"files/uploads/x/pieces/0", "x", "invalid_post", "", nil},
		{"files/uploads/" + filesID, `{}`, "invalid_post", "", nil},
		{"files/uploads", `{"name":"a/b.zip","size":12}`, "invalid_post", "", nil},
		{"files/uploads", `{"name":"a.zip","size":12,"x":1}`, "invalid_post", "", nil},
		{"files/uploads/" + filesID + "/finish", `{"size":12,"sha256":"` + strings.ToUpper(sum) + `"}`, "invalid_post", "", nil},
		{"environments/" + filesID + "/files/check", `{"source":"online","phpVersion":"8.6"}`, CheckBegin, filesID, nil},
		{"environments/" + filesID + "/files/check", `{"source":"online"}`, CheckBegin, filesID, nil},
		{"environments/" + filesID + "/files/check", `{"source":"online","uploadId":"` + filesID + `"}`, "invalid_post", "", nil},
		{"environments/" + filesID + "/files/check", `{"source":"online","commit":"` + strings.Repeat("a", 40) + `"}`, "invalid_post", "", nil},
		{"environments/" + filesID + "/files/check", `{"source":"online","writableFolders":[]}`, "invalid_post", "", nil},
		{"files/checks", `{"source":"online"}`, "invalid_post", "", nil},
		{"files/checks", `{"source":"image"}`, "invalid_post", "", nil},
		{"files/checks", `{"source":"git"}`, "invalid_post", "", nil},
		{"files/checks", `{"source":"git","repository":"acme/shop","uploadId":"` + filesID + `"}`, "invalid_post", "", nil},
		{"files/checks", `{"source":"files","uploadId":"` + filesID + `","commit":"` + strings.Repeat("a", 40) + `"}`, "invalid_post", "", nil},
		{"environments/" + filesID + "/files/check", `{"source":"git","branch":"other"}`, "invalid_post", "", nil},
		{"environments/" + filesID + "/files/commits", `{"now":true,"x":1}`, "invalid_post", "", nil},
	} {
		setupPostAs(c.path, []byte(c.body), strings.Contains(c.path, "/pieces/"), func(q *Request) Response {
			if q.Action != c.action || q.Target != c.target || (q.Revision == nil) != (c.number == nil) || c.number != nil && *q.Revision != *c.number {
				t.Errorf("%s %.80s: %s %s", c.path, c.body, q.Action, q.Target)
			}
			if c.action == UploadPiece && string(q.Body) != c.body {
				t.Errorf("%s: other bytes", c.path)
			}
			return Response{Code: "busy"}
		})
	}
	for path, action := range map[string]string{
		"files/uploads/" + filesID: "upload", "files/checks/" + filesID: "check", "environments/" + filesID + "/files": "files", "server/access": "access",
	} {
		r := httptest.NewRequest("GET", "https://host/api/v1/"+path, nil)
		sessionHTTP(func(q *Request) Response {
			if q.Action != action || (action != "access") != (q.Target == filesID) {
				t.Errorf("%s: %s %s", path, q.Action, q.Target)
			}
			return Response{Code: "busy"}
		}).ServeHTTP(httptest.NewRecorder(), r)
	}
}

func setupPostAs(path string, body []byte, raw bool, call func(*Request) Response) *httptest.ResponseRecorder {
	if !raw {
		return setupPost(path, "", body, call)
	}
	r := httptest.NewRequest("POST", "https://host/api/v1/"+path, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/octet-stream")
	r.Header.Set("Origin", "https://host")
	r.Header.Set("X-CSRF-Token", "bound")
	r.Header.Set("Cookie", sessionCookie+"=session")
	w := httptest.NewRecorder()
	sessionHTTP(call).ServeHTTP(w, r)
	return w
}

// A wrong value names its field.
func TestFilesFields(t *testing.T) {
	for body, field := range map[string]string{
		`{"source":"git","repository":"https://gitlab.com/a/b"}`:                                        "repository",
		`{"source":"git","repository":"a/b","branch":"a..b"}`:                                           "branch",
		`{"source":"git","repository":"a/b","projectFolder":"../x"}`:                                    "projectFolder",
		`{"type":"node","source":"files","uploadId":"` + filesID + `","nodeVersion":"node"}`:            "nodeVersion",
		`{"type":"node","source":"files","uploadId":"` + filesID + `","startCommand":"npm start"}`:      "startCommand",
		`{"source":"git","repository":"a/b","phpVersion":"7.4"}`:                                        "phpVersion",
		`{"source":"git","repository":"a/b","writableFolders":[{"path":"storage"}]}`:                    "writableFolders",
		`{"source":"git","repository":"a/b","writableFolders":[{"path":"storage","kind":"both"}]}`:      "writableFolders",
		`{"source":"files","uploadId":"17d50b48-8983-429e-baeb-7ec122d43c75","projectFolder":"/etc/x"}`: "projectFolder",
	} {
		w := setupPost("files/checks", "", []byte(body), func(*Request) Response { return Response{Code: "invalid", ID: "one"} })
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"field":"`+field+`"`) {
			t.Error(body, w.Code, w.Body)
		}
	}
	for source, field := range map[string]string{
		`{"repository":"a b","branch":"main","projectFolder":""}`:  "repository",
		`{"repository":"a/b","branch":"","projectFolder":""}`:      "branch",
		`{"repository":"","branch":"main","projectFolder":""}`:     "branch",
		`{"repository":"a/b","branch":"main","projectFolder":"."}`: "projectFolder",
	} {
		w := setupPost("environments/"+filesID+"/source-save/preview", "", []byte(`{"source":`+source+`}`), func(*Request) Response { return Response{Code: "invalid", ID: "one"} })
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"field":"`+field+`"`) {
			t.Error(source, w.Code, w.Body)
		}
	}
	// Which rule a folder breaks is for the check, which has a code for each.
	in, _, ok := ParseCheck([]byte(`{"source":"git","repository":"a/b","writableFolders":[{"path":"vendor","kind":"kept","leaveOut":["x"]}]}`), false)
	if !ok || len(in.Writable) != 1 || len(in.Writable[0].LeaveOut) != 1 {
		t.Error(in, ok)
	}
	if _, _, ok = ParseCheck([]byte(`{"source":"git","repository":"a/b","writableFolders":[{"path":"a","kind":"kept","bytes":1}]}`), false); ok {
		t.Error("took an unknown field")
	}
	if _, ok := ParseDeployment("source-save_preview", []byte(`{"source":{"repository":"","branch":"","projectFolder":"app"}}`)); !ok {
		t.Error("back to ZIP files is refused")
	}
}

func TestFilesRefusals(t *testing.T) {
	for code, status := range map[string]int{"rate_limited": 429, "upload_limit": 429, "too_large": 413, "disk_full": 507, "token_refused": 409, "prepared_changed": 409, "not_found": 404} {
		w := setupPost("environments/"+filesID+"/files/commits", "", []byte(`{}`), func(*Request) Response {
			return Response{Code: code, ID: "one", Retry: 60, Refusal: &CheckRefusal{Code: code, Limit: 5, Found: 6, Until: "2026-12-28T14:20:00Z", Text: "only for the terminal"}}
		})
		body := w.Body.String()
		if w.Code != status || !strings.Contains(body, `"code":"`+code+`"`) || !strings.Contains(body, `"until":"2026-12-28T14:20:00Z"`) || !strings.Contains(body, `"found":6`) || strings.Contains(body, "terminal") || w.Header().Get("Retry-After") != "60" {
			t.Error(code, w.Code, body)
		}
	}
}
