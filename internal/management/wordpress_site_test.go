// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/http"
	"strings"
	"testing"
)

func TestWordPressRequests(t *testing.T) {
	long := strings.Repeat("a", 201)
	for body, ok := range map[string]bool{
		`{"kind":"plugin","query":"contact form"}`: true, `{"kind":"theme","query":"https://wordpress.org/themes/x/"}`: true,
		`{"kind":"core","query":"x"}`: false, `{"kind":"plugin","query":""}`: false, `{"kind":"plugin","query":"` + long + `"}`: false,
		`{"kind":"plugin"}`: false, `{"kind":"plugin","query":"x","site":"y"}`: false, `[]`: false,
	} {
		if _, got := ParsePackageSearch([]byte(body)); got != ok {
			t.Error(body, got)
		}
	}
	for _, v := range []struct{ route, body, action string }{
		{"wordpress/check", `{}`, WordPressLook}, {"wordpress/search", `{"kind":"plugin","query":"mail"}`, WordPressSearch},
		{"wordpress/check", `{"now":true}`, ""}, {"wordpress/search", `{"kind":"x","query":"mail"}`, ""},
	} {
		var got *Request
		w := setupPost("environments/"+filesID+"/"+v.route, "", []byte(v.body), func(r *Request) Response {
			got = r
			return Response{Code: r.Action, WordPress: &WordPressState{Checking: true, Plugins: []WordPressItem{}}, Packages: &WordPressPackages{Items: []WordPressPackage{}}}
		})
		if v.action == "" {
			if got == nil || got.Action != "invalid_post" || len(got.Body) != 0 {
				t.Errorf("%+v: %d %+v", v, w.Code, got)
			}
			continue
		}
		if got == nil || got.Action != v.action || got.Target != filesID || w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), "{") {
			t.Errorf("%+v: %d %s", v, w.Code, w.Body)
		}
	}
}

func TestWordPressActionBodies(t *testing.T) {
	for _, v := range []struct {
		op, body, code string
	}{
		{WordPressPassword, `{"adminPassword":"twelve signs"}`, ""},
		{WordPressPassword, `{"adminPassword":"short"}`, "wordpress_password"},
		{WordPressPassword, `{}`, "invalid"},
		{WordPressPassword, `{"adminPassword":"twelve signs","updates":true}`, "invalid"},
		{WordPressUpdates, `{"updates":false}`, ""},
		{WordPressUpdates, `{"updates":"no"}`, "invalid"},
		{WordPressUpdates, `{}`, "invalid"},
		{WordPressUpdates, `{"updates":true,"adminPassword":"twelve signs"}`, "invalid"},
	} {
		in, ok := ParseDeployment(v.op+"_preview", []byte(v.body))
		code := ""
		if !ok {
			code = "invalid"
			if refused := passwordRefused(v.op+"_preview", []byte(v.body)); refused.Code != "" {
				code = refused.Code
			}
		}
		if code != v.code {
			t.Errorf("%s %s: %q", v.op, v.body, code)
		}
		if ok && in.AdminPassword != nil {
			t.Error("the password stays in the selection")
		}
	}
}
