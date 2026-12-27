// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/authconfig"
	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"
)

// ErrCredential means the registry refused the saved login, or the login has
// no right to this image. The registry's own words are never repeated.
var ErrCredential = errors.New("the registry refused the saved credential")

// Login is a user name and token for one registry.
type Login struct{ ID, Registry, Username, Token string }

// Logins finds the saved login for a repository. No ID means that none is
// saved. Checked learns after each use whether the login itself still works.
type Logins interface {
	For(ctx context.Context, repository string) (Login, error)
	Checked(ctx context.Context, id string, works bool)
}

// DockerHub is how an image names Docker's own registry.
const DockerHub = "docker.io"

// server is the address Docker compares with the registry it asks. It sends
// the login only if both are the same, and never writes it to a file.
func (l Login) server() string {
	if l.Registry == DockerHub {
		return "https://index.docker.io/v1/"
	}
	return l.Registry
}

func (l Login) header() (string, error) {
	if l.ID == "" {
		return "", nil
	}
	return authconfig.Encode(registry.AuthConfig{Username: l.Username, Password: l.Token, ServerAddress: l.server()})
}

// With makes lookups and downloads use saved logins.
func (d *Docker) With(l Logins) *Docker { return &Docker{d.api, l} }

// login fails instead of asking without a login that exists and is unreadable.
func (d *Docker) login(ctx context.Context, repository string) (l Login, header string, err error) {
	if d.logins == nil {
		return
	}
	if l, err = d.logins.For(ctx, repository); err == nil {
		header, err = l.header()
	}
	if err != nil {
		err = errors.New("the saved credential for this image cannot be read")
	}
	return
}

// Login only asks the registry whether it knows this user name and token.
func (d *Docker) Login(ctx context.Context, l Login) error {
	_, err := d.api.RegistryLogin(ctx, client.RegistryLoginOptions{Username: l.Username, Password: l.Token, ServerAddress: l.server()})
	switch {
	case err == nil:
		return nil
	case refused(err):
		return ErrCredential
	}
	return ErrRegistry
}

// used notes what a registry thought of the login. After a refusal only a
// login of its own can tell an expired token from a missing right.
func (d *Docker) used(ctx context.Context, l Login, denied bool) {
	if l.ID == "" {
		return
	}
	works := !denied
	if denied {
		check, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		switch d.Login(check, l) {
		case nil:
			works = true
		case ErrRegistry:
			return
		}
	}
	d.logins.Checked(ctx, l.ID, works)
}

// denial names the refusal of an image, with or without a saved login.
func (l Login) denial() error {
	if l.ID == "" {
		return ErrImagePrivate
	}
	return ErrCredential
}

// Docker reports many refusals of a registry as its own failure, with the
// reason only in the text. A socket's "permission denied" is none of them.
var refusal = regexp.MustCompile(`(?:^|: )(?:unauthorized|denied|authentication required)(?::|$)|(?:status|status code): 40[13]\b|unexpected status from \w+ request to \S+: 40[13]\b|no basic auth credentials`)

func refused(err error) bool {
	if errdefs.IsUnauthorized(err) || errdefs.IsPermissionDenied(err) {
		return true
	}
	return err != nil && refusal.MatchString(strings.TrimPrefix(err.Error(), "Error response from daemon: "))
}
