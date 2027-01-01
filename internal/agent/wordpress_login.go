// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/base64"
	"errors"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/wordpress"
)

type wordpressLoginHost interface {
	// ManagementWordPressLogin allows one login to a running WordPress. Browser is
	// the digest of what that browser keeps, and empty for a private address. No
	// administrator is the one that the site was made with.
	ManagementWordPressLogin(ctx context.Context, site, administrator, browser string) (string, error)
}

// wordpressLogin gives this session a pass for wp-admin. As for a private
// preview, the browser made its own secret and showed the page only the digest.
func (a *authenticator) wordpressLogin(ctx context.Context, r management.Request, id string) (management.Response, error) {
	var empty management.Response
	actor, _, err := a.authenticated(ctx, digest(r.Session), true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(r.Challenge)
	if err != nil || r.Challenge != "" && len(raw) != 32 || !backup.ValidID(r.Target) || r.User != "" && !wordpress.LoginName(r.User) || r.Key != "" || r.Cursor != "" || r.Revision != nil || len(r.Password) != 0 {
		return a.deny(ctx, "invalid"), nil
	}
	host, ok := a.queue.host.(wordpressLoginHost)
	if !ok {
		return empty, errors.New("WordPress unavailable")
	}
	pass, err := host.ManagementWordPressLogin(ctx, r.Target, r.User, r.Challenge)
	if err != nil {
		return a.deny(ctx, planError(err)), nil
	}
	if _, err = a.s.db.ExecContext(ctx, "INSERT INTO audit(actor,event,target,request,outcome) VALUES(?,'wordpress.login',?,?,'success')", actor, r.Target, id); err != nil {
		return empty, err
	}
	return management.Response{Code: management.WordPressLogin, Pass: pass}, nil
}
