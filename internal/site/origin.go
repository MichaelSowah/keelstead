// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// Origin is the approved URL and the exact address both the health check and
// Caddy must dial. A DNS change never silently retargets an active release.
type Origin struct{ URL, Address string }

const lookupTime = 5 * time.Second

// Digest names a version of a proxy without choices of its own.
func (o Origin) Digest(health string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(o.URL+"\n"+o.Address+"\n"+health)))
}

func ResolveOrigin(ctx context.Context, domain, raw string) (Origin, error) {
	origins, err := ResolveOrigins(ctx, domain, raw)
	if err != nil {
		return Origin{}, err
	}
	return origins[0], nil
}

// ResolveOrigins validates the entire answer before a caller can select a pin.
func ResolveOrigins(ctx context.Context, domain, raw string) ([]Origin, error) {
	return Lookup(nil).Resolve(ctx, domain, raw)
}

// Probe asks the approved address for the health path, the way Caddy will. It
// follows no redirect and reads no body. The certificate must fit the approved
// name, whatever name the request asks for.
func (o Origin) Probe(ctx context.Context, s Site) error {
	return Candidate{Origin: o}.ProbeForward(ctx, s)
}

func (c Candidate) ProbeForward(ctx context.Context, s Site) error {
	return Prober{}.Ask(ctx, c, s)
}

// Prober asks a service the way Caddy will. Only tests set its fields, so an
// address on the internet can lead to a server of theirs.
type Prober struct {
	Dial  func(ctx context.Context, network, address string) (net.Conn, error)
	Roots *x509.CertPool
}

func (p Prober) Ask(ctx context.Context, c Candidate, s Site) error {
	o := c.Origin
	if err := o.Validate(s.Domain); err != nil {
		return err
	}
	if p.Dial == nil {
		p.Dial = (&net.Dialer{}).DialContext
	}
	tr := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: p.Roots, MinVersion: tls.VersionTLS12}, MaxResponseHeaderBytes: 64 << 10, TLSHandshakeTimeout: 4 * time.Second,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return p.Dial(ctx, "tcp4", o.Address)
		}}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.URL+s.Health, nil)
	if err != nil {
		return err
	}
	s.markPreview(req)
	if c.Host != "" {
		// Many applications redirect to HTTPS unless they hear that the visitor
		// has it already.
		req.Header.Set("X-Forwarded-Proto", "https")
		// A form can be checked before it has a domain.
		if s.Domain != "" {
			req.Header.Set("X-Forwarded-Host", s.Domain)
		}
		if c.Host == SendsVisitor {
			req.Host = s.Domain
		}
	}
	res, err := client.Do(req)
	if err != nil {
		code := OriginUnreachable
		var certificate *tls.CertificateVerificationError
		if errors.As(err, &certificate) {
			code = OriginCertificate
		}
		return errors.Join(code, fmt.Errorf("upstream check: %w", err))
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return &StatusError{res.StatusCode, s.Health}
	}
	return nil
}
