// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package certificate

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/asn1"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/certificate/certtest"
)

func rsaKey(t *testing.T, bits int) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestRead(t *testing.T) {
	root := certtest.Authority(t, nil, "Root")
	middle := certtest.Authority(t, &root, "Middle")
	leaf := certtest.Leaf(t, &middle, "shop.example.org", "*.Shop.example.org")
	full := append(leaf.PEM(), middle.PEM()...)
	ec, err := x509.MarshalECPrivateKey(leaf.Private.(*ecdsa.PrivateKey))
	if err != nil {
		t.Fatal(err)
	}
	old := append([]byte("-----BEGIN EC PARAMETERS-----\nBggqhkjOPQMBBw==\n-----END EC PARAMETERS-----\n"),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: ec})...)
	for name, in := range map[string]Input{
		"three fields":       {leaf.Key(t), leaf.PEM(), middle.PEM()},
		"with the root":      {leaf.Key(t), leaf.PEM(), append(middle.PEM(), root.PEM()...)},
		"one file":           {leaf.Key(t), full, nil},
		"the file twice":     {leaf.Key(t), leaf.PEM(), full},
		"key of old OpenSSL": {old, full, []byte(" \n")},
		"windows lines":      {bytes.ReplaceAll(leaf.Key(t), []byte("\n"), []byte("\r\n")), full, nil},
		"text of an export":  {append([]byte("Bag Attributes\n  friendlyName: shop\n"), leaf.Key(t)...), full, nil},
	} {
		p, err := Read(in, time.Now(), root.Roots())
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !p.Trusted || p.Issuer != "Example Authority" || !p.Fits("a.shop.example.org") || p.Fits("example.org") || p.Fits("a.b.shop.example.org") ||
			!reflect.DeepEqual(p.Covers, []string{"*.shop.example.org", "shop.example.org"}) || !p.NotAfter.Equal(leaf.NotAfter) {
			t.Errorf("%s: %+v", name, *p)
		}
		again, err := Saved(p.Files())
		if err != nil || again.Fingerprint != p.Fingerprint || !again.Fits("shop.example.org") || !bytes.Equal(again.key, p.key) || !bytes.Equal(again.chain, p.chain) {
			t.Errorf("%s: saved: %v", name, err)
		}
	}
	// An authority that nobody knows is allowed. The operator gets a warning.
	p, err := Read(Input{leaf.Key(t), full, nil}, time.Now(), certtest.Authority(t, nil, "Other").Roots())
	if err != nil || p.Trusted {
		t.Fatal(err)
	}
	for _, k := range []certtest.Signed{
		certtest.Make(t, nil, rsaKey(t, 2048), func(c *x509.Certificate) { c.DNSNames = []string{"a.example.org"} }),
	} {
		if p, err := Read(Input{Key: k.Key(t), Certificate: k.PEM()}, time.Now(), nil); err != nil || p.Trusted {
			t.Fatal(err)
		}
	}
}

// Caddy offers a certificate for its common name too, although browsers do not
// accept that. So it counts as a name of another site.
func TestCoversMoreThanBrowsersAccept(t *testing.T) {
	c := certtest.Make(t, nil, nil, func(c *x509.Certificate) {
		c.Subject.CommonName, c.DNSNames, c.IPAddresses = "Bank.example.org", []string{"shop.example.org"}, []net.IP{net.IPv4(192, 0, 2, 1)}
	})
	p, err := Read(Input{Key: c.Key(t), Certificate: c.PEM()}, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Fits("bank.example.org") || !reflect.DeepEqual(p.Covers, []string{"192.0.2.1", "bank.example.org", "shop.example.org"}) {
		t.Fatal(p.Covers)
	}
	spaces := certtest.Make(t, nil, nil, func(c *x509.Certificate) {
		c.Subject.CommonName, c.DNSNames = "CloudFlare Origin Certificate", []string{"shop.example.org"}
	})
	if p, err = Read(Input{Key: spaces.Key(t), Certificate: spaces.PEM()}, time.Now(), nil); err != nil || len(p.Covers) != 1 {
		t.Fatal(p, err)
	}
}

func TestDamagedAndWrong(t *testing.T) {
	root := certtest.Authority(t, nil, "Root")
	middle := certtest.Authority(t, &root, "Middle")
	other := certtest.Authority(t, nil, "Other")
	leaf := certtest.Leaf(t, &middle, "shop.example.org")
	key, cert, chain := leaf.Key(t), leaf.PEM(), middle.PEM()
	edited := func(edit func(*x509.Certificate)) Input {
		c := certtest.Make(t, &middle, nil, func(c *x509.Certificate) { c.DNSNames = []string{"shop.example.org"}; edit(c) })
		return Input{c.Key(t), c.PEM(), chain}
	}
	block := func(kind string, der []byte) []byte {
		return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
	}
	marshal := func(k any) []byte {
		der, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			t.Fatal(err)
		}
		return block("PRIVATE KEY", der)
	}
	_, edwards, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p521, err := ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	broken := rsaKey(t, 2048)
	wrongRSA := *broken
	wrongRSA.Primes = []*big.Int{broken.Primes[0], new(big.Int).Add(broken.Primes[1], big.NewInt(2))}
	halfRSA := block("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(broken)[:600])
	large := rsa.PublicKey{N: new(big.Int).Lsh(big.NewInt(1), 4200), E: 65537}
	huge, err := asn1.Marshal(struct {
		Version             int
		N                   *big.Int
		E                   int
		D, P, Q, DP, DQ, QI *big.Int
	}{0, large.N, large.E, big.NewInt(3), big.NewInt(3), big.NewInt(5), big.NewInt(1), big.NewInt(1), big.NewInt(1)})
	if err != nil {
		t.Fatal(err)
	}
	expiredMiddle := certtest.Make(t, &root, nil, func(c *x509.Certificate) {
		c.IsCA, c.KeyUsage, c.NotBefore, c.NotAfter = true, x509.KeyUsageCertSign, c.NotBefore.AddDate(-2, 0, 0), c.NotBefore.AddDate(-1, 0, 0)
	})
	underExpired := certtest.Leaf(t, &expiredMiddle, "shop.example.org")
	notAuthority := certtest.Leaf(t, &root, "middle.example.org")
	underLeaf := certtest.Make(t, &notAuthority, nil, func(c *x509.Certificate) { c.DNSNames = []string{"shop.example.org"} })
	flipped := bytes.Clone(leaf.Raw)
	flipped[len(flipped)-3] ^= 1
	cases := []struct {
		name  string
		in    Input
		code  string
		field string
	}{
		{"nothing at all", Input{}, "invalid", FieldKey},
		{"no key", Input{nil, cert, chain}, "invalid", FieldKey},
		{"no certificate", Input{key, nil, chain}, "invalid", FieldCertificate},
		{"key that is text", Input{[]byte("secret"), cert, chain}, "invalid", FieldKey},
		{"cut off key", Input{key[:len(key)/2], cert, chain}, "invalid", FieldKey},
		{"key with a damaged letter", Input{bytes.Replace(key, []byte("M"), []byte("*"), 1), cert, chain}, "invalid", FieldKey},
		{"half of the data of a key", Input{halfRSA, cert, chain}, "invalid", FieldKey},
		{"two keys", Input{append(bytes.Clone(key), key...), cert, chain}, "invalid", FieldKey},
		{"certificate in place of the key", Input{cert, cert, chain}, "invalid", FieldKey},
		{"public key in place of the key", Input{block("PUBLIC KEY", leaf.RawSubjectPublicKeyInfo), cert, chain}, "invalid", FieldKey},
		{"key with a password", Input{block("ENCRYPTED PRIVATE KEY", []byte("x")), cert, chain}, "key_protected", FieldKey},
		{"old key with a password", Input{[]byte("-----BEGIN RSA PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-256-CBC,00\n\nAAAA\n-----END RSA PRIVATE KEY-----\n"), cert, chain}, "key_protected", FieldKey},
		{"Ed25519", Input{marshal(edwards), cert, chain}, "invalid", FieldKey},
		{"P-521", Input{marshal(p521), cert, chain}, "invalid", FieldKey},
		{"RSA over 4096 bits", Input{block("RSA PRIVATE KEY", huge), cert, chain}, "invalid", FieldKey},
		{"RSA with a wrong prime", Input{block("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(&wrongRSA)), cert, chain}, "invalid", FieldKey},
		{"SSH key", Input{block("OPENSSH PRIVATE KEY", []byte("openssh-key-v1")), cert, chain}, "invalid", FieldKey},
		{"key of another certificate", Input{other.Key(t), cert, chain}, "key_mismatch", FieldKey},
		{"certificates in the wrong fields", Input{key, chain, cert}, "key_mismatch", FieldKey},
		{"binary certificate", Input{key, leaf.Raw, chain}, "invalid", FieldCertificate},
		{"cut off certificate", Input{key, cert[:len(cert)-40], chain}, "invalid", FieldCertificate},
		{"damaged second certificate", Input{key, append(bytes.Clone(cert), chain[:len(chain)/2]...), nil}, "invalid", FieldCertificate},
		{"key in the certificate field", Input{key, append(bytes.Clone(cert), key...), chain}, "invalid", FieldCertificate},
		{"request in place of the certificate", Input{key, block("CERTIFICATE REQUEST", []byte{1}), chain}, "invalid", FieldCertificate},
		{"changed certificate", Input{key, block("CERTIFICATE", flipped), chain}, "chain_broken", FieldChain},
		{"chain that is text", Input{key, cert, []byte("see attachment")}, "invalid", FieldChain},
		{"chain of another authority", Input{key, cert, other.PEM()}, "chain_broken", FieldChain},
		{"chain in the wrong order", Input{key, cert, append(root.PEM(), chain...)}, "chain_broken", FieldChain},
		{"gap in the chain", Input{key, cert, root.PEM()}, "chain_broken", FieldChain},
		{"chain with something else at the end", Input{key, cert, append(bytes.Clone(chain), other.PEM()...)}, "chain_broken", FieldChain},
		{"signed by one that may not", Input{underLeaf.Key(t), underLeaf.PEM(), notAuthority.PEM()}, "chain_broken", FieldChain},
		{"expired", edited(func(c *x509.Certificate) { c.NotAfter = c.NotBefore.Add(time.Minute) }), "expired", FieldCertificate},
		{"not valid yet", edited(func(c *x509.Certificate) { c.NotBefore = time.Now().Add(time.Hour) }), "expired", FieldCertificate},
		{"expired in the middle", Input{underExpired.Key(t), underExpired.PEM(), expiredMiddle.PEM()}, "expired", FieldCertificate},
		{"for mail only", edited(func(c *x509.Certificate) { c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection} }), "invalid", FieldCertificate},
		{"for every name", edited(func(c *x509.Certificate) { c.DNSNames = append(c.DNSNames, "*") }), "invalid", FieldCertificate},
		{"two stars", edited(func(c *x509.Certificate) { c.DNSNames = append(c.DNSNames, "*.*.org") }), "invalid", FieldCertificate},
		{"whole ending", edited(func(c *x509.Certificate) { c.DNSNames = append(c.DNSNames, "*.org") }), "invalid", FieldCertificate},
		// Caddy also offers a certificate for these, and nobody would see them.
		{"with an e-mail address", edited(func(c *x509.Certificate) { c.EmailAddresses = []string{"near.example.org"} }), "invalid", FieldCertificate},
		{"with a URI", edited(func(c *x509.Certificate) { c.URIs = []*url.URL{{Scheme: "https", Host: "near.example.org"}} }), "invalid", FieldCertificate},
		{"too large", Input{key, cert, bytes.Repeat([]byte("\n"), MaxInput)}, "invalid", FieldCertificate},
	}
	if len(cases) < 30 {
		t.Fatal(len(cases))
	}
	for _, c := range cases {
		p, err := Read(c.in, time.Now(), root.Roots())
		var e Error
		if p != nil || !errors.As(err, &e) || e.Code != c.code || e.Field != c.field {
			t.Errorf("%s: %+v %#v", c.name, p, err)
			continue
		}
		if text := err.Error() + fmt.Sprintf("%+v", err); leaks(text, c.in.Key) {
			t.Errorf("%s: the error shows the key", c.name)
		}
	}
}

func leaks(text string, key []byte) bool {
	for line := range strings.Lines(string(key)) {
		if line = strings.TrimSpace(line); len(line) > 12 && !strings.HasPrefix(line, "-----") && strings.Contains(text, line) {
			return true
		}
	}
	return false
}

func TestPairNeverShowsTheKey(t *testing.T) {
	c := certtest.Leaf(t, nil, "shop.example.org")
	in := Input{Key: c.Key(t), Certificate: c.PEM()}
	p, err := Read(in, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(p); err == nil {
		t.Fatal("marshalled")
	}
	if _, err := json.Marshal(struct{ P *Pair }{p}); err == nil || leaks(err.Error(), in.Key) {
		t.Fatal(err)
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		if text := fmt.Sprintf(format, p); leaks(text, in.Key) || !strings.Contains(text, p.Fingerprint) {
			t.Fatal(format, text)
		}
	}
	_, key := p.Files()
	p.Clear()
	in.Clear()
	if bytes.ContainsFunc(key, func(r rune) bool { return r != 0 }) || p.key != nil || bytes.Contains(in.Key, []byte("BEGIN")) {
		t.Fatal("the key is still in memory")
	}
}
