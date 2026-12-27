// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"
)

// A lookup asks the registry through Docker and downloads nothing.
func TestLookup(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	other := "s390x"
	for name, tc := range map[string]struct {
		status    int
		message   string
		platforms []map[string]string
		digest    string
		want      error
	}{
		"for this server": {200, "", []map[string]string{{"os": "linux", "architecture": other}, {"os": "linux", "architecture": target.Architecture}}, digest, nil},
		// Docker names no platform for one OCI image outside an index.
		"platform not named":    {200, "", nil, digest, nil},
		"for other servers":     {200, "", []map[string]string{{"os": "linux", "architecture": other}, {"os": "unknown", "architecture": "unknown"}}, digest, ErrImagePlatform},
		"for another system":    {200, "", []map[string]string{{"os": "windows", "architecture": target.Architecture}}, digest, ErrImagePlatform},
		"no usable digest":      {200, "", []map[string]string{{"os": "linux", "architecture": target.Architecture}}, "sha256:x", ErrRegistry},
		"no such tag":           {404, "manifest unknown", nil, "", ErrImageMissing},
		"sign-in needed":        {401, "pull access denied", nil, "", ErrImagePrivate},
		"refused":               {403, "denied", nil, "", ErrImagePrivate},
		"registry is not there": {500, "dial tcp: lookup registry.example", nil, "", ErrRegistry},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/v1.49/distribution/ghcr.io/team/shop:1.0/json" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				if tc.status != 200 {
					json.NewEncoder(w).Encode(map[string]string{"message": tc.message})
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"Descriptor": map[string]string{"digest": tc.digest}, "Platforms": tc.platforms})
			}))
			defer srv.Close()
			d := &Docker{api: lookupClient(t, srv)}
			defer d.Close()
			got, platform, err := d.Lookup(t.Context(), "ghcr.io/team/shop:1.0")
			if !errors.Is(err, tc.want) || tc.want == nil && (got != digest || platform != map[bool]string{true: "", false: "linux/" + target.Architecture}[tc.platforms == nil]) {
				t.Fatal(got, platform, err)
			}
			if tc.want != nil && (err.Error() != tc.want.Error() || got != "") {
				t.Fatal("repeats registry text", err)
			}
		})
	}
}

func lookupClient(t *testing.T, srv *httptest.Server) *client.Client {
	t.Helper()
	api, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.49"))
	if err != nil {
		t.Fatal(err)
	}
	return api
}

func TestLookupTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	d := &Docker{api: lookupClient(t, srv)}
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, _, err := d.Lookup(ctx, "ghcr.io/team/shop:1.0"); err != ErrRegistry {
		t.Fatal(err)
	}
}
