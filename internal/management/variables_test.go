// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestParseSeveralVariables(t *testing.T) {
	const one = `{"name":"A","kind":"secret","mode":"add","value":"x"}`
	list := func(items ...string) string { return `{"variables":[` + strings.Join(items, ",") + `]}` }
	many := func(n int) string {
		var all []string
		for i := range n {
			all = append(all, fmt.Sprintf(`{"name":"V%d","kind":"secret","mode":"add","value":""}`, i))
		}
		return list(all...)
	}
	for body, want := range map[string]bool{
		list(one): true,
		list(one, `{"name":"B","kind":"setting","mode":"replace","value":""}`):        true,
		list(one, `{"name":"MY_HOST","kind":"secret","mode":"add","link":"DB_HOST"}`): true,
		`{"variables":[` + one + `],"restart":true}`:                                  true,
		many(512):          true,
		many(513):          false,
		`{"variables":[]}`: false,
		`{"variables":[` + one + `],"restart":false}`:                                                         false,
		`{"variables":[` + one + `],"count":1}`:                                                               false,
		`{"variables":[` + one + `],"name":"A"}`:                                                              false,
		list(one, one):                                                                                        false,
		list(`{"name":"A","kind":"secret","mode":"add"}`):                                                     false,
		list(`{"name":"A","kind":"secret","mode":"add","value":null}`):                                        false,
		list(`{"name":"A","kind":"secret","mode":"add","value":"x","link":"DB_HOST"}`):                        false,
		list(`{"name":"A","kind":"secret","mode":"add","value":"x","more":1}`):                                false,
		list(`{"name":"A","kind":"other","mode":"add","value":"x"}`):                                          false,
		list(`{"name":"A","kind":"secret","mode":"set","value":"x"}`):                                         false,
		list(`{"name":"A B","kind":"secret","mode":"add","value":"x"}`):                                       false,
		list(`{"name":"A","kind":"secret","mode":"add","value":"x\ny"}`):                                      false,
		list(`{"name":"A","kind":"secret","mode":"add","value":"\u0000link:DB_PASSWORD"}`):                    false,
		list(`{"name":"MY_HOST","kind":"setting","mode":"add","link":"DB_HOST"}`):                             false,
		list(`{"name":"MY_HOST","kind":"secret","mode":"add","link":"APP_KEY"}`):                              false,
		list(`{"name":"DB_HOST","kind":"secret","mode":"add","link":"DB_HOST"}`):                              false,
		list(`{"name":"PGHOST","kind":"secret","mode":"add","link":"DB_HOST"}`):                               false,
		list(`{"name":"APP_URL","kind":"secret","mode":"add","link":"DB_HOST"}`):                              false,
		list(`{"name":"A","kind":"secret","mode":"add","value":"` + strings.Repeat("x", MaxSetting+1) + `"}`): false,
	} {
		in, ok := ParseDeployment("env-set_preview", []byte(body))
		if ok != want || ok && len(in.Variables) == 0 {
			t.Errorf("%.120s: %t", body, ok)
		}
	}
	confirm := `,"draftId":"` + setupKey + `","planDigest":"` + strings.Repeat("a", 64) + `","expectedRevision":1}`
	for body, want := range map[string]bool{
		`{"count":3` + confirm:                           true,
		`{"count":3,"restart":true` + confirm:            true,
		`{"count":0` + confirm:                           false,
		`{"count":513` + confirm:                         false,
		`{"count":1,"variables":[` + one + `]` + confirm: false,
		`{"count":1,"name":"A"` + confirm:                false,
		`{"variables":[` + one + `]` + confirm:           false,
	} {
		if _, ok := ParseDeployment("env-set", []byte(body)); ok != want {
			t.Errorf("%.120s: %t", body, ok)
		}
	}
}

// The page learns which variable or limit it was. A value never comes back.
func TestSeveralVariablesReplies(t *testing.T) {
	item := func(name, value string) string {
		return fmt.Sprintf(`{"name":"%s","kind":"secret","mode":"add","value":"%s"}`, name, value)
	}
	big := make([]string, 8)
	for i := range big {
		big[i] = item(fmt.Sprintf("V%d", i), strings.Repeat("x", MaxSetting))
	}
	for name, tc := range map[string]struct {
		items  []string
		status int
		code   string
	}{
		"one is too large":  {[]string{item("A", "x"), item("BIG", strings.Repeat("y", MaxSetting+1))}, http.StatusBadRequest, `"code":"value_too_large"`},
		"all are too large": {big, http.StatusRequestEntityTooLarge, `"code":"import_too_large"`},
		"twice":             {[]string{item("A", "x"), item("A", "x")}, http.StatusBadRequest, `"code":"setting_conflict"`},
	} {
		w := setupPost("environments/"+setupKey+"/env-set/preview", "", []byte(`{"variables":[`+strings.Join(tc.items, ",")+`]}`), func(q *Request) Response {
			return Response{Code: "invalid"}
		})
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) || strings.Contains(w.Body.String(), "yyy") {
			t.Errorf("%s: %d %.200s", name, w.Code, w.Body)
		}
	}
}
