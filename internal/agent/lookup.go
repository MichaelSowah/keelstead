// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"time"

	"github.com/keelstead/keelstead/internal/management"
)

type imageHost interface {
	ManagementImage(context.Context, string) (management.ImageLookup, error)
}

// loginHost knows the saved logins, never a token. ImageCredential and
// SiteCredential always name the registry, and the login only if one is saved.
type loginHost interface {
	ManagementCredentials(context.Context) (management.CredentialList, error)
	ImageCredential(ctx context.Context, image string) (management.CredentialUse, error)
	SiteCredential(ctx context.Context, environment string) (management.CredentialUse, error)
}

// lookupImage asks a registry what a tag means. It ends before the reply
// deadline of the control socket, and leaves connections free for the rest
// of the dashboard while a registry is slow.
func (a *authenticator) lookupImage(ctx context.Context, r management.Request) (management.Response, error) {
	var empty management.Response
	d := digest(r.Session)
	_, _, err := a.authenticated(ctx, d, true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	image, ok := management.LookupBody(r.Body)
	if !ok || r.Target != "" || r.Key != "" || r.Cursor != "" || r.Revision != nil || len(r.Password) != 0 {
		return a.deny(ctx, "invalid"), nil
	}
	host, ok := a.queue.host.(imageHost)
	if !ok {
		return empty, errors.New("image lookup unavailable")
	}
	defer a.lookups.Add(-1)
	if a.lookups.Add(1) > 2 {
		res := a.deny(ctx, "busy")
		res.Retry = 1
		return res, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	logins, private := a.queue.host.(loginHost)
	if private {
		use, err := logins.ImageCredential(ctx, image)
		if err != nil {
			return empty, err
		}
		if use.ID != "" {
			// Nothing leaves the server before this answer.
			if res, err := a.credentialRefusal(ctx, a.s.db); err != nil || res.Code != "" {
				return res, err
			}
		}
	}
	found, err := host.ManagementImage(ctx, image)
	if err != nil {
		res := a.deny(ctx, planError(err))
		if private && (res.Code == "image_private" || res.Code == "credential_refused") {
			if use, e := logins.ImageCredential(ctx, image); e == nil {
				res.Registry = use.Registry
				if use.ID != "" {
					res.Credential = &use
				}
			}
		}
		return res, nil
	}
	return management.Response{Code: "image_lookup", Image: &found}, nil
}
