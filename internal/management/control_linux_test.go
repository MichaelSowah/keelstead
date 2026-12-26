// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"context"
	"net"
	"os"
	"path/filepath"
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
			watchListeners(ctx, []socket{{path + "-watch", 1, func(_ context.Context, c *net.UnixConn) { c.Close() }, local}}, Identity{UID: uid}, ticks, func() bool { return false })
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
