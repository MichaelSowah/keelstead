// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const panelHost = "panel.example.com"

// wholeAPI is the handler that Run serves, with an agent of the test.
func wholeAPI(call func(*Request) Response) http.Handler {
	pages := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "the dashboard") })
	call = limitCalls(call)
	return panelHTTP(call, previewHTTP(call, managementHTTP(pieceHTTP(sessionHTTP(call), pieceTime), pages)))
}

func visitPanel(h http.Handler, method, host, path, body string, change func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://"+host+path, strings.NewReader(body))
	r.Host = host
	r.Header.Set(VisitorHeader, "198.51.100.7")
	if change != nil {
		change(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// No path answers before the agent said yes, whatever it is.
func TestPanelEveryPathIsGuarded(t *testing.T) {
	var answer atomic.Value
	var asked atomic.Int32
	h := wholeAPI(func(r *Request) Response {
		if r == nil || r.Action != PanelCheck {
			asked.Add(1)
			return Response{Code: "inert"}
		}
		return answer.Load().(Response)
	})
	for code, status := range map[string]int{"panel_password": 401, "panel_network": 403, "origin": 421, "unavailable": 503, "busy": 503, "throttled": 429, "": 503, "anything": 503} {
		answer.Store(Response{Code: code})
		for _, path := range []string{"GET /", "GET /assets/index.js", "GET /favicon.ico", "GET /setup", "GET /api/v1/", "GET /api/v1/session", "GET /api/v1/environments",
			"POST /api/v1/login", "POST /api/v1/setup", "POST /api/v1/files/uploads/x/pieces/1", "GET /check", "GET /.well-known/keelstead-preview", "OPTIONS /", "HEAD /", "GET /api", "GET //", "GET /..%2f"} {
			method, path, _ := strings.Cut(path, " ")
			for _, host := range []string{panelHost, "site-3f9a1c20." + panelHost, "other.example.com"} {
				w := visitPanel(h, method, host, path, "", nil)
				if w.Code != status || strings.Contains(w.Body.String(), "the dashboard") || asked.Load() != 0 || w.Header().Get("Cache-Control") != "no-store" || len(w.Result().Cookies()) != 0 {
					t.Fatalf("%q: %s %s%s: %d %q", code, method, host, path, w.Code, w.Body)
				}
				if got := w.Header().Get("WWW-Authenticate"); (got != "") != (code == "panel_password") {
					t.Error(code, got)
				}
				if got := w.Header().Get(PanelHeader); (got != "") != (code != "unavailable") {
					t.Error(code, "mark", got)
				}
			}
		}
	}
	answer.Store(Response{Code: "panel_ok"})
	if w := visitPanel(h, "GET", panelHost, "/", "", nil); w.Code != 200 || w.Body.String() != "the dashboard" {
		t.Error(w.Code, w.Body)
	}
}

// The agent hears who connected, and only from Caddy.
func TestPanelDescribesTheVisitor(t *testing.T) {
	var got []Request
	h := wholeAPI(func(r *Request) Response {
		got = append(got, *r)
		if r.Action == PanelCheck {
			return Response{Code: "panel_ok"}
		}
		return Response{Code: "session"}
	})
	basic := base64.StdEncoding.EncodeToString([]byte("team:secret"))
	visitPanel(h, "GET", panelHost, "/api/v1/session", "", func(r *http.Request) {
		r.Header.Set("CF-Connecting-IP", "192.0.2.1")
		r.Header.Set("X-Forwarded-For", "192.0.2.2")
		r.SetBasicAuth("team", "secret")
		for name, value := range map[string]string{sessionCookie: "of the tunnel", publicCookies.session: "of this address", browserCookie: "known"} {
			r.AddCookie(&http.Cookie{Name: name, Value: value})
		}
	})
	if len(got) != 2 {
		t.Fatal(len(got))
	}
	for _, r := range got {
		if r.Address != "198.51.100.7" || r.Reported != "192.0.2.1" || r.Basic != basic || r.Known != "known" {
			t.Errorf("%+v", r)
		}
	}
	if got[0].Session != "" || got[1].Session != "of this address" {
		t.Error("the wrong cookie", got[0].Session, got[1].Session)
	}

	// Two addresses are none, and the agent refuses that.
	got = nil
	visitPanel(h, "GET", panelHost, "/", "", func(r *http.Request) { r.Header.Add(VisitorHeader, "192.0.2.3") })
	if got[0].Address != "" {
		t.Error("chose one of two", got[0].Address)
	}

	// In the tunnel nobody can claim an address.
	got = nil
	visitPanel(h, "GET", "ks-test.localhost:9443", "/api/v1/session", "", func(r *http.Request) {
		r.Header.Set("CF-Connecting-IP", "192.0.2.1")
		r.SetBasicAuth("team", "secret")
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "of the tunnel"})
		r.AddCookie(&http.Cookie{Name: publicCookies.session, Value: "of the other one"})
	})
	if len(got) != 1 || got[0].Address+got[0].Reported+got[0].Basic+got[0].Known != "" || got[0].Session != "of the tunnel" {
		t.Errorf("%+v", got)
	}
}

func TestPanelCookies(t *testing.T) {
	h := wholeAPI(func(r *Request) Response {
		switch r.Action {
		case "login":
			return Response{Code: "login_ok", Token: "token", Known: map[bool]string{true: "known"}[r.Address != ""]}
		case "session":
			return Response{Code: "challenge", Challenge: "challenge"}
		}
		return Response{Code: "panel_ok"}
	})
	names := func(host, method, path, body string) (out []string) {
		w := visitPanel(h, method, host, path, body, func(r *http.Request) {
			r.Header.Set("Origin", "https://"+host)
			r.Header.Set("Content-Type", "application/json")
		})
		for _, c := range w.Result().Cookies() {
			if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
				t.Error("a weak cookie", c)
			}
			out = append(out, c.Name)
		}
		return
	}
	login := `{"email":"first@example.com","password":"x"}`
	for _, x := range []struct{ host, method, path, body, want string }{
		{panelHost, "GET", "/api/v1/session", "", "__Host-keelstead-public-login"},
		{panelHost, "POST", "/api/v1/login", login, "__Host-keelstead-browser __Host-keelstead-public __Host-keelstead-public-login"},
		{"ks-test.localhost:9443", "GET", "/api/v1/session", "", "__Host-keelstead-login"},
		{"ks-test.localhost:9443", "POST", "/api/v1/login", login, "__Host-keelstead __Host-keelstead-login"},
	} {
		if got := strings.Join(names(x.host, x.method, x.path, x.body), " "); got != x.want {
			t.Error(x.host, x.path, got)
		}
	}
}

// Strangers take every place of the public address, and the tunnel still answers.
func TestPanelFloodLeavesTheTunnel(t *testing.T) {
	stop, held := make(chan struct{}), atomic.Int32{}
	h := wholeAPI(func(r *Request) Response {
		if r.Address != "" {
			held.Add(1)
			defer held.Add(-1)
			<-stop
		}
		return Response{Code: "session"}
	})
	var all sync.WaitGroup
	for range openVisits {
		all.Go(func() { visitPanel(h, "GET", panelHost, "/api/v1/session", "", nil) })
	}
	until := time.Now().Add(5 * time.Second)
	for held.Load() < panelChecks && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	began := time.Now()
	w := visitPanel(h, "GET", "ks-test.localhost:9443", "/api/v1/session", "", nil)
	if w.Code != 401 || time.Since(began) > time.Second {
		t.Error("the tunnel waits", w.Code, time.Since(began))
	}
	if held.Load() != panelChecks {
		t.Error("at the agent at once", held.Load())
	}
	close(stop)
	all.Wait()
}

func TestPanelRequests(t *testing.T) {
	var got Request
	h := wholeAPI(func(r *Request) Response {
		if r.Action == PanelCheck {
			return Response{Code: "panel_ok"}
		}
		got = *r
		got.Body, got.Password, got.Code = append([]byte{}, r.Body...), append([]byte{}, r.Password...), append([]byte{}, r.Code...)
		return Response{Code: "invalid"}
	})
	for _, x := range []struct{ path, body, action, sent string }{
		{"on", `{"domain":"panel.example.com","password":"p","code":"123456"}`, PanelOn, `{"domain":"panel.example.com"}`},
		{"on", `{"password":"p"}`, "invalid_post", ""},
		{"on", `{"domain":"a.example.com","networks":[],"password":"p"}`, "invalid_post", ""},
		{"off", `{}`, PanelOff, `{}`},
		{"off", `{"code":"123456"}`, PanelOff, `{}`},
		{"off", `{"password":"p"}`, "invalid_post", ""},
		{"save", `{"basic":false,"networks":[],"timeout":30,"password":"p"}`, PanelSave, `{"basic":false,"networks":[],"timeout":30}`},
		{"save", `{"basic":true,"user":"team","basicPassword":"secret","networks":["192.0.2.0/24"],"timeout":15,"password":"p"}`, PanelSave,
			`{"basic":true,"basicPassword":"secret","networks":["192.0.2.0/24"],"timeout":15,"user":"team"}`},
		{"save", `{"basic":false,"timeout":30,"password":"p"}`, "invalid_post", ""},
		{"save", `{"basic":false,"networks":null,"timeout":30,"password":"p"}`, "invalid_post", ""},
		{"save", `{"basic":false,"networks":["everywhere"],"timeout":30,"password":"p"}`, "invalid_post", ""},
		{"save", `{"basic":false,"basicPassword":"secret","networks":[],"timeout":30,"password":"p"}`, "invalid_post", ""},
		{"save", `{"basic":true,"user":"a:b","networks":[],"timeout":30,"password":"p"}`, "invalid_post", ""},
		{"save", `{"basic":false,"networks":[],"timeout":31,"password":"p"}`, "invalid_post", ""},
	} {
		got = Request{}
		visitPanel(h, "POST", panelHost, "/api/v1/server/panel/"+x.path, x.body, func(r *http.Request) {
			r.Header.Set("Origin", "https://"+panelHost)
			r.Header.Set("Content-Type", "application/json")
		})
		if got.Action != x.action || string(got.Body) != x.sent {
			t.Errorf("%s %s: %s %s", x.path, x.body, got.Action, got.Body)
		}
	}
	visitPanel(h, "GET", panelHost, "/api/v1/server/panel", "", nil)
	if got.Action != PanelRead {
		t.Error(got.Action)
	}
}

// A preview below the address is never the dashboard, and the other way round.
func TestPanelPreviewHosts(t *testing.T) {
	var seen []string
	h := wholeAPI(func(r *Request) Response {
		seen = append(seen, r.Action+" "+r.Host)
		switch r.Action {
		case PanelCheck:
			return Response{Code: "panel_ok"}
		case "preview_check":
			return Response{Code: "preview_ok"}
		}
		return Response{Code: "session"}
	})
	at := "site-3f9a1c20." + panelHost
	w := visitPanel(h, "GET", at, "/check", "", func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: PreviewCookie, Value: strings.Repeat("a", 43)})
		r.Header.Set(previewSite, "11111111-1111-4111-8111-000000000018")
	})
	if w.Code != 204 || seen[len(seen)-1] != "preview_check "+at {
		t.Error(w.Code, seen)
	}
	if w = visitPanel(h, "GET", at, "/api/v1/session", "", nil); w.Code != 404 {
		t.Error("the dashboard answers there", w.Code)
	}
	if w = visitPanel(h, "GET", panelHost, "/check", "", nil); w.Code == 204 {
		t.Error("the check answers at the dashboard")
	}
}

// Requests that do not arrive hold their places. One customer cannot hold all. Who
// that is, the agent says: behind Cloudflare everybody seems to come from there.
func TestPanelOneAddressLeavesRoom(t *testing.T) {
	h := wholeAPI(func(r *Request) Response {
		if r != nil && r.Action == PanelCheck {
			return Response{Code: "panel_ok", Visitor: strings.TrimPrefix(r.Address, "104.16.1.1 for ")}
		}
		return Response{Code: "authenticated"}
	})
	var all sync.WaitGroup
	var bodies []*io.PipeWriter
	from := func(address string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(VisitorHeader, address) }
	}
	busy := atomic.Int32{}
	for range openVisits {
		body, end := io.Pipe()
		bodies = append(bodies, end)
		all.Go(func() {
			r := httptest.NewRequest("POST", "https://"+panelHost+"/api/v1/login", body)
			r.Host = panelHost
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", "https://"+panelHost)
			from("104.16.1.1 for one")(r)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code == http.StatusServiceUnavailable {
				busy.Add(1)
			}
		})
	}
	until := time.Now().Add(5 * time.Second)
	for busy.Load() < openVisits-openVisits/2 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if w := visitPanel(h, "GET", panelHost, "/", "", from("104.16.1.1 for two")); w.Code != 200 {
		t.Error("somebody else", w.Code)
	}
	if w := visitPanel(h, "GET", panelHost, "/", "", from("104.16.1.1 for one")); w.Code != 503 {
		t.Error("the same customer", w.Code)
	}
	for _, b := range bodies {
		b.Close()
	}
	all.Wait()
	if w := visitPanel(h, "GET", panelHost, "/", "", from("104.16.1.1 for one")); w.Code != 200 {
		t.Error("the places are not free again", w.Code)
	}
}

// A browser asks for up to 250 files of one site at once. The editor of WordPress
// has 150, and without some of them it stays empty.
func TestPanelPreviewWithManyFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var now, most atomic.Int32
		h := wholeAPI(func(r *Request) Response {
			most.Store(max(most.Load(), now.Add(1)))
			time.Sleep(5 * time.Millisecond)
			now.Add(-1)
			if r.Action == PanelCheck {
				return Response{Code: "panel_ok", Visitor: r.Address}
			}
			return Response{Code: "preview_ok"}
		})
		codes := make(chan int, 250)
		for range cap(codes) {
			go func() {
				codes <- visitPanel(h, "GET", "site-3f9a1c20."+panelHost, "/check", "", func(r *http.Request) {
					r.AddCookie(&http.Cookie{Name: PreviewCookie, Value: strings.Repeat("a", 43)})
					r.Header.Set(previewSite, "01b14e78-50bf-48b9-9019-3dd394dd7105")
				}).Code
			}()
		}
		got := map[int]int{}
		for range cap(codes) {
			got[<-codes]++
		}
		if got[http.StatusNoContent] != cap(codes) {
			t.Error(got)
		}
		if most.Load() > panelChecks+previewChecks {
			t.Error("at the agent at once", most.Load())
		}
	})
}

// Strangers at a preview take no place from the dashboard.
func TestPanelPreviewsLeaveTheDashboard(t *testing.T) {
	stop, held := make(chan struct{}), atomic.Int32{}
	h := wholeAPI(func(r *Request) Response {
		if r != nil && r.Host != panelHost {
			held.Add(1)
			<-stop
		}
		return Response{Code: "panel_ok", Visitor: "x"}
	})
	var all sync.WaitGroup
	for range 250 {
		all.Go(func() { visitPanel(h, "GET", "site-3f9a1c20."+panelHost, "/check", "", nil) })
	}
	until := time.Now().Add(5 * time.Second)
	for held.Load() < panelChecks && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	began := time.Now()
	if w := visitPanel(h, "GET", panelHost, "/", "", nil); w.Code != 200 || time.Since(began) > time.Second {
		t.Error("the dashboard waits", w.Code, time.Since(began))
	}
	close(stop)
	all.Wait()
}

// Each visit is an open file of the service, and so is each question to the agent.
// Without a free one it cannot ask, and everybody hears that it does not answer.
// Caddy is turned away when more connect at the same moment than can queue.
func TestServiceMayOpenEnoughFiles(t *testing.T) {
	visits := openVisits + previewVisits
	for name, x := range map[string]struct {
		line  string
		least int
	}{
		// As many again are for the tunnel, which has no limit of its own.
		"service": {"LimitNOFILE", 2 * (visits + agentPlaces)},
		"socket":  {"Backlog", visits},
	} {
		unit, err := os.ReadFile("../../packaging/systemd/keelstead-api." + name)
		if err != nil {
			t.Fatal(err)
		}
		line := regexp.MustCompile(`(?m)^` + x.line + `=(\d+)$`).FindSubmatch(unit)
		if line == nil {
			t.Fatal("no", x.line)
		}
		if n, _ := strconv.Atoi(string(line[1])); n < x.least {
			t.Error(x.line, n)
		}
	}
}

// What opens previews and takes files has places for each of the two addresses.
func TestPanelHasPlacesOfItsOwn(t *testing.T) {
	stop, held := make(chan struct{}), atomic.Int32{}
	h := wholeAPI(func(r *Request) Response {
		if r.Action == PanelCheck {
			return Response{Code: "panel_ok"}
		}
		if r.Address != "" {
			held.Add(1)
			<-stop
		}
		return Response{Code: "session"}
	})
	piece := "/api/v1/files/uploads/01b14e78-50bf-48b9-9019-3dd394dd7105/pieces/0"
	preview := func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: PreviewCookie, Value: strings.Repeat("a", 43)})
		r.Header.Set(previewSite, "01b14e78-50bf-48b9-9019-3dd394dd7105")
	}
	var all sync.WaitGroup
	for range previewChecks {
		all.Go(func() { visitPanel(h, "GET", "site-3f9a1c20."+panelHost, "/check", "", preview) })
	}
	until := time.Now().Add(5 * time.Second)
	for held.Load() < previewChecks && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if held.Load() != previewChecks {
		t.Fatal("previews at the agent", held.Load())
	}
	began := time.Now()
	visitPanel(h, "GET", "site-3f9a1c20.localhost:9443", "/check", "", preview)
	if time.Since(began) > time.Second {
		t.Error("a preview in the tunnel waits", time.Since(began))
	}
	close(stop)
	all.Wait()
	// A file that does not arrive.
	slow := func(host string) func() {
		body, end := io.Pipe()
		all.Go(func() {
			r := httptest.NewRequest("POST", "https://"+host+piece, body)
			r.Host = host
			r.Header.Set("Origin", "https://"+host)
			r.Header.Set("Content-Type", "application/octet-stream")
			r.Header.Set("X-CSRF-Token", strings.Repeat("a", 43))
			r.AddCookie(&http.Cookie{Name: cookieNames(publicCookies).session, Value: strings.Repeat("a", 43)})
			if host == panelHost {
				r.Header.Set(VisitorHeader, "198.51.100.7")
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
		})
		return func() { end.Close() }
	}
	var ends []func()
	for range openPieces {
		ends = append(ends, slow(panelHost))
	}
	time.Sleep(200 * time.Millisecond)
	if w := visitPanel(h, "POST", "ks-test.localhost:9443", piece, "x", nil); w.Code == 429 {
		t.Error("no place for a file in the tunnel")
	}
	for _, end := range ends {
		end()
	}
	all.Wait()
}
