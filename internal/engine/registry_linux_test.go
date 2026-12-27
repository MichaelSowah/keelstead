// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/testutil"
)

// TestRegistryAcceptance uses a real Docker service and private registries
// inside this test. scripts/acceptance/registry.sh runs it.
func TestRegistryAcceptance(t *testing.T) {
	if os.Getenv("KEELSTEAD_REGISTRY_TEST") != "1" {
		t.Skip("needs its own Docker service")
	}
	d, err := Local()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for name, mode := range map[string]testutil.Mode{"token service": {}, "answers 403": {Denied: 403}, "password": {Basic: true}, "huge answers": {Noise: 3 << 20}} {
		t.Run(name, func(t *testing.T) {
			r := testutil.NewRegistry(t, "robot", secretToken)
			tag := strings.ReplaceAll(name, " ", "-")
			digest := r.Push(t, "team/"+tag, "1", nil)
			r.Set(mode)
			s := &saved{Login: Login{ID: "one", Registry: r.Host, Username: "robot", Token: secretToken}}
			image, typed := r.Host+"/team/"+tag+"@"+digest, r.Host+"/team/"+tag+":1"

			if _, e := d.Pull(t.Context(), image); !errors.Is(e, ErrImagePrivate) {
				t.Fatal("without a login:", e)
			}
			if _, _, e := d.Lookup(t.Context(), typed); !errors.Is(e, ErrImagePrivate) {
				t.Fatal("without a login:", e)
			}
			if got := r.Got(); len(got) != 0 {
				t.Fatal(got)
			}
			old := *s
			old.Token = "an-old-token"
			if e := d.Login(t.Context(), old.Login); e != ErrCredential {
				t.Fatal("old login:", e)
			}
			if _, e := d.With(&old).Pull(t.Context(), image); !errors.Is(e, ErrCredential) {
				t.Fatal("old login:", e)
			}
			if _, _, e := d.With(&old).Lookup(t.Context(), typed); !errors.Is(e, ErrCredential) || !slices.Equal(old.results, []string{"one refused", "one refused"}) {
				t.Fatal("old login:", e, old.results)
			}
			if e := d.Login(t.Context(), s.Login); e != nil {
				t.Fatal(e)
			}
			with := d.With(s)
			if got, _, e := with.Lookup(t.Context(), typed); e != nil || got != digest {
				t.Fatal(got, e)
			}
			id, e := with.Pull(t.Context(), image)
			if e != nil {
				t.Fatal(e)
			}
			if e = d.LocalImage(t.Context(), image, id); e != nil {
				t.Fatal(e)
			}
			r.Set(testutil.Mode{Basic: mode.Basic, NoAccess: true})
			s.results = nil
			if _, _, e = with.Lookup(t.Context(), typed); !errors.Is(e, ErrCredential) || !slices.Equal(s.results, []string{"one ok"}) {
				t.Fatal("no right to the image:", e, s.results)
			}
		})
	}

	// Neither a redirect to another host nor a look-alike gets the login.
	r, other := testutil.NewRegistry(t, "robot", secretToken), testutil.NewRegistry(t, "robot", secretToken)
	image := r.Host + "/team/shop@" + r.Push(t, "team/shop", "1", nil)
	other.Push(t, "team/shop", "1", nil)
	r.Set(testutil.Mode{Basic: true, Elsewhere: "http://" + strings.Replace(other.Host, "127.0.0.1", "localhost", 1)})
	s := &saved{Login: Login{ID: "one", Registry: r.Host, Username: "robot", Token: secretToken}}
	with := d.With(s)
	if _, e := with.Pull(t.Context(), image); e == nil {
		t.Fatal("the other registry gave a private image away")
	}
	if got := other.Got(); len(got) != 0 {
		t.Fatal("a redirect carried the login to", got)
	}
	asks := r.Asks()
	if _, e := with.Pull(t.Context(), strings.Replace(image, r.Host, other.Host, 1)); !errors.Is(e, ErrImagePrivate) || len(other.Got()) != 0 || r.Asks() != asks {
		t.Fatal("another port got the login:", e, other.Got())
	}

	// Docker keeps no login, and its log has no token.
	for _, root := range []string{"/root/.docker", "/var/lib/docker", "/var/run/docker", "/run/docker.log", "/etc/docker"} {
		err = filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			for _, text := range testutil.Encoded("robot", secretToken) {
				if strings.Contains(string(data), text) {
					t.Error("the token is in " + path)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
