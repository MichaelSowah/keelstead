// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const partJob = "17d50b48-8983-429e-baeb-7ec122d43c75"

func partSocket(t *testing.T) *net.UnixListener {
	t.Helper()
	dir, err := os.MkdirTemp("", "ks")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "p.sock"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

type closing struct {
	io.Reader
	closed chan struct{}
}

func (c closing) Close() error { close(c.closed); return nil }

// partLab is the real web service with its own limits, in front of the real
// socket for parts. Only the agent's decision is made up.
func partLab(t *testing.T, handle PartHandler) (url string) {
	t.Helper()
	agent := partSocket(t)
	go func() {
		for {
			c, err := agent.AcceptUnix()
			if err != nil {
				return
			}
			go respondPart(t.Context(), c, "v-test", handle)
		}
	}()
	send := func(w http.ResponseWriter, r *Request) (Response, bool) {
		c, err := net.DialUnix("unix", nil, agent.Addr().(*net.UnixAddr))
		if err != nil {
			t.Error(err)
			return Response{Code: "unavailable"}, false
		}
		defer c.Close()
		return relayPart(c, "v-test", w, r)
	}
	call := func(r *Request) Response { return Response{Code: "invalid"} }
	srv := newServer(sessionHTTP(call, send))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return "http://" + ln.Addr().String() + "/api/v1/jobs/" + partJob + "/export/parts/"
}

func askPart(t *testing.T, url string) *http.Response {
	t.Helper()
	r, err := http.NewRequest("POST", url, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://host:9443")
	r.Header.Set("X-CSRF-Token", "proof")
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "session"})
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

// One part may take longer than any other answer of the web service.
func TestSlowPart(t *testing.T) {
	t.Parallel()
	want := bytes.Repeat([]byte("0123456789abcdef"), PartSize/16)
	closed := make(chan struct{})
	url := partLab(t, func(_ context.Context, r Request) (Response, io.ReadCloser) {
		if r.Action != "database_part" || r.Target != partJob || r.Cursor != "7" || r.Session != "session" || r.Proof != "proof" || r.Origin != "https://host:9443" {
			t.Errorf("%+v", r)
		}
		return Response{Code: "database_part", Part: &Part{Size: PartSize, Total: 9 << 20}}, closing{bytes.NewReader(want), closed}
	})
	begin := time.Now()
	res := askPart(t, url+"7")
	if res.StatusCode != 200 || res.ContentLength != PartSize || res.Header.Get("X-Keelstead-Size") != strconv.Itoa(9<<20) ||
		res.Header.Get("Content-Type") != "application/octet-stream" || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatal(res.StatusCode, res.Header)
	}
	var got bytes.Buffer
	for {
		n, err := io.CopyN(&got, res.Body, PartSize/8)
		if err != nil && err != io.EOF {
			t.Fatal(got.Len(), err)
		}
		if n == 0 {
			break
		}
		time.Sleep(1100 * time.Millisecond)
	}
	if !bytes.Equal(got.Bytes(), want) || time.Since(begin) < Deadline+2*time.Second {
		t.Fatal(got.Len(), time.Since(begin))
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the file stays open")
	}
}

// Stopping the agent or the dashboard does not wait for a slow reader.
func TestStoppedPart(t *testing.T) {
	ln := partSocket(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	closed, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		c, err := ln.AcceptUnix()
		if err != nil {
			t.Error(err)
			return
		}
		respondPart(ctx, c, "v-test", func(context.Context, Request) (Response, io.ReadCloser) {
			return Response{Code: "database_part", Part: &Part{Size: PartSize, Total: PartSize}}, closing{bytes.NewReader(make([]byte, PartSize)), closed}
		})
	}()
	c, err := net.DialUnix("unix", nil, ln.Addr().(*net.UnixAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err = json.NewEncoder(c).Encode(hello{Protocol, "v-test", &Request{}}); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	stop()
	select {
	case <-done:
		<-closed
	case <-time.After(5 * time.Second):
		t.Fatal("waits for the reader")
	}
}

// A refusal is an ordinary answer without any byte of the file.
func TestRefusedPart(t *testing.T) {
	for code, status := range map[string]int{"session": 401, "csrf": 403, "not_found": 404, "transfer_busy": 409} {
		res := askPart(t, partLab(t, func(context.Context, Request) (Response, io.ReadCloser) { return Response{Code: code}, nil })+"0")
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != status || !strings.Contains(string(body), `"code":"`+code+`"`) || res.Header.Get("X-Keelstead-Size") != "" {
			t.Error(code, res.StatusCode, string(body))
		}
	}
}

// Whatever goes wrong in the middle, the browser never takes less for all.
func TestBrokenPart(t *testing.T) {
	short := partLab(t, func(context.Context, Request) (Response, io.ReadCloser) {
		return Response{Code: "database_part", Part: &Part{Size: 1000, Total: 1000}}, closing{strings.NewReader("half"), make(chan struct{})}
	})
	res := askPart(t, short+"0")
	if _, err := io.ReadAll(res.Body); err == nil {
		t.Error("a shorter part looks complete")
	}
	for _, p := range []*Part{nil, {Size: PartSize + 1, Total: PartSize + 1}, {Size: -1, Total: 1}, {Size: 0, Total: 0}, {Size: 2, Total: 1}} {
		url := partLab(t, func(context.Context, Request) (Response, io.ReadCloser) {
			return Response{Code: "database_part", Part: p}, closing{strings.NewReader("text"), make(chan struct{})}
		})
		if res := askPart(t, url+"0"); res.StatusCode != 503 {
			t.Errorf("%+v: %d", p, res.StatusCode)
		}
	}
}

func TestPartAddress(t *testing.T) {
	for path, want := range map[string]string{
		"/export/parts/0": "database_part 0", "/export/parts/16383": "database_part 16383", "/export/done": "database_done ", "/export/stop": "database_stop ",
		"/export/parts/": "", "/export/parts/00": "", "/export/parts/01": "", "/export/parts/-1": "", "/export/parts/+1": "",
		"/export/parts/1000000": "", "/export/parts/1/2": "", "/export/parts/x": "", "/export": "", "/export/parts/0?x=1": "",
	} {
		for _, body := range []string{"{}", "", `{"a":1}`} {
			r := httptest.NewRequest("POST", "https://host:9443/api/v1/jobs/"+partJob+path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			var q Request
			parseAction(r, &q)
			got := ""
			if q.Action != "" {
				got = q.Action + " " + q.Cursor
			}
			if expect := want; body != "{}" && got != "" || body == "{}" && (got != expect || got != "" && q.Target != partJob) {
				t.Errorf("%s with %q: %q", path, body, got)
			}
		}
	}
}

// Only a short line of the right build is read from the socket for parts.
func TestPartHeader(t *testing.T) {
	good := `{"Protocol":1,"Version":"v-test","Action":"database_part"}` + "\n"
	for _, tc := range []struct{ send, want string }{
		{good, "asked"}, {strings.Replace(good, "v-test", "v-other", 1), "incompatible"}, {strings.Replace(good, "Action", "Other", 1), "incompatible"},
		{`{"Protocol":1,"Version":"v-test"}` + "\n", "incompatible"}, {strings.Repeat("x", MaxFrame+1) + "\n", ""},
	} {
		ln := partSocket(t)
		go func() {
			if c, err := ln.AcceptUnix(); err == nil {
				respondPart(t.Context(), c, "v-test", func(context.Context, Request) (Response, io.ReadCloser) { return Response{Code: "asked"}, nil })
			}
		}()
		c, err := net.DialUnix("unix", nil, ln.Addr().(*net.UnixAddr))
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(3 * time.Second))
		io.WriteString(c, tc.send)
		got, _ := io.ReadAll(c)
		c.Close()
		if tc.want == "" && len(got) > 0 || tc.want != "" && !strings.Contains(string(got), `"Code":"`+tc.want+`"`) {
			t.Errorf("%.40q: %q", tc.send, got)
		}
	}
}

// testHTTP is the API without the socket for parts.
func testHTTP(call func(*Request) Response) http.Handler { return sessionHTTP(call, nil) }
