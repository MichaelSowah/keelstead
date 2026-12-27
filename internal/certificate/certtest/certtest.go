// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package certtest makes certificates for tests. Nothing else imports it.
package certtest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

// Signed is a certificate with its key, and what signed it.
type Signed struct {
	*x509.Certificate
	Private crypto.Signer
}

func (s Signed) PEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Raw})
}

func (s Signed) Key(t testing.TB) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(s.Private)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

// Roots knows this certificate only.
func (s Signed) Roots() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate)
	return pool
}

func NewKey(t testing.TB) crypto.Signer {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// Make signs a template that edit can change. Without by it signs itself.
func Make(t testing.TB, by *Signed, key crypto.Signer, edit func(*x509.Certificate)) Signed {
	t.Helper()
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	c := &x509.Certificate{SerialNumber: serial, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(0, 0, 90),
		Subject: pkix.Name{Organization: []string{"Example Authority"}}, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature}
	if edit != nil {
		edit(c)
	}
	if key == nil {
		key = NewKey(t)
	}
	parent, signer := c, key
	if by != nil {
		parent, signer = by.Certificate, by.Private
	}
	der, err := x509.CreateCertificate(rand.Reader, c, parent, key.Public(), signer)
	if err != nil {
		t.Fatal(err)
	}
	made, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return Signed{made, key}
}

// Authority is a certificate that signs others.
func Authority(t testing.TB, by *Signed, name string) Signed {
	return Make(t, by, nil, func(c *x509.Certificate) {
		c.IsCA, c.KeyUsage, c.Subject.CommonName = true, x509.KeyUsageCertSign, name
		c.NotAfter = c.NotBefore.AddDate(5, 0, 0)
	})
}

// Leaf is a certificate for web servers.
func Leaf(t testing.TB, by *Signed, names ...string) Signed {
	return Make(t, by, nil, func(c *x509.Certificate) {
		c.DNSNames, c.ExtKeyUsage = names, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	})
}
