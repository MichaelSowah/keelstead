// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// VerifyName checks a further name of a site as Verify checks the main one. It
// returns ErrCertificate while the name only waits for its certificate.
func (c Caddy) VerifyName(ctx context.Context, s site.Site, name string) error {
	for _, n := range s.Route.Redirecting() {
		if n == name {
			// No rule can cover a health path, so only the name redirects here.
			return certificateError(c.verifyRedirect(ctx, s, name, s.Health, "https://"+siteAddress(s, s.Domain)+s.Health, s.Route.Code))
		}
	}
	return certificateError(c.verifySite(ctx, s, name))
}

// VerifyRules checks one redirect. The others are written in the same way.
func (c Caddy) VerifyRules(ctx context.Context, s site.Site) error {
	if s.Route == nil || s.Route.Rules == nil || len(s.Route.Rules.Redirects) == 0 {
		return nil
	}
	r := s.Route.Rules.Redirects[0]
	return c.verifyRedirect(ctx, s, s.Domain, strings.TrimSuffix(r.From, "*"), r.To, r.Code)
}

func (c Caddy) verifyRedirect(ctx context.Context, s site.Site, name, path, location string, code int) error {
	resp, err := c.get(ctx, s, name, path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != code || resp.Header.Get("Location") != location {
		return errors.New("unexpected redirect")
	}
	return nil
}

// certificateError tells a missing certificate from a wrong answer. Caddy ends
// the handshake with an alert while it has none.
func certificateError(err error) error {
	var invalid *tls.CertificateVerificationError
	var remote *net.OpError
	if errors.As(err, &invalid) || errors.As(err, &remote) && remote.Op == "remote error" {
		return errors.Join(ErrCertificate, err)
	}
	return err
}
