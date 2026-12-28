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

// A stopped container, a mount of a part of the folder and one of the folder
// itself count. A neighbor with a longer name and a parent do not.
func TestMounted(t *testing.T) {
	body := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Query().Get("all") != "1" {
			t.Error(r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		if body == "" {
			w.WriteHeader(500)
		}
		io.WriteString(w, `[{"Id":"other"},{"Id":"one","State":"exited","Mounts":[{"Source":"/data/other"},{"Source":"`+body+`"}]}]`)
	}))
	defer srv.Close()
	api, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.48"))
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	d := &Docker{api: api}
	for source, want := range map[string]bool{"/data/kept/storage": true, "/data/kept/storage/app": true, "/data/kept/storage2": false, "/data/kept": false} {
		body = source
		if got, err := d.Mounted(t.Context(), "/data/kept/storage"); err != nil || got != want {
			t.Error(source, got, err)
		}
	}
	body = ""
	if _, err = d.Mounted(t.Context(), "/data/kept/storage"); err == nil {
		t.Error("no answer counts as free")
	}
}
