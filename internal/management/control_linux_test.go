// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPeerAndListenerShutdown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err := net.DialUnix("unix", nil, ln.Addr().(*net.UnixAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	conn, err := ln.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	uid := uint32(os.Geteuid())
	if !peer(conn, uid) || peer(conn, uid+1) || !peer(client, uid) {
		t.Fatal("peer UID not enforced")
	}

	for _, disable := range []bool{true, false} {
		local, err := net.ListenUnix("unix", &net.UnixAddr{Name: path + "-watch", Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		ticks := make(chan time.Time, 1)
		done := make(chan struct{})
		go func() {
			watchListener(ctx, local, Identity{UID: uid}, "test", ticks, func() bool { return false }, nil)
			close(done)
		}()
		if disable {
			ticks <- time.Now()
		} else {
			cancel()
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			cancel()
			t.Fatal("optional listener did not stop")
		}
		cancel()
		if _, e := os.Lstat(path + "-watch"); !os.IsNotExist(e) {
			t.Fatal("listener still published", e)
		}
	}
}

// The agent has places for everybody that the API lets through from outside, and
// those of the tunnel on top.
func TestStrangersLeaveTheTunnelItsPlaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	const strangers, tunnel = previewChecks + panelChecks + panelCalls, 8
	stop, held := make(chan struct{}), atomic.Int32{}
	done := make(chan error, 1)
	go func() {
		done <- serve(t.Context(), ln, uint32(os.Geteuid()), "test", func(_ context.Context, r Request) Response {
			held.Add(1)
			<-stop
			return Response{Code: "session"}
		})
	}()
	var all sync.WaitGroup
	for i := range strangers + tunnel {
		all.Go(func() {
			r := Request{Action: "session", Host: "test"}
			if i < strangers {
				r.Address = "198.51.100.7"
			}
			if got := exchange(path, "test", &r); got.Code != "session" {
				t.Error("request", i, got.Code)
			}
		})
	}
	until := time.Now().Add(3 * time.Second)
	for held.Load() < strangers+tunnel && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if held.Load() != strangers+tunnel {
		t.Error("at the agent at once", held.Load())
	}
	close(stop)
	all.Wait()
	ln.Close()
	<-done
}
