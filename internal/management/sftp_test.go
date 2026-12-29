// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestSFTPRequests(t *testing.T) {
	id := uuid.NewString()
	var got *Request
	h := sessionHTTP(func(r *Request) Response {
		got = r
		if r.Action == SFTPRead || DirectSFTPAction(r.Action) {
			return Response{Code: SFTPRead, SFTP: &SFTPAccess{Port: 2222, Homes: []string{}, Rows: []SFTPAccount{}}}
		}
		return Response{Code: "invalid"}
	})
	send := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/v1/environments/"+id+path, strings.NewReader(body))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", "https://panel.test")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := send("GET", "/sftp", ""); w.Code != 200 || got.Action != SFTPRead || got.Target != id || strings.Contains(w.Body.String(), "null") {
		t.Fatal(got.Action, w.Code, w.Body)
	}
	bodies := map[string][2]string{
		"/sftp/edit":   {EditSFTP, `{"username":"media","label":"Laptop","home":"/uploads"}`},
		"/sftp/off":    {StopSFTP, `{"username":"media"}`},
		"/sftp/remove": {RemoveSFTP, `{"username":"media"}`},
	}
	for path, x := range bodies {
		w := send("POST", path, x[1])
		var out map[string]any
		if w.Code != 200 || got.Action != x[0] || got.Target != id || json.Unmarshal(w.Body.Bytes(), &out) != nil || out["port"] != 2222.0 {
			t.Fatal(path, got.Action, w.Code, w.Body)
		}
		// A key never comes without the password.
		for _, wrong := range []string{`{}`, `null`, ``, `{"username":"media","label":"a","home":"/uploads","publicKey":"ssh-ed25519 AAAA"}`, `{"Username":"media"}`} {
			if w = send("POST", path, wrong); w.Code != http.StatusBadRequest {
				t.Fatal(path, wrong, w.Code)
			}
		}
	}
	for _, path := range []string{"/sftp/on", "/sftp/add", "/sftp/off/preview", "/sftp_off", "/sftp"} {
		if send("POST", path, `{"username":"media"}`); got.Action != "invalid_post" {
			t.Fatal(path, got.Action)
		}
	}
	full := `{"sftp":{"username":"media","label":"Laptop","home":"/uploads","publicKey":"ssh-ed25519 AAAA"}}`
	name := `{"sftp":{"username":"media"}}`
	for _, x := range []struct {
		op, body string
		ok       bool
	}{
		{AddSFTP, full, true}, {ChangeSFTP, full, true}, {StartSFTP, name, true}, {AddSFTP, name, false}, {ChangeSFTP, name, false}, {StartSFTP, full, false},
		{AddSFTP, `{}`, false}, {AddSFTP, `{"sftp":null}`, false}, {StartSFTP, `{"sftp":{"username":"media","uid":0}}`, false}, {StartSFTP, `{"sftp":{"username":"a","username":"b"}}`, false},
		{AddSFTP, strings.Replace(full, "AAAA", strings.Repeat("A", 9000), 1), false},
	} {
		if in, ok := ParseDeployment(x.op+"_preview", []byte(x.body)); ok != x.ok || ok && in.SFTP.Username != "media" {
			t.Error(x.op, x.body, ok)
		}
	}
	for _, code := range SFTPRefusals {
		h := sessionHTTP(func(*Request) Response { return Response{Code: code, Field: "username"} })
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/environments/"+id+"/sftp", nil))
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"`+code+`"`) || !strings.Contains(w.Body.String(), `"field":"username"`) {
			t.Error(code, w.Code, w.Body)
		}
	}
}
