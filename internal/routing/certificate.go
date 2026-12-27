// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"context"
	"crypto/x509"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

// Certificate is what local Caddy presents for a site's domain. Status is
// "issued", "expiring", "invalid" or "unknown"; Issuer is "letsencrypt",
// "zerossl", "local", "other" or empty when nothing was read.
type Certificate struct {
	Status, Issuer string
	NotAfter       time.Time
	// Fingerprint is the SHA-256 of the certificate, in small hex digits.
	Fingerprint string
}

// listener is where local Caddy presents this site's certificate.
func (c Caddy) listener(s site.Site) string {
	switch {
	case c.certAddress != "":
		return c.certAddress
	case s.Private:
		return managementAddress
	case s.Mode == "local":
		return "127.0.0.1:8443"
	}
	return "127.0.0.1:443"
}

// Certificate completes only a TLS handshake with local Caddy, as a browser
// would, and verifies the presented chain itself: no request reaches the
// application. Any failure to connect in time reports "unknown".
func (c Caddy) Certificate(ctx context.Context, s site.Site) Certificate {
	out := c.NameCertificate(ctx, s, s.Domain)
	if out.Status == "waiting" {
		return Certificate{Status: "unknown"}
	}
	return out
}

func describe(chain []*x509.Certificate, domain string, roots *x509.CertPool, now time.Time) Certificate {
	leaf := chain[0]
	out := Certificate{Status: "issued", Issuer: "other", NotAfter: leaf.NotAfter, Fingerprint: fingerprint(leaf)}
	switch {
	case roots != nil:
		out.Issuer = "local"
	case slices.Contains(leaf.Issuer.Organization, "Let's Encrypt"):
		out.Issuer = "letsencrypt"
	case slices.Contains(leaf.Issuer.Organization, "ZeroSSL"):
		out.Issuer = "zerossl"
	}
	intermediates := x509.NewCertPool()
	for _, c := range chain[1:] {
		intermediates.AddCert(c)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: domain, Roots: roots, Intermediates: intermediates, CurrentTime: now}); err != nil {
		out.Status = "invalid"
		return out
	}
	// Caddy renews with a third of the lifetime left. Half of that remaining
	// means renewal is failing, for 90-day public and 12-hour local alike.
	if leaf.NotAfter.Sub(now) < leaf.NotAfter.Sub(leaf.NotBefore)/6 {
		out.Status = "expiring"
	}
	return out
}
