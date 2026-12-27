// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

const registryToken = "ghp_do-not-repeat"

func credentialBody(change map[string]any) string {
	body := map[string]any{"registry": "ghcr.io", "owner": "acme", "username": "robot", "token": registryToken}
	for k, v := range change {
		if body[k] = v; v == nil {
			delete(body, k)
		}
	}
	raw, _ := json.Marshal(body)
	return string(raw)
}

func TestParseCredential(t *testing.T) {
	const id, hash = "17d50b48-8983-429e-baeb-7ec122d43c75", `,"expectedRevision":0,"planDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`
	draft := `,"draftId":"` + id + `"`
	for _, tc := range []struct {
		action, body, field string
		ok                  bool
	}{
		{"credential-add_preview", credentialBody(nil), "", true},
		{"credential-add_preview", credentialBody(map[string]any{"owner": nil}), "", true},
		{"credential-add_preview", credentialBody(map[string]any{"token": strings.Repeat("\\", MaxToken)}), "", true},
		{"credential-add_preview", credentialBody(map[string]any{"token": strings.Repeat("x", MaxToken+1)}), "token", false},
		{"credential-add_preview", credentialBody(map[string]any{"token": ""}), "token", false},
		{"credential-add_preview", credentialBody(map[string]any{"token": "a\nb"}), "token", false},
		{"credential-add_preview", credentialBody(map[string]any{"token": nil}), "token", false},
		{"credential-add_preview", credentialBody(map[string]any{"username": "a:b"}), "username", false},
		{"credential-add_preview", credentialBody(map[string]any{"username": strings.Repeat("a", 256)}), "username", false},
		{"credential-add_preview", credentialBody(map[string]any{"username": nil}), "username", false},
		{"credential-add_preview", credentialBody(map[string]any{"registry": "https://ghcr.io"}), "registry", false},
		{"credential-add_preview", credentialBody(map[string]any{"owner": "acme/"}), "owner", false},
		{"credential-add_preview", credentialBody(map[string]any{"credentialId": id}), "", false},
		{"credential-add_preview", credentialBody(map[string]any{"password": "x"}), "", false},
		{"credential-add_preview", `{"registry":"ghcr.io","registry":"quay.io","username":"a","token":"b"}`, "", false},
		{"credential-add", `{"registry":"ghcr.io","owner":"acme","username":"robot"` + draft + hash, "", true},
		{"credential-add", `{"registry":"ghcr.io","owner":"acme","username":"robot"` + hash, "", false},
		{"credential-add", `{"registry":"ghcr.io","username":"robot","token":"x"` + draft + hash, "", false},
		{"credential-replace_preview", `{"credentialId":"` + id + `","username":"robot","token":"x"}`, "", true},
		{"credential-replace_preview", credentialBody(map[string]any{"credentialId": id}), "", false},
		{"credential-replace", `{"credentialId":"` + id + `","username":"robot"` + draft + hash, "", true},
		{"credential-remove_preview", `{"credentialId":"` + id + `"}`, "", true},
		{"credential-remove_preview", `{"credentialId":"x"}`, "", false},
		{"credential-remove", `{"credentialId":"` + id + `"` + hash, "", true},
		{"credential-remove", `{"credentialId":"` + id + `"` + draft + hash, "", false},
	} {
		_, field, ok := parseCredential(tc.action, []byte(tc.body))
		if _, also := ParseDeployment(tc.action, []byte(tc.body)); ok != tc.ok || also != ok || field != tc.field {
			t.Errorf("%s %.90s: %v %q", tc.action, tc.body, ok, field)
		}
	}
	in, _, _ := parseCredential("credential-add_preview", []byte(credentialBody(map[string]any{"registry": "Index.Docker.io", "owner": "Acme"})))
	if in.Registry != "docker.io" || in.Owner != "acme" {
		t.Fatal(in.Registry, in.Owner)
	}
}

// The wrong field is named after the agent checked the session. The token
// never comes back.
func TestCredentialPaths(t *testing.T) {
	const id = "17d50b48-8983-429e-baeb-7ec122d43c75"
	for _, tc := range []struct{ path, key, body, action string }{
		{"server/credential-add/preview", "", credentialBody(nil), "credential-add_preview"},
		{"server/credential-add/preview", "", credentialBody(map[string]any{"token": strings.Repeat("\\", MaxToken)}), "credential-add_preview"},
		{"server/credential-add/preview", setupKey, credentialBody(nil), "invalid_post"},
		{"server/credential-remove/preview", "", `{"credentialId":"` + id + `"}`, "credential-remove_preview"},
		{"environments/" + id + "/credential-remove/preview", "", `{"credentialId":"` + id + `"}`, "invalid_post"},
		{"server/credential-list/preview", "", `{}`, "invalid_post"},
	} {
		called := false
		setupPost(tc.path, tc.key, []byte(tc.body), func(q *Request) Response {
			called = true
			if q.Action != tc.action || q.Target != "" {
				t.Errorf("%s: %s %s", tc.path, q.Action, q.Target)
			}
			return Response{Code: "stale_plan"}
		})
		if !called {
			t.Error("not called", tc.path)
		}
	}
	w := setupPost("server/credential-add/preview", "", []byte(credentialBody(map[string]any{"username": ""})), func(q *Request) Response { return Response{Code: "invalid", ID: "one"} })
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"field":"username"`) || strings.Contains(w.Body.String(), registryToken) {
		t.Fatal(w.Code, w.Body)
	}
}

func TestCredentialAnswers(t *testing.T) {
	use := &CredentialUse{ID: "one", Registry: "ghcr.io", Owner: "acme", LastCheck: "refused"}
	for _, tc := range []struct {
		res  Response
		code int
		want string
	}{
		{Response{Code: "credential_refused", Registry: "ghcr.io", Credential: use}, 409, `"registry":"ghcr.io"`},
		{Response{Code: "credential_refused", Registry: "ghcr.io", Credential: use}, 409, `"credential":{"id":"one","registry":"ghcr.io","owner":"acme","lastCheck":"refused"}`},
		{Response{Code: "image_private", Registry: "ghcr.io"}, 409, `"registry":"ghcr.io"`},
		{Response{Code: "credential_exists"}, 409, `"code":"credential_exists"`},
		{Response{Code: "image_lookup", Image: &ImageLookup{Credential: use}}, 200, `"credential":{"id":"one"`},
	} {
		w := setupPost("images/lookup", "", []byte(`{"image":"ghcr.io/acme/shop:1"}`), func(*Request) Response { return tc.res })
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.want) {
			t.Error(w.Code, w.Body)
		}
	}
	r := httptest.NewRequest("GET", "https://host/api/v1/server/credentials", nil)
	r.Header.Set("Cookie", sessionCookie+"=session")
	w := httptest.NewRecorder()
	sessionHTTP(func(q *Request) Response {
		if q.Action != "credentials" {
			t.Error(q.Action)
		}
		return Response{Code: "credentials", Registries: &CredentialList{Items: []SavedCredential{{ID: "one", Registry: "ghcr.io", Username: "robot", LastCheck: "none", Sites: []string{}}}}}
	}).ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `{"items":[{"id":"one","registry":"ghcr.io","username":"robot","createdAt":"","changedAt":"","lastCheck":"none","sites":[]}]}`) {
		t.Fatal(w.Code, w.Body)
	}
}
