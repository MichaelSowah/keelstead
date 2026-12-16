// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"time"
)

func handle(w http.ResponseWriter, r *http.Request) {
	if os.Getenv("FAIL_HEALTH") == "1" {
		http.Error(w, "unavailable", 503)
		return
	}
	fmt.Fprintln(w, "Keelstead Go")
}
func main() {
	server := &http.Server{Addr: ":8080", Handler: http.HandlerFunc(handle), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
