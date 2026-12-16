// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestWaitReady(t *testing.T) {
	spec := Site{Spec: Spec{"app.example", "docker", 8080, "/health", false}}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != spec.Domain || r.URL.Path != spec.Health || r.Method != http.MethodGet {
			t.Error("unexpected probe")
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(200)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := spec.WaitReady(ctx, uint16(server.Listener.Addr().(*net.TCPAddr).Port)); err != nil || calls.Load() != 2 {
		t.Fatal("retry failed", err)
	}
}

func TestWaitReadyDoesNotFollowRedirects(t *testing.T) {
	spec := Site{Spec: Spec{"app.example", "docker", 8080, "/ready", false}}
	var redirected atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			redirected.Store(true)
			return
		}
		http.Redirect(w, r, "/other", http.StatusFound)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer cancel()
	err := spec.WaitReady(ctx, uint16(server.Listener.Addr().(*net.TCPAddr).Port))
	if !errors.Is(err, context.DeadlineExceeded) || redirected.Load() {
		t.Fatal("accepted redirect", err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	cancel()
	if !errors.Is(spec.WaitReady(ctx, 8080), context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	if spec.WaitReady(t.Context(), 0) == nil {
		t.Fatal("accepted unallocated port")
	}
}
