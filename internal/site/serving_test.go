// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestServingOfOneVersion(t *testing.T) {
	s := Site{Spec: Spec{Domain: "app.test", Type: "docker", Port: 8080, Health: "/"}, MemoryMiB: 512, GraceSeconds: 20}
	if got := s.As(Candidate{}); !got.Equal(s) {
		t.Fatal("a version without a record changed the site", got)
	}
	c := Candidate{Image: "one", Serving: Serving{3000, "/up", 256, 40}}
	got := s.As(c)
	if got.Port != 3000 || got.Health != "/up" || got.MemoryMiB != 0 || got.GraceSeconds != 20 || c.Grace() != 40 || (Candidate{}).Grace() != 15 {
		t.Fatal(got, c.Grace())
	}
	// A version from before the upgrade has its port, but unknown limits.
	if got = s.As(Candidate{Serving: Serving{Port: 3000, Health: "/up"}}); got.Port != 3000 || got.MemoryMiB != 512 {
		t.Fatal(got)
	}
	// Going back takes the port with the image, and never old limits.
	if r := c.Release(); r.Serving != (Serving{Port: 3000, Health: "/up"}) || s.Serve(r.Serving) != (Serving{3000, "/up", 512, 20}) {
		t.Fatal(r, s.Serve(r.Serving))
	}
	if s.Serve(Serving{}) != (Serving{8080, "/", 512, 20}) || !s.Moves(c.Serving) || s.Moves(Serving{8080, "/", 1024, 5}) || s.Moves(Serving{}) {
		t.Fatal(s.Serve(Serving{}))
	}
	proxy := Site{Spec: Spec{Domain: "api.test", Type: "proxy", Health: "/"}}
	if proxy.Serve(Serving{Health: "/up"}) != (Serving{Health: "/up"}) {
		t.Fatal("limits without a container")
	}
	// Plan hashes and backup manifests of older inventories stay the same.
	for _, v := range []any{Candidate{}, Site{}, Candidate{Image: "one"}} {
		b, err := json.Marshal(v)
		if err != nil || strings.Contains(string(b), "Serving") || strings.Contains(string(b), "Grace") {
			t.Fatal(string(b), err)
		}
	}
}

func TestValidateServing(t *testing.T) {
	s := Site{Spec: Spec{Domain: "app.test", Type: "php", Port: 8080, Health: "/"}}
	for v, ok := range map[Serving]bool{
		{}: true, {Port: 1}: true, {Port: 65535}: true, {Port: 9999}: true, {Port: 20000}: true, {Health: "/up"}: true,
		{MemoryMiB: 256}: true, {MemoryMiB: 65536}: true, {GraceSeconds: 1}: true, {GraceSeconds: 60}: true,
		{Port: -1}: false, {Port: 65536}: false, {Port: 10000}: false, {Port: 19999}: false, {Health: "up"}: false, {Health: "/a?b"}: false,
		{Health: "/../a"}: false, {MemoryMiB: 255}: false, {MemoryMiB: 65537}: false, {GraceSeconds: -1}: false, {GraceSeconds: 61}: false,
	} {
		if err := s.ValidateServing(v); (err == nil) != ok {
			t.Error(v, err)
		}
	}
	// The site keeps a port that was allowed when it was created.
	s.Port = 10500
	if s.ValidateServing(Serving{Port: 10500}) != nil || s.ValidateServing(Serving{Port: 10501}) == nil {
		t.Error("wrong rule for the port the site already has")
	}
	proxy := Site{Spec: Spec{Domain: "api.test", Type: "proxy", Health: "/"}}
	static := Site{Spec: Spec{Domain: "www.test", Type: "static", Health: "/"}}
	if proxy.ValidateServing(Serving{Health: "/up"}) != nil || proxy.ValidateServing(Serving{Port: 80}) == nil || proxy.ValidateServing(Serving{GraceSeconds: 5}) == nil ||
		static.ValidateServing(Serving{Health: "/up"}) == nil || static.ValidateServing(Serving{Port: 80}) == nil {
		t.Error("accepted a value without a container")
	}
}

// A waiting version is checked on its own path, the running one on the site's.
func TestReadinessOfOneVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/up" {
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	port := uint16(server.Listener.Addr().(*net.TCPAddr).Port)
	s := Site{Spec: Spec{Domain: "app.test", Type: "docker", Port: 8080, Health: "/"}}
	if s.CheckHTTP(t.Context(), port) == nil {
		t.Fatal("wrong path accepted")
	}
	s.Candidate.Serving = Serving{Port: 3000, Health: "/up"}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := s.WaitReady(ctx, port); err != nil {
		t.Fatal(err)
	}
}
