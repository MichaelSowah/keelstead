// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"cmp"
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/certificate/certtest"
	"github.com/keelstead/keelstead/internal/site"
)

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func imported(t *testing.T, c certtest.Signed) *certificate.Pair {
	t.Helper()
	p, err := certificate.Read(certificate.Input{Key: c.Key(t), Certificate: c.PEM()}, time.Now(), nil)
	ok(t, err)
	return p
}

func TestCertificateFiles(t *testing.T) {
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	c := Caddy{path: filepath.Join(t.TempDir(), "Caddyfile"), group: func() (int, error) { return os.Getegid(), nil }}
	ok(t, c.SweepCertificates(nil))
	first, second := uuid.NewString(), uuid.NewString()
	p := imported(t, certtest.Leaf(t, nil, "shop.example.org"))
	ok(t, c.WriteCertificate(first, p))
	ok(t, c.WriteCertificate(second, p))
	dir := filepath.Join(filepath.Dir(c.path), "keelstead", ".certificates")
	for path, mode := range map[string]os.FileMode{dir: 0750 | os.ModeDir, dir + "/" + first + ".key": 0640, dir + "/" + first + ".crt": 0640} {
		if info, err := os.Lstat(path); err != nil || info.Mode() != mode {
			t.Fatal(path, info.Mode(), err)
		}
	}
	chain, key := CertificateFiles(first)
	want, private := p.Files()
	if got, _ := os.ReadFile(filepath.Join(dir, filepath.Base(chain))); !bytes.Equal(got, want) {
		t.Fatal("chain")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, filepath.Base(key))); !bytes.Equal(got, private) {
		t.Fatal("key")
	}
	if c.WriteCertificate(first, p) == nil {
		t.Fatal("wrote over a certificate")
	}
	for _, id := range []string{"", "../x", "A" + first[1:]} {
		if c.WriteCertificate(id, p) == nil {
			t.Fatal("accepted", id)
		}
	}
	// A stop can leave a temporary file or one of the two.
	ok(t, os.WriteFile(dir+"/.keelstead-1", []byte("half"), 0600))
	ok(t, os.WriteFile(dir+"/"+uuid.NewString()+".key", nil, 0600))
	ok(t, c.SweepCertificates(map[string]bool{second: true}))
	entries, err := os.ReadDir(dir)
	ok(t, err)
	if len(entries) != 2 || c.HasCertificate(first) || !c.HasCertificate(second) {
		t.Fatal(entries)
	}
	// Nobody else may have opened the folder.
	ok(t, os.Chmod(dir, 0755))
	if c.WriteCertificate(uuid.NewString(), p) == nil || c.SweepCertificates(nil) == nil {
		t.Fatal("wrote a key into an open folder")
	}
	ok(t, os.RemoveAll(dir))
	ok(t, os.Symlink(t.TempDir(), dir))
	if c.WriteCertificate(uuid.NewString(), p) == nil {
		t.Fatal("followed a link")
	}
}

func TestImportedStatus(t *testing.T) {
	day := 24 * time.Hour
	for name, c := range map[string]struct {
		left, age time.Duration
		other     bool
		want      string
	}{
		"fresh": {90 * day, day, false, "issued"}, "31 days": {31 * day, day, false, "issued"}, "30 days": {30*day - time.Hour, day, false, "renew_by_hand"},
		"over": {-time.Hour, 90 * day, false, "invalid"}, "another": {90 * day, day, true, "invalid"},
	} {
		leaf := certtest.Leaf(t, nil, "shop.example.org")
		now := time.Now()
		leaf.NotBefore, leaf.NotAfter = now.Add(-c.age), now.Add(c.left)
		want := site.Certificate{Fingerprint: fingerprint(leaf.Certificate)}
		if c.other {
			want.Fingerprint = fingerprint(certtest.Leaf(t, nil, "shop.example.org").Certificate)
		}
		if got := describeImported(leaf.Certificate, want, now); got.Status != c.want {
			t.Error(name, got.Status)
		}
	}
}

func TestNameCertificate(t *testing.T) {
	one := certtest.Leaf(t, nil, "www.example.org")
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{GetCertificate: func(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if h.ServerName != "www.example.org" {
			return nil, os.ErrNotExist // As Caddy without a certificate for this name.
		}
		return &tls.Certificate{Certificate: [][]byte{one.Raw}, PrivateKey: one.Private}, nil
	}})
	ok(t, err)
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) { _ = c.(*tls.Conn).Handshake(); c.Close() }(c)
		}
	}()
	c := Caddy{certAddress: l.Addr().String()}
	s := site.Site{Spec: site.Spec{Domain: "shop.example.org"}, Mode: "public", Route: &site.Route{Code: 301, Names: []site.Name{{Name: "www.example.org"}},
		Certificates: []site.Certificate{{ID: uuid.NewString(), Fingerprint: fingerprint(one.Certificate), Names: []string{"www.example.org"}, Covers: []string{"www.example.org"}}}}}
	if got := c.NameCertificate(t.Context(), s, "www.example.org"); got.Status != "issued" || got.Fingerprint != fingerprint(one.Certificate) {
		t.Fatal(got)
	}
	if got := c.NameCertificate(t.Context(), s, "shop.example.org"); got != (Certificate{Status: "waiting"}) {
		t.Fatal(got)
	}
	s.Route = nil
	if got := c.NameCertificate(t.Context(), s, "www.example.org"); got.Status != "invalid" {
		t.Fatal("an unknown authority is only fine for an imported one", got)
	}
}

func TestReservedCovers(t *testing.T) {
	for name, want := range map[string]bool{"*.localhost": true, "ks-1.localhost": true, "Site-3f9a1c20.LOCALHOST": true, "localhost": true, "shop.example.org": false, "localhost.example.org": false} {
		if ReservedCovers([]string{"a.example.org", name}) != want {
			t.Error(name)
		}
	}
}

// The files of a certificate in use are written again when they are missing or
// not the same, and are left alone otherwise.
func TestRepairCertificate(t *testing.T) {
	c := Caddy{path: filepath.Join(t.TempDir(), "Caddyfile"), group: func() (int, error) { return os.Getegid(), nil }}
	id := uuid.NewString()
	p := imported(t, certtest.Leaf(t, nil, "shop.example.org"))
	chain, key := CertificateFiles(id)
	chain, key = filepath.Join(c.importedDir(), filepath.Base(chain)), filepath.Join(c.importedDir(), filepath.Base(key))
	good := func(step string) {
		t.Helper()
		ok(t, c.RepairCertificate(id, p))
		wantChain, wantKey := p.Files()
		for path, want := range map[string][]byte{chain: wantChain, key: wantKey} {
			info, err := os.Lstat(path)
			ok(t, err)
			if got, _ := os.ReadFile(path); info.Mode() != 0640 || !bytes.Equal(got, want) {
				t.Errorf("%s: %s %v", step, filepath.Base(path), info.Mode())
			}
		}
		if entries, _ := os.ReadDir(c.importedDir()); len(entries) != 2 {
			t.Error(step, entries)
		}
	}
	good("no folder")
	before, err := os.Lstat(key)
	ok(t, err)
	good("nothing to do")
	if after, _ := os.Lstat(key); !os.SameFile(before, after) {
		t.Error("wrote a good file again")
	}
	ok(t, os.Remove(key))
	good("no key")
	ok(t, os.WriteFile(chain, []byte("old"), 0640))
	good("another certificate")
	ok(t, os.Chmod(key, 0644))
	good("a key for everybody")
	other := filepath.Join(t.TempDir(), "other")
	ok(t, os.WriteFile(other, []byte("untouched"), 0600))
	ok(t, os.Remove(key))
	ok(t, os.Symlink(other, key))
	good("a link")
	if data, _ := os.ReadFile(other); string(data) != "untouched" {
		t.Error("wrote through a link")
	}
	ok(t, os.Chmod(c.importedDir(), 0755))
	if c.RepairCertificate(id, p) == nil {
		t.Error("wrote a key into an open folder")
	}
	if c.RepairCertificate("../x", p) == nil {
		t.Error("accepted a wrong name")
	}
}

// A certificate counts as stored only if Caddy could use it at once.
func TestStoredCertificate(t *testing.T) {
	storage := t.TempDir()
	ca := certtest.Authority(t, nil, "Caddy Local Authority")
	c := Caddy{ca: filepath.Join(storage, "pki/authorities/local/root.crt")}
	s := site.Site{}
	s.Domain, s.Mode = "shop.test", "local"
	if c.StoredCertificate(s, "shop.test") {
		t.Fatal("no storage at all")
	}
	ok(t, os.MkdirAll(filepath.Dir(c.ca), 0700))
	ok(t, os.WriteFile(c.ca, ca.PEM(), 0600))
	for name, x := range map[string]struct {
		issuer, owner  string
		left           time.Duration
		by             *certtest.Signed
		noKey, damaged bool
		want           bool
	}{
		"good":                   {want: true},
		"before its renewal":     {left: 5 * time.Hour, want: true},
		"due for renewal":        {left: 4 * time.Hour},
		"nearly over":            {left: 30 * time.Minute},
		"over":                   {left: -time.Minute},
		"for another name":       {owner: "www.shop.test"},
		"of a public authority":  {issuer: "acme-v02.api.letsencrypt.org-directory"},
		"from another authority": {by: new(certtest.Signed)},
		"without its key":        {noKey: true},
		"damaged":                {damaged: true},
	} {
		t.Run(name, func(t *testing.T) {
			ok(t, os.RemoveAll(filepath.Join(storage, "certificates")))
			signer := &ca
			if x.by != nil {
				other := certtest.Authority(t, nil, "Another")
				signer = &other
			}
			leaf := certtest.Make(t, signer, nil, func(c *x509.Certificate) {
				c.DNSNames = []string{cmp.Or(x.owner, "shop.test")}
				if x.left != 0 {
					c.NotBefore, c.NotAfter = time.Now().Add(-9*time.Hour), time.Now().Add(x.left)
				}
			})
			dir := filepath.Join(storage, "certificates", cmp.Or(x.issuer, "local"), "shop.test")
			ok(t, os.MkdirAll(dir, 0700))
			data := leaf.PEM()
			if x.damaged {
				data = data[:len(data)/2]
			}
			ok(t, os.WriteFile(dir+"/shop.test.crt", data, 0600))
			if !x.noKey {
				ok(t, os.WriteFile(dir+"/shop.test.key", nil, 0))
			}
			if got := c.StoredCertificate(s, "shop.test"); got != x.want {
				t.Error(got)
			}
		})
	}
	// Caddy's own user can change this storage. Nothing leads out of it.
	outside := filepath.Join(t.TempDir(), "outside")
	ok(t, os.WriteFile(outside, certtest.Leaf(t, &ca, "shop.test").PEM(), 0600))
	dir := filepath.Join(storage, "certificates/local/shop.test")
	ok(t, os.RemoveAll(filepath.Join(storage, "certificates")))
	ok(t, os.MkdirAll(dir, 0700))
	ok(t, os.WriteFile(dir+"/shop.test.key", nil, 0600))
	ok(t, os.Symlink(outside, dir+"/shop.test.crt"))
	if c.StoredCertificate(s, "shop.test") || c.StoredCertificate(s, "../shop.test") {
		t.Error("left the storage of Caddy")
	}
	s.Mode = "public"
	if c.StoredCertificate(s, "shop.test") {
		t.Error("a local certificate for a public site")
	}
}
