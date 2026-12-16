// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// A disposable application with in-memory delivery counters. It never
// contacts a provider or schedules real jobs. See docs/milestones/v0.2.md.
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"
)

type report struct {
	Environment string         `json:"environment"`
	Namespace   string         `json:"namespace"`
	Actions     map[string]int `json:"actions"`
}

func exercise(get func(string) string) report {
	r := report{Environment: get("KEELSTEAD_ENVIRONMENT"), Namespace: get("KEELSTEAD_QUEUE_NAMESPACE"), Actions: map[string]int{}}
	for _, name := range []string{"EMAIL", "PAYMENTS", "WEBHOOKS", "QUEUE", "SCHEDULER"} {
		r.Actions[name] = 0
		// Each adapter has an in-memory sink in place of a live service.
		if get("KEELSTEAD_"+name) != "disabled" {
			r.Actions[name]++
		}
	}
	return r
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "exercise" {
		if err := json.NewEncoder(os.Stdout).Encode(exercise(os.Getenv)); err != nil {
			log.Fatal(err)
		}
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		if os.Getenv("KEELSTEAD_ENVIRONMENT") == "staging" && (r.Header.Get("X-Keelstead-Environment") != "staging" || r.Header.Get("X-Keelstead-Integrations") != "disabled") {
			http.Error(w, "missing preview markers", 503)
			return
		}
		w.WriteHeader(200)
	})
	mux.HandleFunc("POST /exercise", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		_ = json.NewEncoder(w).Encode(exercise(os.Getenv))
	})
	server := http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
