// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package certificate reads a certificate that an operator brings, together
// with its private key. Nothing in an error or in a printed Pair comes from the
// key.
package certificate

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode"
)

// MaxInput is the largest key, certificate and chain together.
const MaxInput = 64 << 10

// Error is a reason the dashboard knows. Field is the text field to correct.
// It never holds a part of the input.
type Error struct{ Code, Field string }

func (e Error) Error() string {
	switch e.Code {
	case "key_mismatch":
		return "this key does not belong to this certificate"
	case "expired":
		return "the certificate is not valid today"
	case "chain_broken":
		return "the chain is incomplete or in the wrong order"
	case "key_protected":
		return "remove the password from the key first"
	}
	switch e.Field {
	case FieldKey:
		return "expected one private key as PEM text: RSA with 2048 to 4096 bits, or ECDSA P-256 or P-384"
	case FieldChain:
		return "expected the chain as PEM text"
	}
	return "expected a certificate for web servers as PEM text"
}

const (
	FieldKey         = "key"
	FieldCertificate = "certificate"
	FieldChain       = "chain"
)

// Input is what an operator enters, in three fields.
type Input struct{ Key, Certificate, Chain []byte }

// Clear removes the entered text from memory.
func (in Input) Clear() {
	clear(in.Key)
	clear(in.Certificate)
	clear(in.Chain)
}

// Format hides the text from every print and log.
func (Input) Format(f fmt.State, _ rune) { io.WriteString(f, "entered certificate") }

// MarshalJSON refuses, because nobody may save or send it.
func (Input) MarshalJSON() ([]byte, error) {
	return nil, errors.New("an entered certificate cannot be saved")
}

// Pair is a checked certificate with its key. The key is only reachable
// through Files. It prints and marshals without it.
type Pair struct {
	// Fingerprint is the SHA-256 of the certificate, in small hex digits.
	Fingerprint string
	Issuer      string
	// Covers are all names a web server could offer it for. That includes the
	// common name, which browsers ignore and Caddy does not.
	Covers              []string
	NotBefore, NotAfter time.Time
	// Trusted says that the chain ends at a root this server knows.
	Trusted bool

	leaf       *x509.Certificate
	chain, key []byte
}

func (p *Pair) String() string   { return "certificate " + p.Fingerprint }
func (p *Pair) GoString() string { return p.String() }
func (p *Pair) MarshalJSON() ([]byte, error) {
	return nil, errors.New("a private key is never written")
}
func (p *Pair) LogValue() slog.Value { return slog.StringValue(p.String()) }

// Files returns the certificate with its chain, and the key, as PEM text.
func (p *Pair) Files() (chain, key []byte) { return p.chain, p.key }

// Clear removes the key from memory. The other fields stay.
func (p *Pair) Clear() {
	if p != nil {
		clear(p.key)
		p.key = nil
	}
}

// Fits reports whether browsers accept the certificate for a name.
func (p *Pair) Fits(name string) bool { return p.leaf.VerifyHostname(name) == nil }

// Read checks everything that does not depend on the sites of this server. The
// system's roots are used when roots is nil.
func Read(in Input, now time.Time, roots *x509.CertPool) (*Pair, error) {
	if len(in.Key)+len(in.Certificate)+len(in.Chain) > MaxInput {
		return nil, Error{"invalid", FieldCertificate}
	}
	key, public, err := readKey(in.Key)
	if err != nil {
		return nil, err
	}
	p := &Pair{key: key}
	if err = p.read(in, public, now, roots); err != nil {
		p.Clear()
		return nil, err
	}
	return p, nil
}

// Saved reads what Files returned before. It was checked when it came in.
func Saved(chain, key []byte) (*Pair, error) {
	list, err := certificates(chain, FieldCertificate)
	if err != nil {
		return nil, err
	}
	normal, public, err := readKey(key)
	if err != nil {
		return nil, err
	}
	p := &Pair{key: normal}
	if !samePublic(public, list[0]) {
		p.Clear()
		return nil, Error{"key_mismatch", FieldKey}
	}
	p.describe(list)
	return p, nil
}

func (p *Pair) read(in Input, public any, now time.Time, roots *x509.CertPool) error {
	list, err := certificates(in.Certificate, FieldCertificate)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(in.Chain)) > 0 {
		more, err := certificates(in.Chain, FieldChain)
		if err != nil {
			return err
		}
		// Many providers offer one file with everything in it.
		if more[0].Equal(list[0]) {
			more = more[1:]
		}
		list = append(list, more...)
	}
	leaf := list[0]
	if !samePublic(public, leaf) {
		return Error{"key_mismatch", FieldKey}
	}
	if len(leaf.ExtKeyUsage)+len(leaf.UnknownExtKeyUsage) > 0 && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageAny) {
		return Error{"invalid", FieldCertificate}
	}
	if len(leaf.UnhandledCriticalExtensions) > 0 {
		return Error{"invalid", FieldCertificate}
	}
	// Caddy would offer the certificate for these too. No web server needs them.
	if len(leaf.EmailAddresses)+len(leaf.URIs) > 0 {
		return Error{"invalid", FieldCertificate}
	}
	for i, c := range list {
		if i > 0 && list[i-1].CheckSignatureFrom(c) != nil {
			return Error{"chain_broken", FieldChain}
		}
	}
	for _, c := range list {
		if now.Before(c.NotBefore) || now.After(c.NotAfter) {
			return Error{"expired", FieldCertificate}
		}
	}
	p.describe(list)
	for _, name := range p.Covers {
		// Caddy also matches a star in place of several labels.
		if strings.Contains(strings.TrimPrefix(name, "*."), "*") || strings.HasPrefix(name, "*.") && !strings.Contains(name[2:], ".") {
			return Error{"invalid", FieldCertificate}
		}
	}
	between := x509.NewCertPool()
	for _, c := range list[1:] {
		between.AddCert(c)
	}
	_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: between, CurrentTime: now})
	p.Trusted = err == nil
	return nil
}

func (p *Pair) describe(list []*x509.Certificate) {
	leaf := list[0]
	p.leaf, p.NotBefore, p.NotAfter = leaf, leaf.NotBefore.UTC(), leaf.NotAfter.UTC()
	p.Fingerprint = fmt.Sprintf("%x", sha256.Sum256(leaf.Raw))
	p.Issuer = issuer(leaf)
	names := slices.Clone(leaf.DNSNames)
	if cn := leaf.Subject.CommonName; cn != "" && !strings.ContainsFunc(cn, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		names = append(names, cn)
	}
	for _, ip := range leaf.IPAddresses {
		names = append(names, ip.String())
	}
	for i, n := range names {
		names[i] = strings.ToLower(n)
	}
	slices.Sort(names)
	p.Covers = slices.Compact(names)
	p.chain = nil
	for _, c := range list {
		p.chain = append(p.chain, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})...)
	}
}

// issuer is a short text for people. The certificate can hold anything here.
func issuer(c *x509.Certificate) string {
	name := c.Issuer.CommonName
	if len(c.Issuer.Organization) > 0 && c.Issuer.Organization[0] != "" {
		name = c.Issuer.Organization[0]
	}
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	if r := []rune(name); len(r) > 100 {
		name = string(r[:100])
	}
	return strings.TrimSpace(name)
}

// blocks reads all PEM blocks. The decoder skips a damaged one without a word,
// so count them. Text between them is common in exported files and has no use.
func blocks(data []byte) (list []*pem.Block, ok bool) {
	want := bytes.Count(data, []byte("-----BEGIN "))
	for len(list) <= want {
		var b *pem.Block
		if b, data = pem.Decode(data); b == nil {
			break
		}
		list = append(list, b)
	}
	return list, want > 0 && len(list) == want
}

func certificates(data []byte, field string) ([]*x509.Certificate, error) {
	list, ok := blocks(data)
	if !ok {
		return nil, Error{"invalid", field}
	}
	var out []*x509.Certificate
	for _, b := range list {
		if b.Type != "CERTIFICATE" {
			clear(b.Bytes) // It can be a key in the wrong field.
			return nil, Error{"invalid", field}
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			return nil, Error{"invalid", field}
		}
		out = append(out, c)
	}
	return out, nil
}

// readKey returns the key in one form, whatever tool wrote it.
func readKey(data []byte) (normal []byte, public any, err error) {
	bad := Error{"invalid", FieldKey}
	list, ok := blocks(data)
	defer func() {
		for _, b := range list {
			clear(b.Bytes)
		}
	}()
	if !ok {
		return nil, nil, bad
	}
	// OpenSSL writes the name of the curve in front of the key.
	if len(list) == 2 && list[0].Type == "EC PARAMETERS" {
		list = list[1:]
	}
	if len(list) != 1 {
		return nil, nil, bad
	}
	b := list[0]
	if b.Type == "ENCRYPTED PRIVATE KEY" || strings.Contains(b.Headers["Proc-Type"], "ENCRYPTED") {
		return nil, nil, Error{"key_protected", FieldKey}
	}
	var key any
	switch b.Type {
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(b.Bytes)
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(b.Bytes)
	case "EC PRIVATE KEY":
		key, err = x509.ParseECPrivateKey(b.Bytes)
	default:
		return nil, nil, bad
	}
	if err != nil {
		return nil, nil, bad
	}
	switch k := key.(type) {
	case *rsa.PrivateKey:
		if n := k.N.BitLen(); n < 2048 || n > 4096 || k.Validate() != nil {
			return nil, nil, bad
		}
		public = &k.PublicKey
	case *ecdsa.PrivateKey:
		if k.Curve != elliptic.P256() && k.Curve != elliptic.P384() {
			return nil, nil, bad
		}
		public = &k.PublicKey
	default:
		return nil, nil, bad
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, bad
	}
	defer clear(der)
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), public, nil
}

func samePublic(public any, c *x509.Certificate) bool {
	switch k := public.(type) {
	case *rsa.PublicKey:
		return k.Equal(c.PublicKey)
	case *ecdsa.PublicKey:
		return k.Equal(c.PublicKey)
	}
	return false
}
