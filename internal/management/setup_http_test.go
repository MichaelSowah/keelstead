// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

const setupKey = "ac676ae9-313d-4ee6-be44-277d3cc23054"

func setupPost(path, key string, body []byte, call func(*Request) Response) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://host/api/v1/"+path, strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://host")
	r.Header.Set("X-CSRF-Token", "bound")
	r.Header.Set("Cookie", sessionCookie+"=session")
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	sessionHTTP(call).ServeHTTP(w, r)
	return w
}

func settingBody(value string) string {
	b, _ := json.Marshal(map[string]string{"name": "CERT", "mode": "add", "kind": "secret", "value": value})
	return string(b)
}

// A value that is too long names its limit and its variable.
func TestSettingLimitReply(t *testing.T) {
	const value = "do-not-repeat-"
	for body, want := range map[string]string{
		settingBody(value + strings.Repeat("x", MaxSetting)):   `"variable":"CERT"`,
		settingBody(value + strings.Repeat("x", 7*MaxSetting)): `"code":"value_too_large"`,
	} {
		w := setupPost("environments/17d50b48-8983-429e-baeb-7ec122d43c75/env-set/preview", "", []byte(body), func(q *Request) Response {
			if q.Action != "invalid_post" || q.Body != nil {
				t.Error("forwarded a refused value", q.Action)
			}
			return Response{Code: "invalid", ID: "one"}
		})
		if got := w.Body.String(); w.Code != 400 || !strings.Contains(got, `"code":"value_too_large"`) || !strings.Contains(got, want) || strings.Contains(got, value) {
			t.Error(w.Code, len(got))
		}
	}
}

func TestSetupPaths(t *testing.T) {
	const site = "17d50b48-8983-429e-baeb-7ec122d43c75"
	submit := `{"draftId":"` + setupKey + `","planDigest":"` + strings.Repeat("a", 64) + `"}`
	large := string(setupForm(map[string]any{"variables": setupVariables(30, strings.Repeat("x", 2048))}))
	for _, tc := range []struct{ path, key, body, action, target string }{
		{"environments/setup/preview", "", string(setupForm(nil)), "setup_preview", ""},
		{"environments/setup/preview", "", large, "setup_preview", ""},
		{"environments/setup/preview", setupKey, string(setupForm(nil)), "invalid_post", ""},
		{"environments/setup", setupKey, submit, "setup", ""},
		{"environments/setup", "", submit, "invalid_post", ""},
		{"environments/setup", setupKey, string(setupForm(nil)), "invalid_post", ""},
		{"environments/" + site + "/setup", setupKey, submit, "invalid_post", ""},
		{"environments/" + site + "/setup/preview", "", string(setupForm(nil)), "invalid_post", ""},
		{"environments/" + site + "/setup/continue/preview", "", `{}`, "setup-continue_preview", site},
		{"environments/" + site + "/setup/continue", setupKey, submit, "setup-continue", site},
		{"environments/" + site + "/setup-continue", setupKey, submit, "invalid_post", ""},
		{"environments/setup-continue", setupKey, submit, "invalid_post", ""},
		{"environments/" + site + "/commands-save/preview", "", `{"commandSet":` + savedSet + `}`, "commands-save_preview", site},
		{"environments/" + site + "/commands-save/preview", "", `{"commandSet":{"migration":null,"commands":[{"text":"` + strings.Repeat("a", 4096) + `","limit":1},{"text":"b","limit":1}]}}`, "commands-save_preview", site},
		{"environments/" + site + "/commands-save", setupKey, `{"commandSet":` + savedSet + `,"expectedRevision":1,"planDigest":"` + strings.Repeat("a", 64) + `"}`, "commands-save", site},
		{"environments/" + site + "/commands-save", setupKey, `{"commandSet":` + savedSet + `}`, "invalid_post", ""},
		{"environments/" + site + "/commands-save/preview", "", strings.Repeat(" ", MaxSetup) + `{}`, "invalid_post", ""},
		{"environments/commands-save", setupKey, `{"commandSet":` + savedSet + `}`, "invalid_post", ""},
		{"environments/" + site + "/folders-save/preview", "", `{"folders":[{"path":"storage","kind":"kept","leaveOut":["logs"]},{"path":"bootstrap/cache","kind":"version"}]}`, "folders-save_preview", site},
		{"environments/" + site + "/folders-save/preview", "", `{"folders":[]}`, "folders-save_preview", site},
		{"environments/" + site + "/folders-save/preview", "", `{"folders":null}`, "invalid_post", ""},
		{"environments/" + site + "/folders-save/preview", "", `{"folders":[{"path":"storage","kind":"other"}]}`, "invalid_post", ""},
		{"environments/" + site + "/folders-save/preview", "", `{"folders":[{"path":"storage","kind":"kept","bytes":1}]}`, "invalid_post", ""},
		{"environments/" + site + "/folders-save/preview", "", `{"folders":[{"path":"storage","kind":"kept","leaveOut":null}]}`, "invalid_post", ""},
		{"environments/" + site + "/folders-save", setupKey, `{"folders":[],"expectedRevision":1,"planDigest":"` + strings.Repeat("a", 64) + `"}`, "folders-save", site},
		{"environments/" + site + "/folder-delete/preview", "", `{"path":"storage"}`, "folder-delete_preview", site},
		{"environments/" + site + "/folder-delete/preview", "", `{"path":".data"}`, "folder-delete_preview", site},
		{"environments/" + site + "/folder-delete/preview", "", `{"path":"."}`, "invalid_post", ""},
		{"environments/" + site + "/folder-delete/preview", "", `{"path":".git"}`, "invalid_post", ""},
		{"environments/" + site + "/folder-delete/preview", "", `{"path":"../x"}`, "invalid_post", ""},
		{"environments/" + site + "/folder-delete/preview", "", `{}`, "invalid_post", ""},
		{"environments/" + site + "/stage-copy-uploads/preview", "", `{"path":"storage"}`, "stage-copy-uploads_preview", site},
		{"environments/" + site + "/stage-copy-uploads/preview", "", `{"path":".data/files"}`, "stage-copy-uploads_preview", site},
		{"environments/" + site + "/stage-copy-uploads/preview", "", `{"path":"/etc"}`, "invalid_post", ""},
		{"environments/" + site + "/stage-copy-uploads/preview", "", `{"path":"/app/data"}`, "stage-copy-uploads_preview", site},
		{"environments/" + site + "/cron-save/preview", "", cronForm(strings.Repeat("a", 4096)), "cron-save_preview", site},
		{"environments/" + site + "/cron-remove/preview", "", `{"jobId":"` + setupKey + `"}`, "cron-remove_preview", site},
		{"environments/" + site + "/cron-remove/preview", "", `{"jobId":"1"}`, "invalid_post", ""},
		{"environments/" + site + "/cron/run", setupKey, `{"jobId":"` + setupKey + `"}`, "cron_run", site},
		{"environments/" + site + "/cron/run", "", `{"jobId":"` + setupKey + `"}`, "invalid_post", ""},
		{"environments/" + site + "/cron/run", setupKey, `{"jobId":"` + setupKey + `","command":"sh"}`, "invalid_post", ""},
		{"environments/" + site + "/cron/stop", "", `{"jobId":"` + setupKey + `"}`, "cron_stop", site},
		{"environments/" + site + "/cron/stop", setupKey, `{"jobId":"` + setupKey + `"}`, "invalid_post", ""},
		{"environments/cron/run", setupKey, `{"jobId":"` + setupKey + `"}`, "invalid_post", ""},
		{"images/lookup", "", `{"image":"ghcr.io/team/shop:1.0"}`, "image_lookup", ""},
		{"images/lookup", setupKey, `{"image":"ghcr.io/team/shop:1.0"}`, "invalid_post", ""},
		{"images/lookup", "", `{"image":"shop"}`, "invalid_post", ""},
		{"upstream/check", "", `{"upstream":"http://10.0.0.5:3000"}`, "upstream_check", ""},
		{"upstream/check", "", `{"upstream":"https://a.test","healthPath":"/up","keepHost":true,"domain":"b.test"}`, "upstream_check", ""},
		{"upstream/check", "", `{"upstream":"https://a.test","environmentId":"` + site + `"}`, "upstream_check", ""},
		{"upstream/check", "", `{"upstream":"https://a.test","address":"10.0.0.5:443","environmentId":"` + site + `"}`, "upstream_check", ""},
		{"upstream/check", setupKey, `{"upstream":"http://10.0.0.5:3000"}`, "invalid_post", ""},
		{"upstream/check", "", `{"upstream":""}`, "invalid_post", ""},
		{"upstream/check", "", `{"upstream":"https://a.test","environmentId":"1"}`, "invalid_post", ""},
		{"upstream/check", "", `{"upstream":"https://a.test","address":"10.0.0.5"}`, "invalid_post", ""},
		{"environments/" + site + "/env-set/preview", "", settingBody(strings.Repeat("<", MaxSetting)), "env-set_preview", site},
		{"environments/" + site + "/env-set", setupKey, strings.Repeat(" ", 4096) + `{}`, "invalid_post", ""},
		// Every other action keeps 4 KiB.
		{"environments/" + site + "/env-set/preview", "", large, "invalid_post", ""},
		{"environments/" + site + "/launch/preview", "", strings.Repeat(" ", 4096) + `{}`, "invalid_post", ""},
	} {
		called := false
		setupPost(tc.path, tc.key, []byte(tc.body), func(q *Request) Response {
			called = true
			if q.Action != tc.action || q.Target != tc.target || q.Key != "" && tc.action == "invalid_post" || q.Proof != "bound" {
				t.Errorf("%s: %s %s", tc.path, q.Action, q.Target)
			}
			if tc.action != "invalid_post" && string(q.Body) != tc.body {
				t.Errorf("%s: changed body", tc.path)
			}
			return Response{Code: "stale_plan"}
		})
		if !called {
			t.Error("not called", tc.path)
		}
	}
}

// The agent checks the session first. Only then does the page learn which
// limit was missed. A value never comes back.
func TestSetupLimitReplies(t *testing.T) {
	form := func(name, value string) []byte {
		return setupForm(map[string]any{"variables": []map[string]any{{"name": name, "value": value, "secret": true}}})
	}
	const value = "do-not-repeat-"
	long := value + strings.Repeat("x", 16384)
	for _, tc := range []struct {
		body           []byte
		status         int
		code, variable string
	}{
		{form("CERT", long), 400, "value_too_large", "CERT"},
		{setupForm(map[string]any{"variables": setupVariables(501, value)}), 400, "too_many_variables", ""},
		{[]byte(strings.Repeat(" ", MaxSetup+1)), 413, "setup_too_large", ""},
		{form("APP_KEY", value), 400, "setting_conflict", "APP_KEY"},
		{form("PGHOST", value), 400, "managed_setting", "PGHOST"},
		{setupForm(map[string]any{"port": 0}), 400, "invalid", ""},
	} {
		for _, signedIn := range []bool{true, false} {
			w := setupPost("environments/setup/preview", "", tc.body, func(q *Request) Response {
				if q.Action != "invalid_post" || q.Body != nil {
					t.Error("forwarded a refused form", q.Action)
				}
				if signedIn {
					return Response{Code: "invalid", ID: "one"}
				}
				return Response{Code: "session", ID: "one"}
			})
			var got map[string]any
			if e := json.Unmarshal(w.Body.Bytes(), &got); e != nil || strings.Contains(w.Body.String(), value) {
				t.Fatal(e, w.Body)
			}
			if !signedIn {
				if w.Code != 401 || got["code"] != "session" || got["variable"] != nil {
					t.Error(w.Code, got)
				}
				continue
			}
			name, _ := got["variable"].(string)
			if w.Code != tc.status || got["code"] != tc.code || name != tc.variable || got["requestId"] != "one" {
				t.Error(tc.code, w.Code, got)
			}
		}
	}
}

func TestImageLookupReply(t *testing.T) {
	image := &ImageLookup{Repository: "ghcr.io/team/shop", Digest: setupDigest, Platform: "linux/arm64", CheckedAt: "2026-12-24T10:00:00Z"}
	for code, want := range map[string]struct {
		status int
		body   string
	}{
		"image_lookup":         {200, `{"repository":"ghcr.io/team/shop","digest":"` + setupDigest + `","platform":"linux/arm64","checkedAt":"2026-12-24T10:00:00Z"}` + "\n"},
		"image_not_found":      {409, ""},
		"image_private":        {409, ""},
		"wrong_platform":       {409, ""},
		"registry_unreachable": {409, ""}, "dns_missing": {409, ""}, "dns_unavailable": {409, ""},
		"busy": {429, ""},
	} {
		w := setupPost("images/lookup", "", []byte(`{"image":"ghcr.io/team/shop:1.0"}`), func(*Request) Response {
			return Response{Code: code, Image: image}
		})
		if w.Code != want.status || want.body != "" && w.Body.String() != want.body || want.body == "" && !strings.Contains(w.Body.String(), `"code":"`+code+`"`) {
			t.Error(code, w.Code, w.Body)
		}
	}
}

// Only the two reviews that carry a form may be larger than any message was
// before. The agent learns the action after reading, and drops the rest.
func TestControlMessageLimit(t *testing.T) {
	dir, e := os.MkdirTemp("/tmp", "ks-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	addr := &net.UnixAddr{Name: filepath.Join(dir, "sock"), Net: "unix"}
	l, e := net.ListenUnix("unix", addr)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	send := func(r *Request, size int) (handled bool) {
		data, _ := json.Marshal(hello{Protocol: Protocol, Version: "build", Request: r})
		if size > 0 {
			data = append(data, strings.Repeat(" ", size-len(data))...)
		}
		c, err := net.DialUnix("unix", nil, addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		peer, err := l.AcceptUnix()
		if err != nil {
			t.Fatal(err)
		}
		go respond(peer, "build", func(context.Context, Request) Response { return Response{Code: "seen"} })
		_, _ = c.Write(data)
		_ = c.CloseWrite()
		reply, _ := io.ReadAll(c)
		return strings.Contains(string(reply), "seen")
	}
	for _, action := range []string{"setup_preview", "setup-continue_preview"} {
		if !send(&Request{Action: action, Host: strings.Repeat("h", 253), Body: []byte(strings.Repeat("<", MaxSetup))}, 0) {
			t.Error("the largest form does not fit", action)
		}
		if !send(&Request{Action: action}, MaxSetupFrame) || send(&Request{Action: action}, MaxSetupFrame+1) {
			t.Error("limit", action)
		}
	}
	if !send(&Request{Action: "env-set_preview", Host: strings.Repeat("h", 253), Body: []byte(settingBody(strings.Repeat("<", MaxSetting)))}, 0) {
		t.Error("the largest value does not fit")
	}
	if !send(&Request{Action: "env-set_preview"}, MaxSettingFrame) || send(&Request{Action: "env-set_preview"}, MaxSettingFrame+1) {
		t.Error("value limit")
	}
	for _, action := range []string{"setup", "setup-continue", "env-set", "env-unset_preview", "image_lookup", "login", "session", "backup", ""} {
		if !send(&Request{Action: action}, MaxFrame) {
			t.Error("refused a normal message", action)
		}
		if send(&Request{Action: action}, MaxFrame+1) {
			t.Error("accepted a large message", action)
		}
	}
}

// A refused name of a new database comes back with its field, in the agent's
// own refusal and in one that never gets that far.
func TestDatabaseFieldReplies(t *testing.T) {
	const path = "environments/11111111-1111-4111-8111-111111111111/database-create/preview"
	for _, tc := range []struct {
		body         string
		answer       Response
		status       int
		code, field  string
		reachesAgent bool
	}{
		{`{"name":"Shop"}`, Response{Code: "invalid"}, 400, "invalid", "name", false},
		{`{"name":"shop","owner":"bad owner"}`, Response{Code: "invalid"}, 400, "invalid", "owner", false},
		{`{"name":"shop","owner":"shop_app"}`, Response{Code: "invalid"}, 400, "invalid", "owner", false},
		{`{"name":"shop","owner":"bad owner"}`, Response{Code: "session"}, 401, "session", "", false},
		{`{"name":"shop","size":1}`, Response{Code: "invalid"}, 400, "invalid", "", false},
		{`{"name":"shop"}`, Response{Code: "name_taken", Field: "name"}, 409, "name_taken", "name", true},
		{`{"name":"shop","owner":"root"}`, Response{Code: "name_reserved", Field: "owner"}, 409, "name_reserved", "owner", true},
	} {
		w := setupPost(path, "", []byte(tc.body), func(q *Request) Response {
			if tc.reachesAgent != (q.Action == "database-create_preview") {
				t.Error(tc.body, q.Action)
			}
			return tc.answer
		})
		var got map[string]any
		if e := json.Unmarshal(w.Body.Bytes(), &got); e != nil {
			t.Fatal(e, w.Body)
		}
		field, _ := got["field"].(string)
		if w.Code != tc.status || got["code"] != tc.code || field != tc.field {
			t.Error(tc.body, w.Code, got)
		}
	}
}

// Ten long commands with quotes are larger as JSON than a body may be. Each
// command alone is fine, so the answer has to name the size.
func TestLargeCommandSetReplies(t *testing.T) {
	set := site.CommandSet{Migration: &site.Command{Text: "sh -c '" + strings.Repeat(`"`, 4000) + "'", Limit: 1}}
	for range site.MaxDeployCommands {
		set.Commands = append(set.Commands, *set.Migration)
	}
	if err := set.Valid(); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(set)
	if err != nil || len(raw) <= MaxSetup {
		t.Fatal(len(raw), err)
	}
	const id = "11111111-1111-4111-8111-111111111111"
	save := []byte(`{"commandSet":` + string(raw) + `}`)
	for path, body := range map[string][]byte{
		"environments/setup/preview":                    setupForm(map[string]any{"commandSet": json.RawMessage(raw)}),
		"environments/" + id + "/commands-save/preview": save,
	} {
		w := setupPost(path, "", body, func(q *Request) Response {
			if q.Action != "invalid_post" || q.Body != nil {
				t.Error("forwarded a refused form", q.Action)
			}
			return Response{Code: "invalid", ID: "one"}
		})
		if w.Code != 413 || !strings.Contains(w.Body.String(), `"setup_too_large"`) {
			t.Error(path, w.Code, w.Body.String())
		}
	}
}
