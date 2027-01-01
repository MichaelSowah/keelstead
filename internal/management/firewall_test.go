// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestToolRequests(t *testing.T) {
	var got Request
	answer := Response{Code: FirewallRead, Firewall: &FirewallState{Enabled: true}}
	h := sessionHTTP(func(r *Request) Response {
		got = *r
		got.Body, got.Password, got.Code = append([]byte{}, r.Body...), append([]byte{}, r.Password...), append([]byte{}, r.Code...)
		return answer
	})
	send := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://ks.test"+path, strings.NewReader(body))
		r.RequestURI = path
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", "https://ks.test")
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "s"})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const fw, settle, restart = "/api/v1/server/firewall", "/api/v1/server/firewall/settle", "/api/v1/server/services/restart"
	const rule = `"rule":{"name":"x","port":"81","protocol":"TCP","family":"Both","source":"","action":"Allow"}`
	for _, c := range []struct{ path, body, action, sent string }{
		{fw, `{"action":"on","allowed":["3000"],"password":"pw","code":"123456"}`, FirewallChange, `{"action":"on","allowed":["3000"]}`},
		{fw, `{"action":"on","allowed":[],"password":"pw"}`, FirewallChange, `{"action":"on","allowed":[]}`},
		{fw, `{"action":"off","password":"pw"}`, FirewallChange, `{"action":"off"}`},
		{fw, `{"action":"add",` + rule + `,"password":"pw"}`, FirewallChange, `{"action":"add",` + rule + `}`},
		{fw, `{"action":"edit","id":"a",` + rule + `,"password":"pw"}`, FirewallChange, `{"action":"edit","id":"a",` + rule + `}`},
		{fw, `{"action":"remove","id":"a","password":"pw"}`, FirewallChange, `{"action":"remove","id":"a"}`},
		{settle, `{"keep":true}`, FirewallSettle, `{"keep":true}`},
		{settle, `{"keep":false}`, FirewallSettle, `{"keep":false}`},
		{restart, `{"service":"agent","code":"123456"}`, ServiceRestart, `{"service":"agent"}`},
	} {
		if w := send("POST", c.path, c.body); got.Action != c.action || string(got.Body) != c.sent || w.Code != 200 {
			t.Errorf("%s: %s %s %d", c.body, got.Action, got.Body, w.Code)
		}
		if _, ok := ParseFirewall(got.Body); c.path == fw && !ok {
			t.Errorf("the agent refuses %s", got.Body)
		}
		if want := strings.Contains(c.body, "password"); want != (string(got.Password) == "pw") || strings.Contains(c.body, "code") != (string(got.Code) == "123456") {
			t.Errorf("%s: %q %q", c.body, got.Password, got.Code)
		}
	}
	for _, c := range [][2]string{
		{fw, `{"action":"reset","password":"pw"}`}, {fw, `{"action":"off","id":"a"}`}, {fw, `{"action":"on"}`}, {fw, `{"action":"add"}`}, {fw, `{"action":"off","Password":"pw"}`},
		{fw, `{"action":"add","rule":{"name":"x"}}`}, {fw, `{"action":"add",` + strings.Replace(rule, `"Allow"`, `"Allow","readOnly":false`, 1) + `}`}, {fw, `{"action":"off","code":"12345"}`},
		{fw, `{"action":"off","action":"on"}`}, {settle, `{}`}, {settle, `{"keep":null}`}, {settle, `{"keep":true,"password":"pw"}`},
		{restart, `{"service":"caddy"}`}, {restart, `{"service":"agent","password":"pw"}`}, {restart, `{"service":"agent"} {}`},
	} {
		if send("POST", c[0], c[1]); got.Action != "invalid_post" || len(got.Body) > 0 {
			t.Errorf("%s: %s", c[1], got.Action)
		}
	}
	if w := send("GET", fw, ""); got.Action != FirewallRead || !strings.Contains(w.Body.String(), `"enabled":true`) {
		t.Error(got.Action, w.Body)
	}
	answer = Response{Code: ServiceRestart}
	if w := send("POST", restart, `{"service":"api"}`); w.Code != http.StatusNoContent {
		t.Error(w.Code)
	}
	for _, code := range toolRefusals {
		answer = Response{Code: code}
		if w := send("POST", settle, `{"keep":true}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"`+code+`"`) {
			t.Error(code, w.Code, w.Body)
		}
	}
}
