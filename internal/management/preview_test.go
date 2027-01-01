// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const (
	previewAt   = "site-3f9a1c20.localhost:9443"
	previewPath = "/.well-known/keelstead-preview"

	previewID = "11111111-1111-4111-8111-000000000018"
)

var previewValue = strings.Repeat("a", 43)

// previewLab records what reaches the agent and what reaches the dashboard.
func previewLab(t *testing.T, answer Response) (http.Handler, *[]Request, *int) {
	t.Helper()
	var calls []Request
	dashboard := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { dashboard++; w.WriteHeader(http.StatusTeapot) })
	return previewHTTP(func(r *Request) Response { calls = append(calls, *r); return answer }, next), &calls, &dashboard
}
func previewCall(h http.Handler, method, host, path, body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://"+host+path, strings.NewReader(body))
	for i := 0; i < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// A private address and the dashboard never answer for each other.
func TestPreviewHosts(t *testing.T) {
	h, calls, dashboard := previewLab(t, Response{Code: "preview_ok"})
	for _, host := range []string{"ks-test.localhost:9443", "site-3f9a1c20.localhost", "site-3f9a1c20.localhost:8443", "site-3f9a1c20.localhost.:9443", "SITE-3f9a1c20.localhost:9443", "shop.test:9443"} {
		for _, path := range []string{"/check", previewPath, "/"} {
			if w := previewCall(h, "GET", host, path, "", "Cookie", PreviewCookie+"="+previewValue); w.Code != http.StatusTeapot {
				t.Fatal(host, path, w.Code)
			}
		}
	}
	if len(*calls) != 0 || *dashboard != 18 {
		t.Fatal(*calls, *dashboard)
	}
	for _, path := range []string{"/", "/api/v1/", "/api/v1/session", "/check/", "/Check", "/%63heck", previewPath + "?x=1", previewPath + "/", "/index.html"} {
		if w := previewCall(h, "GET", previewAt, path, ""); w.Code != http.StatusNotFound || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(path, w.Code)
		}
	}
	if w := previewCall(h, "GET", "copy-22222222-2222-4222-8222-000000000019.localhost:9443", "/x", ""); w.Code != http.StatusNotFound {
		t.Fatal(w.Code)
	}
	if len(*calls) != 0 || *dashboard != 18 {
		t.Fatal("answered for the dashboard")
	}
}

func TestPreviewCheck(t *testing.T) {
	h, calls, _ := previewLab(t, Response{Code: "preview_ok"})
	cookie := PreviewCookie + "=" + previewValue
	w := previewCall(h, "GET", previewAt, "/check", "", "Cookie", "a=b; "+cookie+"; c=d", "Cookie", "__Host-keelstead=other", "X-Keelstead-Site", previewID)
	if w.Code != http.StatusNoContent || len(w.Header()["Set-Cookie"]) != 0 || len(*calls) != 1 {
		t.Fatal(w.Code, *calls)
	}
	// Caddy keeps the visitor's query on the question.
	for _, query := range []string{"?", "?x=1", "?/check"} {
		if w = previewCall(h, "GET", previewAt, "/check"+query, "", "Cookie", cookie, "X-Keelstead-Site", previewID); w.Code != http.StatusNoContent {
			t.Fatal(query, w.Code)
		}
	}
	if got := (*calls)[0]; got.Action != "preview_check" || got.Host != previewAt || got.Session != previewValue || got.Target != previewID || got.Challenge != "" || got.Origin != "" || got.Proof != "" || got.Password != nil {
		t.Fatalf("%+v", got)
	}
	for name, headers := range map[string][]string{
		"none":               {},
		"another name":       {"Cookie", "__Host-keelstead=" + previewValue},
		"twice":              {"Cookie", cookie + "; " + cookie},
		"twice in two lines": {"Cookie", cookie, "Cookie", cookie},
		"short":              {"Cookie", cookie[:len(cookie)-1]},
		"long":               {"Cookie", cookie + "a"},
		"quoted":             {"Cookie", PreviewCookie + `="` + previewValue + `"`},
		"other characters":   {"Cookie", cookie[:len(cookie)-1] + "+"},
	} {
		*calls = nil
		w = previewCall(h, "GET", previewAt, "/check", "", append(headers, "X-Keelstead-Site", previewID)...)
		if w.Code != http.StatusUnauthorized || len(*calls) != 0 || !strings.Contains(w.Body.String(), "This private preview is closed. Open it again from Keelstead.") {
			t.Fatal(name, w.Code, *calls)
		}
	}
	// Only Caddy says which site this is, once.
	for name, sites := range map[string][]string{"no site": {}, "two sites": {previewID, previewID}, "no ID": {"one"}} {
		*calls = nil
		headers := []string{"Cookie", cookie}
		for _, id := range sites {
			headers = append(headers, "X-Keelstead-Site", id)
		}
		if w = previewCall(h, "GET", previewAt, "/check", "", headers...); w.Code != http.StatusUnauthorized || len(*calls) != 0 {
			t.Fatal(name, w.Code, *calls)
		}
	}
	for code, status := range map[string]int{"session": 401, "origin": 401, "unavailable": 503, "": 503} {
		h, _, _ = previewLab(t, Response{Code: code, Token: "private"})
		w = previewCall(h, "GET", previewAt, "/check", "", "Cookie", cookie, "X-Keelstead-Site", previewID)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || strings.Contains(w.Body.String(), "private\"") {
			t.Fatal(code, w.Code)
		}
	}
	if w = previewCall(h, "POST", previewAt, "/check", "", "Cookie", cookie); w.Code != http.StatusNotFound {
		t.Fatal(w.Code)
	}
}

// The entry page gives this browser a secret of its own and shows only the
// digest. The agent hears of it from the dashboard, never from here.
func TestPreviewEntryPage(t *testing.T) {
	h, calls, _ := previewLab(t, Response{Code: "preview_ok"})
	seen := map[string]bool{}
	// The application can plant a cookie of that name. It is never reused.
	for _, headers := range [][]string{{}, {"Cookie", PreviewCookie + "=" + previewValue}} {
		w := previewCall(h, "GET", previewAt, previewPath, "", headers...)
		page, csp := w.Body.String(), w.Header().Get("Content-Security-Policy")
		_, rest, _ := strings.Cut(page, "<script>")
		script, _, ok := strings.Cut(rest, "</script>")
		sum := sha256.Sum256([]byte(script))
		if w.Code != 200 || !ok || len(*calls) != 0 || !strings.Contains(csp, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") {
			t.Fatal(w.Code, csp)
		}
		for _, want := range []string{"default-src 'none'", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'none'"} {
			if !strings.Contains(csp, want) {
				t.Fatal(csp)
			}
		}
		if strings.Contains(csp, "unsafe") || strings.Contains(csp, "connect-src") || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal(w.Header())
		}
		set := w.Header()["Set-Cookie"]
		if len(set) != 1 {
			t.Fatal(set)
		}
		value, attributes, _ := strings.Cut(strings.TrimPrefix(set[0], PreviewCookie+"="), "; ")
		if !previewToken.MatchString(value) || value == previewValue || seen[value] || attributes != "Path=/; HttpOnly; Secure; SameSite=Lax" {
			t.Fatal(set)
		}
		seen[value] = true
		sum = sha256.Sum256([]byte(value))
		if strings.Contains(page, value) || strings.Count(page, `data-challenge="`+base64.RawURLEncoding.EncodeToString(sum[:])+`"`) != 1 {
			t.Fatal("the page shows the secret, or not its digest")
		}
		if !strings.Contains(script, "e.source !== from") || !strings.Contains(script, "window.close()") {
			t.Fatal("cannot be closed by the dashboard")
		}
		if away, tell := strings.Index(script, "window.opener = null"), strings.Index(script, "postMessage("); away < 0 || tell < away {
			t.Fatal("keeps its way back to the dashboard")
		}
	}
	// There is nothing to exchange, and only a visit gives out a value.
	for _, method := range []string{"HEAD", "POST", "PUT"} {
		if w := previewCall(h, method, previewAt, previewPath, `{"ticket":"`+previewValue+`"}`, "Content-Type", "application/json", "Origin", "https://"+previewAt); w.Code != http.StatusNotFound || w.Header().Get("Set-Cookie") != "" || len(*calls) != 0 {
			t.Fatal(method, w.Code)
		}
	}
}

// A page with many files waits its turn. It never fills the agent's slots.
func TestPreviewChecksWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var now, most atomic.Int32
		h := previewHTTP(func(*Request) Response {
			most.Store(max(most.Load(), now.Add(1)))
			time.Sleep(100 * time.Millisecond)
			now.Add(-1)
			return Response{Code: "preview_ok"}
		}, http.NotFoundHandler())
		codes := make(chan int, 60)
		for range 60 {
			go func() {
				codes <- previewCall(h, "GET", previewAt, "/check", "", "Cookie", PreviewCookie+"="+previewValue, "X-Keelstead-Site", previewID).Code
			}()
		}
		for range 60 {
			if code := <-codes; code != http.StatusNoContent {
				t.Error(code)
			}
		}
		if most.Load() != previewChecks {
			t.Error(most.Load())
		}
	})
}

func TestPreviewPaths(t *testing.T) {
	const id = "17d50b48-8983-429e-baeb-7ec122d43c75"
	challenge := `{"challenge":"` + previewValue + `"}`
	for _, tc := range []struct{ path, key, body, action, target string }{
		{"environments/address", "", `{}`, "preview_address", ""},
		{"environments/address", setupKey, `{}`, "invalid_post", ""},
		{"environments/address", "", `{"address":"a"}`, "invalid_post", ""},
		{"environments/address/preview", "", `{}`, "invalid_post", ""},
		{"environments/" + id + "/address", "", `{}`, "invalid_post", ""},
		{"environments/" + id + "/open", "", challenge, "preview_open", id},
		{"environments/" + id + "/open", setupKey, challenge, "invalid_post", ""},
		{"environments/" + id + "/open", "", `{}`, "invalid_post", ""},
		{"environments/" + id + "/open", "", `{"challenge":"a"}`, "invalid_post", ""},
		{"environments/" + id + "/open", "", `{"challenge":"` + previewValue + `","x":1}`, "invalid_post", ""},
		{"environments/" + id + "/open", "", challenge + "{}", "invalid_post", ""},
		{"environments/address", "", challenge, "invalid_post", ""},
		{"environments/" + id + "/wordpress/login", "", challenge, WordPressLogin, id},
		{"environments/" + id + "/wordpress/login", "", `{}`, WordPressLogin, id},
		{"environments/" + id + "/wordpress/login", setupKey, challenge, "invalid_post", ""},
		{"environments/" + id + "/wordpress/login", "", `{"challenge":""}`, "invalid_post", ""},
		{"environments/" + id + "/wordpress/login", "", `{"challenge":"` + previewValue + `","user":"ama"}`, WordPressLogin, id},
		{"environments/" + id + "/wordpress/login", "", `{"user":"kofi@a.test"}`, WordPressLogin, id},
		{"environments/" + id + "/wordpress/login", "", `{"user":""}`, "invalid_post", ""},
		{"environments/" + id + "/wordpress/login", "", `{"user":"a\nb"}`, "invalid_post", ""},
		{"environments/" + id + "/wordpress/login", "", `{"name":"ama"}`, "invalid_post", ""},
		{"environments/" + id + "/wordpress/login/preview", "", challenge, "invalid_post", ""},
		{"environments/wordpress/login", "", challenge, "invalid_post", ""},
		{"environments/" + id + "/open", "", ``, "invalid_post", ""},
		{"environments/" + id + "/open/preview", "", challenge, "invalid_post", ""},
		{"environments/open", "", challenge, "invalid_post", ""},
	} {
		w := setupPost(tc.path, tc.key, []byte(tc.body), func(q *Request) Response {
			if q.Action != tc.action || q.Target != tc.target || len(q.Body) != 0 || q.Proof != "bound" || (q.Challenge == previewValue) != (tc.action != "invalid_post" && strings.Contains(tc.body, previewValue)) || (q.User != "") != (tc.action == WordPressLogin && strings.Contains(tc.body, "user")) {
				t.Errorf("%s: %+v", tc.path, q)
			}
			return Response{Code: tc.action, Address: "site-3f9a1c20.localhost", Pass: "one.pass"}
		})
		want := `{"address":"site-3f9a1c20.localhost"}`
		if tc.action == WordPressLogin {
			want = `{"pass":"one.pass"}`
		}
		if ok := tc.action != "invalid_post"; ok != (w.Code == 200 && w.Body.String() == want+"\n") {
			t.Error(tc.path, w.Code, w.Body.String())
		}
	}
	if w := setupPost("environments/setup/preview", "", setupForm(nil), func(*Request) Response { return Response{Code: "address_expired"} }); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "address_expired") {
		t.Error(w.Code, w.Body.String())
	}
}

// A code that is not in the list of answers reaches the page as a server that
// does not answer.
func TestNodeRefusalsReachThePage(t *testing.T) {
	for _, code := range []string{"packages_missing", "wrong_platform", "no_node_image", "node_upgrade", "files_type", "start_invalid", "start_shell", "start_package", "start_required", "start_missing", "start_address", "writable_modules", "writable_start", "writable_unclear"} {
		w := setupPost("environments/setup/preview", "", setupForm(nil), func(*Request) Response { return Response{Code: code} })
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"`+code+`"`) {
			t.Error(code, w.Code, w.Body.String())
		}
	}
}
