// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/api/types/container"
)

// Every way to end a running version gives it its own time.
func TestGracePeriod(t *testing.T) {
	s := site.Site{Spec: site.Spec{Port: 8080}, ServerID: "host", ID: "site", GraceSeconds: 50,
		Candidate: site.Candidate{ID: "job", ContainerID: "id", Step: "draining"}}
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/stop"):
			asked = append(asked, r.URL.Query().Get("t"))
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/containers/id/json"):
			_ = json.NewEncoder(w).Encode(container.InspectResponse{ID: "id", Name: "/" + name(s), Config: createOptions(s, "net", "32000").Config, State: &container.State{Running: true}})
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"missing"}`))
		}
	}))
	defer srv.Close()
	d := &Docker{api: lookupClient(t, srv)}
	defer d.Close()
	for _, grace := range []int{0, 1, 60} {
		s.Candidate.Serving.GraceSeconds = grace
		if err := d.Stop(t.Context(), s); err != nil {
			t.Fatal(err)
		}
		if err := d.Remove(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}
	// A version from before the setting keeps the 15 seconds it had.
	if want := []string{"15", "15", "1", "1", "60", "60"}; !slices.Equal(asked, want) {
		t.Fatal(asked)
	}
}
