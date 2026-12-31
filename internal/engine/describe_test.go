// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/testutil"
)

func TestDescribe(t *testing.T) {
	for name, mode := range map[string]testutil.Mode{"token service": {}, "password": {Basic: true}, "public": {Public: true}} {
		t.Run(name, func(t *testing.T) {
			r := testutil.NewRegistry(t, "robot", secretToken)
			r.Config = map[string]any{"User": "", "ExposedPorts": map[string]any{"3000/tcp": struct{}{}, "2222/tcp": struct{}{}, "53/udp": struct{}{}},
				"Volumes": map[string]any{"/data": struct{}{}, "/etc/app/": struct{}{}}, "Entrypoint": []string{"/init", "--"}, "Cmd": []string{"node", "a b"}}
			digest := r.Push(t, "team/shop", "1", nil)
			r.Set(mode)
			s := &saved{Login: Login{ID: "one", Registry: r.Host, Username: "robot", Token: secretToken}}
			got, err := (&Docker{}).With(s).Describe(t.Context(), r.Host+"/team/shop", digest)
			want := Description{Ports: []int{2222, 3000}, Folders: []string{"/data", "/etc/app"}, Start: "/init -- node 'a b'", Administrator: true}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("%+v %v", got, err)
			}
			// The storage is another address, and never gets the password.
			if slices.Contains(r.Got(), "storage") {
				t.Fatal(r.Got())
			}
			if mode.Public {
				return
			}
			if _, err = (&Docker{}).Describe(t.Context(), r.Host+"/team/shop", digest); !errors.Is(err, ErrImagePrivate) {
				t.Fatal(err)
			}
			s.Token = "old"
			if _, err = (&Docker{}).With(s).Describe(t.Context(), r.Host+"/team/shop", digest); !errors.Is(err, ErrCredential) {
				t.Fatal(err)
			}
		})
	}
}

func TestDescribeTrustsNothing(t *testing.T) {
	r, other := testutil.NewRegistry(t, "robot", secretToken), testutil.NewRegistry(t, "robot", secretToken)
	digest := r.Push(t, "team/shop", "1", nil)
	other.Push(t, "team/shop", "1", nil)
	s := &saved{Login: Login{ID: "one", Registry: r.Host, Username: "robot", Token: secretToken}}
	d := (&Docker{}).With(s)
	r.Set(testutil.Mode{Basic: true, Elsewhere: "http://" + other.Host})
	if _, err := d.Describe(t.Context(), r.Host+"/team/shop", digest); err == nil || len(other.Got()) != 0 {
		t.Fatal("a redirect carried the login", err, other.Got())
	}
	r.Set(testutil.Mode{Public: true})
	if _, err := d.Describe(t.Context(), r.Host+"/team/shop", "sha256:"+strings.Repeat("a", 64)); !errors.Is(err, ErrImageMissing) {
		t.Fatal(err)
	}
	r.Config = map[string]any{"Labels": map[string]string{"x": strings.Repeat("a", maxConfig)}}
	if _, err := d.Describe(t.Context(), r.Host+"/team/big", r.Push(t, "team/big", "1", nil)); err != ErrRegistry {
		t.Fatal("no limit:", err)
	}
	// What cannot be shown or used is left out.
	folders, ports := map[string]struct{}{"/a b": {}, "/\x1b[1m": {}, "data": {}, "/ok": {}}, map[string]struct{}{"0/tcp": {}, "70000/tcp": {}, "x": {}, "80": {}}
	for i := range 40 {
		folders["/"+strings.Repeat("z", i+1)] = struct{}{}
	}
	c := imageConfig{OS: target.OS, Architecture: target.Architecture}
	c.Config.Volumes, c.Config.ExposedPorts, c.Config.User = folders, ports, "1000:0"
	c.Config.Cmd = []string{"a", "b\nc"}
	got, err := c.describe()
	if err != nil || len(got.Folders) != maxListed || got.Folders[0] != "/ok" || !slices.Equal(got.Ports, []int{80}) || got.Start != "" || got.Administrator {
		t.Fatalf("%+v %v", got, err)
	}
	for user, want := range map[string]bool{"": true, "0": true, "root": true, "0:0": true, "root:root": true, "00": true, "node": false, "1000": false, "65532:0": false} {
		c.Config.User = user
		if got, _ = c.describe(); got.Administrator != want {
			t.Error(user, got.Administrator)
		}
	}
	c.Architecture = "s390x"
	if _, err = c.describe(); err != ErrImagePlatform {
		t.Fatal(err)
	}
	// A registry with a certificate cannot send us to one without.
	hub := newReader("docker.io/library/ghost", Login{})
	if hub.base.String() != "https://registry-1.docker.io" || hub.path != "library/ghost" {
		t.Fatal(hub.base)
	}
	for at, want := range map[string]bool{"https://x.test/a": true, "http://x.test/a": false, "https://u:p@x.test/": false, "file:///etc/passwd": false, "/a": false} {
		if u, _ := url.Parse(at); hub.allowed(u) != want {
			t.Error(at)
		}
	}
	// The first connection that works says where the registry is, not a try.
	for _, c := range []struct {
		first, next string
		tried       []string
		want        bool
	}{
		{"203.0.113.1", "203.0.113.2", nil, true}, {"203.0.113.1", "10.0.0.5", nil, false}, {"203.0.113.1", "100.100.100.200", nil, false}, {"203.0.113.1", "127.0.0.1", nil, false},
		{"203.0.113.1", "127.0.0.1", []string{"10.0.0.5", "100.64.0.1"}, false}, {"10.0.0.5", "10.0.0.6", nil, true}, {"::ffff:10.0.0.5", "10.0.0.6", nil, true}, {"100.64.0.1", "10.0.0.6", nil, true},
	} {
		d := &registryDoor{}
		for _, at := range append(c.tried, c.first) {
			if err := d.allow(netip.MustParseAddr(at)); err != nil {
				t.Fatal(at, err)
			}
		}
		d.reached(netip.MustParseAddr(c.first))
		if (d.allow(netip.MustParseAddr(c.next)) == nil) != c.want {
			t.Errorf("%+v", c)
		}
	}
	// Nor to an address inside this server.
	for _, host := range []string{r.Host, "169.254.169.254"} {
		q, err := http.NewRequestWithContext(t.Context(), "GET", "https://"+host+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		if c, err := hub.client.Transport.RoundTrip(q); err == nil {
			c.Body.Close()
			t.Fatal("reached", host)
		} else if !strings.Contains(err.Error(), "private address") {
			t.Fatal(err)
		}
	}
}
