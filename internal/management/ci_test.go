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

const testKeyID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestCIBodies(t *testing.T) {
	good := map[string]string{
		CIAddKey:      `{"name":"github","publicKey":"ssh-ed25519 AAAA"}`,
		CIDiscardKey:  `{"keyId":"` + testKeyID + `"}`,
		CIStopKey:     `{"keyId":"` + testKeyID + `"}`,
		CISetAddress:  `{"host":"203.0.113.5","port":2222}`,
		CICommandsOff: `{}`,
	}
	for action, body := range good {
		if !DirectCIAction(action) || DeploymentAction(action) {
			t.Fatal(action)
		}
		if _, ok := ParseCI(action, []byte(body)); !ok {
			t.Fatal(action, body)
		}
		for other, wrong := range good {
			if _, ok := ParseCI(action, []byte(wrong)); ok && wrong != body {
				t.Fatal(action, "takes the body of", other)
			}
		}
	}
	for _, x := range [][2]string{
		{CIAddKey, `{"name":"github"}`},
		{CIAddKey, `{"name":"github","publicKey":"x","privateKey":"y"}`},
		{CIAddKey, `{"name":"github","publicKey":"` + strings.Repeat("x", 1025) + `"}`},
		{CIStopKey, `{"keyId":"` + strings.ToUpper(testKeyID) + `"}`},
		{CIStopKey, `{"keyId":"../` + testKeyID[3:] + `"}`},
		{CIStopKey, `{"KeyId":"` + testKeyID + `"}`},
		{CISetAddress, `{"host":"203.0.113.5"}`},
		{CISetAddress, `{"host":"203.0.113.5","port":"22"}`},
		{CICommandsOff, ``}, {CICommandsOff, `null`}, {CICommandsOff, `{"on":true}`}, {"ci_other", `{}`},
	} {
		if _, ok := ParseCI(x[0], []byte(x[1])); ok {
			t.Fatal(x)
		}
	}
	for _, x := range []struct {
		op, body string
		ok       bool
	}{
		{AllowCI, `{"keyId":"` + testKeyID + `"}`, true}, {AllowCI, `{}`, false}, {AllowCI, `{"keyId":"x"}`, false},
		{CICommandsOn, `{}`, true}, {CICommandsOn, `{"keyId":"` + testKeyID + `"}`, false},
	} {
		if _, ok := ParseDeployment(x.op+"_preview", []byte(x.body)); ok != x.ok {
			t.Fatal(x)
		}
	}
}

func TestCIRequests(t *testing.T) {
	id := uuid.NewString()
	var got *Request
	page := CIAccess{Kind: "image", Keys: []CIKey{}, Values: []CIValue{}}
	h := sessionHTTP(func(r *Request) Response {
		got = r
		switch {
		case r.Action == CIKeysRead:
			return Response{Code: CIKeysRead, CIKeys: &CIKeyList{Items: []SiteCIKey{}}}
		case r.Action == CIAccessRead || DirectCIAction(r.Action):
			return Response{Code: CIAccessRead, CIAccess: &page}
		}
		return Response{Code: "invalid"}
	})
	send := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", "https://panel.test")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	site := "/api/v1/environments/" + id
	for path, action := range map[string]string{site + "/ci/access": CIAccessRead, "/api/v1/server/ci": CIKeysRead} {
		w := send("GET", path, "")
		if w.Code != 200 || got.Action != action || strings.Contains(w.Body.String(), "null") {
			t.Fatal(path, got.Action, w.Code, w.Body)
		}
	}
	if got = nil; send("GET", site+"/ci", "") == nil || got.Action != "ci" {
		t.Fatal("the history moved")
	}
	for path, x := range map[string][2]string{
		"/ci/add":          {CIAddKey, `{"name":"github","publicKey":"ssh-ed25519 AAAA"}`},
		"/ci/discard":      {CIDiscardKey, `{"keyId":"` + testKeyID + `"}`},
		"/ci/stop":         {CIStopKey, `{"keyId":"` + testKeyID + `"}`},
		"/ci/address":      {CISetAddress, `{"host":"203.0.113.5","port":22}`},
		"/ci/commands-off": {CICommandsOff, `{}`},
	} {
		w := send("POST", site+path, x[1])
		var out map[string]any
		if w.Code != 200 || got.Action != x[0] || got.Target != id || json.Unmarshal(w.Body.Bytes(), &out) != nil || out["kind"] != "image" {
			t.Fatal(path, got.Action, w.Code, w.Body)
		}
		if w = send("POST", site+path, `{"more":1}`); w.Code != http.StatusBadRequest {
			t.Fatal(path, w.Code)
		}
	}
	for _, path := range []string{"/ci/allow", "/ci/commands-on", "/ci/other", "/ci/add/preview", "/ci_key_add"} {
		if send("POST", site+path, `{}`); got.Action != "invalid_post" {
			t.Fatal(path, got.Action)
		}
	}
}

// Each refusal of a key has its own answer, never "unavailable".
func TestCIRefusalStatus(t *testing.T) {
	for _, code := range CIRefusals {
		h := sessionHTTP(func(*Request) Response { return Response{Code: code} })
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/server/ci", nil))
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"`+code+`"`) {
			t.Error(code, w.Code, w.Body)
		}
	}
}
