// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/testutil"
)

// saved is a login for one registry, as the inventory keeps it.
type saved struct {
	Login
	err     error
	results []string
}

func (s *saved) For(_ context.Context, repository string) (Login, error) {
	if s.Registry == "" || !strings.HasPrefix(repository, s.Registry+"/") {
		return Login{}, s.err
	}
	return s.Login, s.err
}
func (s *saved) Checked(_ context.Context, id string, works bool) {
	s.results = append(s.results, id+map[bool]string{true: " ok", false: " refused"}[works])
}

const secretToken = "ghp_a-private-token"

func privateRegistry(t *testing.T, name string) (*testutil.Registry, *testutil.Docker, *saved, func() *Docker) {
	t.Helper()
	r := testutil.NewRegistry(t, "robot", secretToken)
	fake := testutil.NewDocker(t, map[string]*testutil.Registry{name: r})
	s := &saved{Login: Login{ID: "one", Registry: name, Username: "robot", Token: secretToken}}
	return r, fake, s, func() *Docker {
		d, err := Open(fake.URL)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d.With(s)
	}
}

// TestCredential covers who gets the login, and what a refusal is called.
func TestCredential(t *testing.T) {
	r, fake, s, open := privateRegistry(t, "ghcr.io")
	digest := r.Push(t, "team/shop", "1", nil)
	d, image := open(), "ghcr.io/team/shop@"+digest
	for name, tc := range map[string]struct {
		token  string
		mode   testutil.Mode
		want   error
		result []string
	}{
		"accepted":                 {secretToken, testutil.Mode{}, nil, []string{"one ok"}},
		"accepted without a token": {secretToken, testutil.Mode{Basic: true}, nil, []string{"one ok"}},
		"expired":                  {"old", testutil.Mode{}, ErrCredential, []string{"one refused"}},
		"expired, answered 403":    {"old", testutil.Mode{Denied: 403}, ErrCredential, []string{"one refused"}},
		"expired, huge answer":     {"old", testutil.Mode{Noise: 3 << 20}, ErrCredential, []string{"one refused"}},
		// The login works. It has no right to this image.
		"not this image": {secretToken, testutil.Mode{NoAccess: true}, ErrCredential, []string{"one ok"}},
	} {
		t.Run(name, func(t *testing.T) {
			r.Set(tc.mode)
			defer r.Set(testutil.Mode{})
			s.Token, s.results = tc.token, nil
			fake.Forget()
			fake.Sent()
			got, _, err := d.Lookup(t.Context(), "ghcr.io/team/shop:1")
			if !errors.Is(err, tc.want) || tc.want == nil && got != digest {
				t.Fatal(got, err)
			}
			if !slices.Equal(s.results, tc.result) {
				t.Fatal(s.results)
			}
			s.results = nil
			id, e := d.Pull(t.Context(), image)
			if !errors.Is(e, tc.want) || tc.want == nil && id != digest || tc.want != nil && !errors.Is(e, ErrImagePull) {
				t.Fatal(id, e)
			}
			if !slices.Equal(s.results, tc.result) {
				t.Fatal(s.results)
			}
			for _, sent := range fake.Sent() {
				if sent.Server != "ghcr.io" || sent.Username != "robot" || sent.Password != tc.token {
					t.Fatal("wrong login for", sent.Server)
				}
			}
			for _, failure := range []error{err, e} {
				if failure != nil && (strings.Contains(failure.Error(), tc.token) || strings.Contains(failure.Error(), "test registry")) {
					t.Fatal("repeats the token or the registry", failure)
				}
			}
		})
	}
}

// Without a login a private image says so, and a registry that is away is
// never taken for a refusal.
func TestCredentialMissing(t *testing.T) {
	r, fake, s, open := privateRegistry(t, "ghcr.io")
	image := "ghcr.io/team/shop@" + r.Push(t, "team/shop", "1", nil)
	s.Registry = "ghcr.io.example"
	d := open()
	if _, err := d.Pull(t.Context(), image); !errors.Is(err, ErrImagePrivate) || !errors.Is(err, ErrImagePull) {
		t.Fatal(err)
	}
	if _, _, err := d.Lookup(t.Context(), "ghcr.io/team/shop:1"); !errors.Is(err, ErrImagePrivate) {
		t.Fatal(err)
	}
	if sent := fake.Sent(); len(sent) != 0 || len(s.results) != 0 {
		t.Fatal("a login for another registry was used", len(sent), s.results)
	}
	r.Set(testutil.Mode{Public: true})
	if _, err := d.Pull(t.Context(), image); err != nil {
		t.Fatal(err)
	}
	gone := "quay.io/team/shop@" + strings.TrimPrefix(image, "ghcr.io/team/shop@")
	s.Registry = "quay.io"
	if _, err := d.Pull(t.Context(), gone); !errors.Is(err, ErrImagePull) || errors.Is(err, ErrCredential) || errors.Is(err, ErrImagePrivate) || len(s.results) != 0 {
		t.Fatal(err, s.results)
	}
	// A saved login that cannot be read must not become a public request.
	asked := r.Asks()
	s.err = errors.New("inventory unavailable")
	if _, err := d.Pull(t.Context(), image); err == nil {
		t.Fatal("pulled without its login")
	}
	if _, _, err := d.Lookup(t.Context(), "ghcr.io/team/shop:1"); err == nil || r.Asks() != asked {
		t.Fatal("asked without its login", err)
	}
}

// Docker Hub answers to several names, and Docker wants its old login address.
func TestCredentialDockerHub(t *testing.T) {
	r, fake, s, open := privateRegistry(t, "docker.io")
	digest := r.Push(t, "team/shop", "1", nil)
	d := open()
	if _, err := d.Pull(t.Context(), "docker.io/team/shop@"+digest); err != nil {
		t.Fatal(err)
	}
	if got, _, err := d.Lookup(t.Context(), "team/shop:1"); err != nil || got != digest {
		t.Fatal(got, err)
	}
	if err := d.Login(t.Context(), s.Login); err != nil {
		t.Fatal(err)
	}
	sent := fake.Sent()
	if len(sent) != 3 {
		t.Fatal(len(sent))
	}
	for _, v := range sent {
		if v.Server != "https://index.docker.io/v1/" {
			t.Fatal(v.Server)
		}
	}
}

func TestLogin(t *testing.T) {
	r, fake, s, open := privateRegistry(t, "registry.example:5000")
	d := open()
	for name, tc := range map[string]struct {
		token string
		mode  testutil.Mode
		bad   bool
		want  error
	}{
		"right":                  {secretToken, testutil.Mode{}, false, nil},
		"right, plain password":  {secretToken, testutil.Mode{Basic: true}, false, nil},
		"wrong":                  {"old", testutil.Mode{}, false, ErrCredential},
		"wrong, answered 403":    {"old", testutil.Mode{Denied: 403}, false, ErrCredential},
		"wrong, Docker says 500": {"old", testutil.Mode{}, true, ErrCredential},
		"wrong, huge answer":     {"old", testutil.Mode{Noise: 3 << 20}, false, ErrCredential},
	} {
		t.Run(name, func(t *testing.T) {
			r.Set(tc.mode)
			fake.BadLogin = tc.bad
			defer func() { fake.BadLogin = false; r.Set(testutil.Mode{}) }()
			l := s.Login
			l.Token = tc.token
			if err := d.Login(t.Context(), l); err != tc.want {
				t.Fatal(err)
			}
		})
	}
	if len(s.results) != 0 {
		t.Fatal("a check before saving is not a use", s.results)
	}
	other := s.Login
	other.Registry = "registry.example"
	if err := d.Login(t.Context(), other); err != ErrRegistry {
		t.Fatal(err)
	}
	r.Set(testutil.Mode{Delay: time.Minute})
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := d.Login(ctx, s.Login); err != ErrRegistry {
		t.Fatal(err)
	}
}

func TestRefusalText(t *testing.T) {
	for text, want := range map[string]bool{
		`Get "https://ghcr.io/v2/": denied: denied`:                                         true,
		`login attempt to https://r.example/v2/ failed with status: 401 Unauthorized`:       true,
		`Head "http://r.example/v2/a/manifests/1": no basic auth credentials`:               true,
		`unauthorized: incorrect username or password`:                                      true,
		`unexpected status from HEAD request to http://r/v2/a/manifests/1: 403 Forbidden`:   true,
		`dial unix /var/run/docker.sock: connect: permission denied`:                        false,
		`dial tcp 10.0.0.1:443: connect: connection refused`:                                false,
		`unexpected status from HEAD request to http://r/v2/a/manifests/1: 503 Unavailable`: false,
		`toomanyrequests: You have reached your unauthenticated pull rate limit`:            false,
		`failed with status: 429 Too Many Requests`:                                         false,
	} {
		if got := refused(errors.New("Error response from daemon: " + text)); got != want {
			t.Errorf("%v for %s", got, text)
		}
	}
}
