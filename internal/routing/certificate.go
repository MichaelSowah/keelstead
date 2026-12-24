// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"os"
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
	var roots *x509.CertPool // nil: the system's public roots
	if s.Mode == "local" {
		pem, err := os.ReadFile(c.ca)
		roots = x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(pem) {
			return Certificate{Status: "unknown"}
		}
	}
	// Verification happens below, so an invalid chain can still be described.
	dialer := tls.Dialer{Config: &tls.Config{ServerName: s.Domain, MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}}
	conn, err := dialer.DialContext(ctx, "tcp", c.listener(s))
	if err != nil {
		return Certificate{Status: "unknown"}
	}
	defer conn.Close()
	chain := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(chain) == 0 {
		return Certificate{Status: "unknown"}
	}
	return describe(chain, s.Domain, roots, time.Now())
}

func describe(chain []*x509.Certificate, domain string, roots *x509.CertPool, now time.Time) Certificate {
	leaf := chain[0]
	out := Certificate{Status: "issued", Issuer: "other", NotAfter: leaf.NotAfter}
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
