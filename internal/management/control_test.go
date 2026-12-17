// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInertHTTP(t *testing.T) {
	for _, tt := range []struct {
		method, url string
		ready       bool
		status      int
	}{
		{"GET", "/api/v1/", true, 200}, {"GET", "/api/v1/", false, 503}, {"GET", "/api/v1/jobs", true, 404}, {"POST", "/api/v1/login", true, 404}, {"GET", "/api/v1/?a=b", true, 404},
	} {
		w := httptest.NewRecorder()
		inert(func() error {
			if !tt.ready {
				return errors.New("internal detail")
			}
			return nil
		}).ServeHTTP(w, httptest.NewRequest(tt.method, tt.url, nil))
		if w.Code != tt.status || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "internal") {
			t.Fatal(tt, w)
		}
	}
}
func TestVersionHandshakeOnly(t *testing.T) {
	dir, e := os.MkdirTemp("/tmp", "ks-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.Remove(dir)
	addr := &net.UnixAddr{Name: filepath.Join(dir, "sock"), Net: "unix"}
	l, e := net.ListenUnix("unix", addr)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	for _, tt := range []struct{ data, code string }{
		{`{"Protocol":1,"Version":"build"}`, "inert"},
		{`{"Protocol":1,"Version":"old"}`, "incompatible"},
		{`{"Protocol":1,"Version":"build","Action":"status"}`, "incompatible"},
		{`{"Protocol":1,"Version":"build"}{}`, "incompatible"},
		{strings.Repeat(" ", MaxFrame+1), ""},
	} {
		c, err := net.DialUnix("unix", nil, addr)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetDeadline(time.Now().Add(time.Second))
		peer, err := l.AcceptUnix()
		if err != nil {
			t.Fatal(err)
		}
		go respond(peer, "build", nil)
		if _, err = io.WriteString(c, tt.data); err != nil {
			t.Fatal(err)
		}
		if err = c.CloseWrite(); err != nil {
			t.Fatal(err)
		}
		result, err := io.ReadAll(c)
		c.Close()
		if err != nil || tt.code == "" && len(result) != 0 || tt.code != "" && string(result) != "{\"Code\":\""+tt.code+"\"}\n" {
			t.Fatal(tt.code, string(result), err)
		}
	}
}
