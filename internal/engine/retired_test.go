// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/moby/moby/client"
)

func TestRetirementDockerReadOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("unexpected %s", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			if r.URL.Query().Get("all") != "1" {
				t.Error("must include stopped containers")
			}
			io.WriteString(w, `[{"Id":"old","Labels":{"dev.keelstead.site":"target"}},
    {"Id":"bound","Mounts":[{"Source":"/data/sites"}]},
    {"Id":"worker","Names":["/keelstead-target-worker"]},
    {"Id":"nested","Mounts":[{"Source":"/data/sites/id/sub"}]},
    {"Id":"survivor","Mounts":[{"Source":"/data/sites/id2"}]}]`)
		case strings.HasSuffix(r.URL.Path, "/networks"):
			io.WriteString(w, `[{"Id":"bridge","Labels":{"dev.keelstead.candidate":"deployment"}},{"Id":"unrelated"}]`)
		default:
			t.Error(r.URL)
		}
	}))
	defer srv.Close()
	api, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.48"))
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	blockers, err := (&Docker{api: api}).inspectRetired(t.Context(), "target", []string{"deployment"}, []string{"/data/sites/id"})
	got := strings.Join(blockers, " ")
	if err != nil || len(blockers) != 5 || !strings.Contains(got, "bridge") || strings.Contains(got, "survivor") {
		t.Fatal(got, err)
	}
}
