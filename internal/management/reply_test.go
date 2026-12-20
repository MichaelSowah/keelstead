// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// largestLogPage is the biggest page the agent can send: 10,000 lines
// whose JSON-encoded text fills LogBytes with the most-escaped character.
func largestLogPage() *LogPage {
	const lines = 10000
	text := strings.Repeat("<", LogBytes/6/lines)
	p := &LogPage{Status: "ok", NextCursor: strings.Repeat("0", 19) + "." + strings.Repeat("A", 43), Truncated: true}
	at := time.Date(2026, 12, 20, 23, 59, 59, 999999999, time.UTC).Format(time.RFC3339Nano)
	for range lines {
		p.Lines = append(p.Lines, LogLine{Time: at, Stream: "err", Text: text})
	}
	return p
}

func TestReplyLimit(t *testing.T) {
	b, err := json.Marshal(Response{Code: "ok", Logs: largestLogPage()})
	if err != nil {
		t.Fatal(err)
	}
	if len(b) <= MaxFrame || len(b) >= MaxReply {
		t.Fatalf("largest log reply is %d bytes, want between %d and %d", len(b), MaxFrame, MaxReply)
	}
}

// TestReplyThroughSocket sends the largest log page across a real socket,
// as the API reads it from the agent.
func TestReplyThroughSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "ks")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "a.sock"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	page := largestLogPage()
	go func() {
		for {
			c, err := ln.AcceptUnix()
			if err != nil {
				return
			}
			go respond(c, "v-test", func(_ context.Context, r Request) Response {
				if r.Action != "logs" {
					return Response{Code: "invalid"}
				}
				return Response{Code: "ok", Logs: page}
			})
		}
	}()
	for _, want := range []int{0, len(page.Lines)} {
		c, err := net.DialUnix("unix", nil, ln.Addr().(*net.UnixAddr))
		if err != nil {
			t.Fatal(err)
		}
		action := "logs"
		if want == 0 {
			action = "server"
		}
		r := roundTrip(c, "v-test", &Request{Action: action})
		c.Close()
		got := 0
		if r.Logs != nil {
			got = len(r.Logs.Lines)
		}
		if got != want || want > 0 && (r.Code != "ok" || r.Logs.Lines[0] != page.Lines[0]) || want == 0 && r.Code != "invalid" {
			t.Fatalf("%s: code %q, %d lines", action, r.Code, got)
		}
	}
}
