// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"strings"
	"testing"
)

func TestDomain(t *testing.T) {
	for _, s := range []string{"api.example.com", "API.Example.COM."} {
		if d, err := Domain(s); err != nil || d != "api.example.com" {
			t.Fatalf("normalize %q: %q %v", s, d, err)
		}
	}
	for _, s := range []string{"", "localhost", "127.0.0.1", "::1", "*.example.com", "-bad.example", "bad-.example", "a..example", "a.example..", "a.b:443", "https://app.test", "a.b\n", "K.example", strings.Repeat("x", 64) + ".test"} {
		if _, err := Domain(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestSpec(t *testing.T) {
	spec := Spec{"app.example", "docker", 8080, "/health", false}
	for _, path := range []string{"/", "/health", "/v1/ready/", "/.well-known/status"} {
		spec.Health = path
		if err := spec.Validate(); err != nil {
			t.Error(err)
		}
	}
	for _, path := range []string{"", "health", "//other", "http://other", "/a/../b", "/.", "/..", "/a//b", "/%2e", "/a?x=1", "/a#b", "/a\n", "/a\\b", "/" + strings.Repeat("a", 1024)} {
		spec.Health = path
		if spec.Validate() == nil {
			t.Errorf("accepted %q", path)
		}
	}
	spec.Health = "/"
	for _, port := range []int{-1, 0, 65536} {
		spec.Port = port
		if spec.Validate() == nil {
			t.Errorf("accepted %d", port)
		}
	}
	spec.Port = 8080
	for _, preset := range []string{"go", "php"} {
		spec.Type = preset
		if err := spec.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	spec.Type = "static"
	if spec.Validate() == nil {
		t.Fatal("accepted an unimplemented type")
	}
}

func TestPinnedImage(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("a", 64)
	for _, name := range []string{"ghcr.io/team/app", "localhost:5000/app", "registry.example:443/api", "[::1]:5000/dev/test", "docker.io/library/nginx"} {
		if err := Image(name + digest); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"", "alpine", "repo/api", "repo.io/app:latest", "https://ghcr.io/team/app", "ghcr.io/team/App", "ghcr.io:99999/app", "ghcr.io:0/app", "user:password@ghcr.io/app", "host..com/api"} {
		if Image(name+digest) == nil {
			t.Errorf("accepted %q", name)
		}
	}
	for _, d := range []string{"", ":latest", digest[:len(digest)-1], digest + "a", strings.ToUpper(digest), "@sha512:" + strings.Repeat("1", 128)} {
		if Image("ghcr.io/team/app"+d) == nil {
			t.Errorf("accepted %q", d)
		}
	}
}

func TestNodeRuntimeSpec(t *testing.T) {
	s := Spec{"app.example", "node", 8080, "/health", false}
	if err := s.ValidateRuntime(); err != nil {
		t.Fatal(err)
	}
	if s.Validate() == nil {
		t.Fatal("registration enabled before the lifecycle review")
	}
	for _, change := range []func(*Spec){
		func(p *Spec) { p.SPA = true },
		func(p *Spec) { p.Port = 0 },
		func(p *Spec) { p.Port = 65536 },
		func(p *Spec) { p.Health = "" },
		func(p *Spec) { p.Health = "/../" },
	} {
		bad := s
		change(&bad)
		if bad.ValidateRuntime() == nil {
			t.Fatalf("invalid runtime spec accepted: %+v", bad)
		}
	}
}
