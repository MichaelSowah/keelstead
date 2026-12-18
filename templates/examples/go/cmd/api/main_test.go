// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHealth(t *testing.T) {
	t.Setenv("FAIL_HEALTH", "")
	w := httptest.NewRecorder()
	handle(w, httptest.NewRequest("GET", "/health", nil))
	if w.Code != 200 || w.Body.String() != "Keelstead Go\n" {
		t.Fatal(w.Code, w.Body)
	}
}

func TestShutdownCompletesActiveRequest(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	draining := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		select {
		case <-draining:
			io.WriteString(w, "complete")
		case <-r.Context().Done():
		}
	})}
	server.RegisterOnShutdown(func() { close(draining) })
	done := make(chan error, 1)
	go func() { done <- serve(ctx, server, listener) }()
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || string(data) != "complete" {
		t.Fatal(string(data), err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
