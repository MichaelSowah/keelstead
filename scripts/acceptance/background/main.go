// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Disposable acceptance fixture. Run with a writable synthetic /uploads.
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

var version = "dev"

func main() {
	if len(os.Args) == 1 {
		http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "Keelstead Go", version) })
		log.Fatal(http.ListenAndServe(":8080", nil))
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
