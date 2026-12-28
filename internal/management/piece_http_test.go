// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A piece over a slow line gets more time than any other request, and only a few
// at once, so nobody can fill the service with half requests.
func TestSlowPieces(t *testing.T) {
	const short, long = 300 * time.Millisecond, 2 * time.Second
	srv := httptest.NewUnstartedServer(pieceHTTP(sessionHTTP(func(q *Request) Response {
		if q.Action == UploadPiece && string(q.Body) != "abcdef" {
			t.Errorf("%q", q.Body)
		}
		return Response{Code: q.Action, Upload: &Upload{ID: q.Target}}
	}), long))
	srv.Config.ReadTimeout, srv.Config.WriteTimeout = short, short+200*time.Millisecond
	srv.Start()
	defer srv.Close()
	open := func(path, kind string) net.Conn {
		t.Helper()
		c, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		fmt.Fprintf(c, "POST /api/v1/files/uploads%s HTTP/1.1\r\nHost: x\r\nContent-Type: %s\r\nContent-Length: 6\r\n\r\nabc", path, kind)
		return c
	}
	answer := func(c net.Conn) (int, string) {
		t.Helper()
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		res, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			return 0, err.Error()
		}
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	piece := "/" + filesID + "/pieces/0"
	c := open(piece, "application/octet-stream")
	time.Sleep(2 * short)
	fmt.Fprint(c, "def")
	if code, body := answer(c); code != 200 || !strings.Contains(body, filesID) {
		t.Fatal(code, body)
	}
	// Every other request has the short time.
	c = open("/"+filesID+"/finish", "application/json")
	start := time.Now()
	if code, body := answer(c); code == 200 || time.Since(start) > long/2 {
		t.Fatal(code, body, time.Since(start))
	}
	// Those that nobody goes on with end too, and leave room for others.
	waiting := make([]net.Conn, openPieces)
	start = time.Now()
	for i := range waiting {
		waiting[i] = open(piece, "application/octet-stream")
	}
	time.Sleep(short / 3)
	if code, body := answer(open(piece, "application/octet-stream")); code != 429 || !strings.Contains(body, `"code":"busy"`) || time.Since(start) > long/2 {
		t.Fatal(code, body)
	}
	if res, err := http.Get(srv.URL + "/api/v1/session"); err != nil || res.StatusCode == 429 {
		t.Fatal(res, err)
	}
	if code, body := answer(waiting[0]); code == 200 || time.Since(start) < long/2 || time.Since(start) > 2*long {
		t.Fatal(code, body, time.Since(start))
	}
	for _, c := range waiting {
		c.Close()
	}
	time.Sleep(short)
	c = open(piece, "application/octet-stream")
	fmt.Fprint(c, "def")
	if code, body := answer(c); code != 200 {
		t.Fatal(code, body)
	}
}
