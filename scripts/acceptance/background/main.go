// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Disposable acceptance fixture. Run with a writable synthetic /uploads.
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

var version = "dev"

func serve(ctx context.Context, server *http.Server, listener net.Listener) error {
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(drain)
	}
}

func main() {
	if len(os.Args) == 1 {
		http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "Keelstead Go", version) })
		if os.Getenv("RECORD_START") == "1" {
			f, err := os.OpenFile("/uploads/starts", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
			if err != nil {
				log.Fatal(err)
			}
			if _, err := fmt.Fprintln(f, version); err != nil {
				log.Fatal(err)
			}
			if err := f.Close(); err != nil {
				log.Fatal(err)
			}
		}
		server := &http.Server{Addr: ":8080", ReadHeaderTimeout: 5 * time.Second}
		draining := make(chan struct{})
		server.RegisterOnShutdown(func() { close(draining) })
		http.HandleFunc("/drain-test", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintln(w, "started", version)
			w.(http.Flusher).Flush()
			select {
			case <-draining:
				fmt.Fprintln(w, "finished", version)
			case <-r.Context().Done():
			case <-time.After(3 * time.Minute):
			}
		})
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		listener, err := net.Listen("tcp", server.Addr)
		if err != nil {
			log.Fatal(err)
		}
		if err := serve(ctx, server, listener); err != nil {
			log.Fatal(err)
		}
		return
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM)
	f, err := os.OpenFile("/uploads/events", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	event := func(action string) {
		if _, err := fmt.Fprintln(f, os.Args[1], version, action); err != nil {
			log.Fatal(err)
		}
	}
	event("started")
	<-stop
	event("draining")
	time.Sleep(2 * time.Second)
	event("finished")
}
