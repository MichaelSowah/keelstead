// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"

	"golang.org/x/crypto/bcrypt"

	"github.com/keelstead/keelstead/internal/management"
)

// visitorCost makes one comparison take about 0.05 s. A higher one would slow
// down every page of a protected site, because a browser sends the password with
// each request and Caddy compares it each time.
const visitorCost = 10

// hashPasswords keeps the hash of each new password of a visitor. The password
// itself ends with this request.
func hashPasswords(list []management.VisitorPassword) (out []management.VisitorLogin, err error) {
	for _, p := range list {
		hash, err := bcrypt.GenerateFromPassword([]byte(p.Password), visitorCost)
		if err != nil {
			return nil, err
		}
		out = append(out, management.VisitorLogin{Name: p.Name, Hash: hash})
	}
	return out, nil
}

type protectionHost interface {
	ManagementProtection(context.Context, string) (management.ProtectionState, error)
	ManagementCloudflare(context.Context) (management.CloudflareState, error)
	ManagementCache(context.Context, string) (management.CacheState, error)
}

// protectionRead reads the rules on visitors of a site, its cache policy, or the
// networks of Cloudflare. The caller has checked the session and checks it again after.
func (a *authenticator) protectionRead(ctx context.Context, r management.Request) (res management.Response, err error) {
	host, ok := a.queue.host.(protectionHost)
	if !ok {
		return res, errors.New("protection unavailable")
	}
	if r.Action == management.CloudflareRead {
		var state management.CloudflareState
		state, err = host.ManagementCloudflare(ctx)
		res.Cloudflare = &state
		return res, err
	}
	if r.Action == management.CacheRead {
		var state management.CacheState
		state, err = host.ManagementCache(ctx, r.Target)
		res.Cache = &state
		return res, err
	}
	var state management.ProtectionState
	state, err = host.ManagementProtection(ctx, r.Target)
	res.Protection = &state
	return res, err
}
