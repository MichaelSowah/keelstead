// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

type issued struct {
	der []byte
	key *ecdsa.PrivateKey
}

func issue(t *testing.T, tmpl *x509.Certificate, parent *issued) issued {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl.SerialNumber = big.NewInt(time.Now().UnixNano())
	signer, parentCert := key, tmpl
	if parent != nil {
		signer = parent.key
		if parentCert, err = x509.ParseCertificate(parent.der); err != nil {
			t.Fatal(err)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parentCert, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	return issued{der, key}
}

// serve presents leaf and its CA on a local listener and returns its address.
func serve(t *testing.T, leaf, ca issued) string {
	t.Helper()
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leaf.der, ca.der}, PrivateKey: leaf.key}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.(*tls.Conn).Handshake()
			c.Close()
		}
	}()
	return l.Addr().String()
}

func TestCertificateStatus(t *testing.T) {
	now := time.Now()
	ca := issue(t, &x509.Certificate{Subject: pkix.Name{CommonName: "Fixture Local Authority"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour * 365)}, nil)
	path := filepath.Join(t.TempDir(), "root.crt")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.der}), 0600); err != nil {
		t.Fatal(err)
	}
	leaf := func(name string, from, until time.Duration) issued {
		return issue(t, &x509.Certificate{Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			KeyUsage: x509.KeyUsageDigitalSignature, NotBefore: now.Add(from), NotAfter: now.Add(until)}, &ca)
	}
	day := 24 * time.Hour
	s := site.Site{Spec: site.Spec{Domain: "one.test"}, Mode: "local"}
	if a, b := (Caddy{}).listener(s), (Caddy{}).listener(site.Site{Mode: "local", Private: true}); a != "127.0.0.1:8443" || b != "127.0.0.1:9443" {
		t.Fatal(a, b)
	}
	for _, tc := range []struct {
		name string
		cert issued
		want string
	}{
		{"issued", leaf("one.test", -time.Hour, 90*day), "issued"},
		{"expiring", leaf("one.test", -80*day, 10*day), "expiring"},
		{"expired", leaf("one.test", -91*day, -time.Hour), "invalid"},
		{"other name", leaf("two.test", -time.Hour, 90*day), "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Caddy{ca: path, certAddress: serve(t, tc.cert, ca)}
			got := c.Certificate(t.Context(), s)
			parsed, _ := x509.ParseCertificate(tc.cert.der)
			if got.Status != tc.want || got.Issuer != "local" || !got.NotAfter.Equal(parsed.NotAfter) {
				t.Fatal(got)
			}
		})
	}
	// Nothing listening, an unreadable local CA or an expired budget: unknown.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	l.Close()
	for _, c := range []Caddy{{ca: path, certAddress: closed}, {ca: filepath.Join(t.TempDir(), "missing"), certAddress: closed}} {
		if got := c.Certificate(t.Context(), s); got != (Certificate{Status: "unknown"}) {
			t.Fatal(got)
		}
	}
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if got := (Caddy{ca: path, certAddress: silent.Addr().String()}).Certificate(ctx, s); got.Status != "unknown" || time.Since(start) > 2*time.Second {
		t.Fatal(got)
	}
}

func TestCertificateIssuers(t *testing.T) {
	now := time.Now()
	for org, want := range map[string]string{"Let's Encrypt": "letsencrypt", "ZeroSSL": "zerossl", "Example CA": "other"} {
		cert := &x509.Certificate{Issuer: pkix.Name{Organization: []string{org}}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
		// Public roots cannot vouch for a fixture, so the status is invalid.
		if got := describe([]*x509.Certificate{cert}, "one.example", nil, now); got.Issuer != want || got.Status != "invalid" {
			t.Fatal(org, got)
		}
	}
}
