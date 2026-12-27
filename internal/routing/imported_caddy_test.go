// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/certificate/certtest"
	"github.com/keelstead/keelstead/internal/site"
)

// Import, replace and return to automatic HTTPS with a real Caddy, with a site
// next door that the wildcard also fits.
func TestCaddyImports(t *testing.T) {
	l := newCaddyLab(t)
	const gid = 4242
	l.group = func() (int, error) { return gid, nil }
	ctx := t.Context()
	shop, near := route("shop.test", echoServer(t, "one")), route("near.shop.test", echoServer(t, "near"))
	shop.ID, near.ID = importedID, privateID
	shop.Route = &site.Route{Code: 301, Names: []site.Name{{Name: "www.shop.test", Serves: true}}}
	l.install(nil, []site.Site{near})
	l.install([]site.Site{near}, []site.Site{shop, near})
	status := func(s site.Site, name, want, print string) {
		t.Helper()
		l.until(func() error {
			got := l.NameCertificate(ctx, s, name)
			if got.Status != want || print != "" && got.Fingerprint != print {
				return fmt.Errorf("%s: %+v", name, got)
			}
			return nil
		})
	}
	for _, name := range []string{"shop.test", "www.shop.test"} {
		status(shop, name, "issued", "")
	}
	status(near, "near.shop.test", "issued", "")
	kept := l.NameCertificate(ctx, near, "near.shop.test").Fingerprint

	add := func(s site.Site) (site.Site, string) {
		t.Helper()
		leaf := certtest.Leaf(t, nil, "shop.test", "*.shop.test")
		pair, err := certificate.Read(certificate.Input{Key: leaf.Key(t), Certificate: leaf.PEM()}, time.Now(), nil)
		require(t, err)
		defer pair.Clear()
		id := uuid.NewString()
		require(t, l.WriteCertificate(id, pair))
		r := *s.Route
		r.Certificates = []site.Certificate{{ID: id, Fingerprint: pair.Fingerprint, Covers: pair.Covers, Names: []string{"shop.test", "www.shop.test"}}}
		s.Route = &r
		return s, pair.Fingerprint
	}
	now := shop
	for range 2 { // Import, then replace.
		next, print := add(now)
		l.install([]site.Site{now, near}, []site.Site{next, near})
		for _, name := range []string{"shop.test", "www.shop.test"} {
			l.until(func() error {
				got := l.NameCertificate(ctx, next, name)
				if got.Fingerprint != print || got.Status != "issued" && got.Status != "renew_by_hand" {
					return fmt.Errorf("%s: %+v", name, got)
				}
				return nil
			})
		}
		require(t, l.Verify(ctx, next))
		status(near, "near.shop.test", "issued", kept)
		require(t, l.SweepCertificates(map[string]bool{next.Route.Certificates[0].ID: true}))
		now = next
	}

	// Why a name that a certificate lists cannot stay automatic: Caddy offers it
	// the imported one, also with force_automate. Render refuses such a route, so
	// the block of www is changed by hand here.
	alone := *now.Route
	alone.Certificates = slices.Clone(alone.Certificates)
	listed, print := now, ""
	{
		leaf := certtest.Leaf(t, nil, "shop.test", "www.shop.test")
		pair, err := certificate.Read(certificate.Input{Key: leaf.Key(t), Certificate: leaf.PEM()}, time.Now(), nil)
		require(t, err)
		defer pair.Clear()
		id := uuid.NewString()
		require(t, l.WriteCertificate(id, pair))
		print = pair.Fingerprint
		alone.Certificates = []site.Certificate{{ID: id, Fingerprint: print, Covers: pair.Covers, Names: []string{"shop.test"}}}
		listed.Route = &alone
	}
	if _, err := Render([]site.Site{listed, near}); err == nil {
		t.Fatal("rendered a name that gets the wrong certificate")
	}
	both := alone
	both.Certificates = slices.Clone(alone.Certificates)
	both.Certificates[0].Names = []string{"shop.test", "www.shop.test"}
	good := now
	good.Route = &both
	from, err := Render([]site.Site{now, near})
	require(t, err)
	byHand, err := Render([]site.Site{good, near})
	require(t, err)
	chain, private := CertificateFiles(both.Certificates[0].ID)
	head := "https://shop.test:8443, https://www.shop.test:8443 {\n"
	at := strings.Index(string(byHand.File), head)
	if at < 0 {
		t.Fatalf("%s", byHand.File)
	}
	block, _, _ := strings.Cut(string(byHand.File)[at+len(head):], "\n}\n")
	split := "https://shop.test:8443 {\n" + block + "\n}\nhttps://www.shop.test:8443 {\n" +
		strings.Replace(block, fmt.Sprintf("    tls %q %q\n", chain, private), "    tls force_automate {\n        issuer internal\n    }\n", 1) + "\n}\n"
	edited := byHand
	edited.File = []byte(strings.Replace(string(byHand.File), head+block+"\n}\n", split, 1))
	require(t, l.Install(ctx, from, edited, false))
	for range 10 {
		if got := l.NameCertificate(ctx, shop, "www.shop.test"); got.Fingerprint != print {
			t.Fatalf("Caddy keeps the automatic certificate of a listed name: %+v", got)
		}
		time.Sleep(200 * time.Millisecond)
	}
	require(t, l.Install(ctx, edited, byHand, false))
	require(t, l.Install(ctx, byHand, from, false))

	// Only Caddy's group can read the key.
	_, key := CertificateFiles(now.Route.Certificates[0].ID)
	read := func(group uint32) error {
		cmd := exec.Command("cat", key)
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 4000, Gid: group}}
		return cmd.Run()
	}
	if err := read(gid); err != nil {
		t.Error("Caddy cannot read the key", err)
	}
	if read(4001) == nil {
		t.Error("everybody can read the key")
	}

	// A file that is missing must not stop the running sites.
	broken, _ := add(now)
	require(t, l.SweepCertificates(map[string]bool{now.Route.Certificates[0].ID: true}))
	before, err := Render([]site.Site{now, near})
	require(t, err)
	after, err := Render([]site.Site{broken, near})
	require(t, err)
	if err = l.Install(ctx, before, after, false); !errors.Is(err, ErrUntouched) {
		t.Fatal(err)
	}
	require(t, l.Verify(ctx, now))

	// Caddy fetches the automatic certificates while it serves the imported one.
	names := []string{"shop.test", "www.shop.test"}
	for _, name := range names {
		if !l.StoredCertificate(shop, name) {
			t.Error("does not see the first certificate of", name)
		}
		require(t, os.RemoveAll(filepath.Join(filepath.Dir(l.ca), "../../../certificates/local", name)))
		if l.StoredCertificate(shop, name) {
			t.Error("sees a certificate that is not there")
		}
	}
	between, err := RenderReturning([]site.Site{now, near}, names)
	require(t, err)
	require(t, l.Install(ctx, before, between, false))
	for _, name := range names {
		l.until(func() error {
			if !l.StoredCertificate(shop, name) {
				return errors.New("Caddy fetches nothing for " + name)
			}
			return nil
		})
		status(now, name, "issued", now.Route.Certificates[0].Fingerprint)
	}
	status(near, "near.shop.test", "issued", kept)

	after, err = Render([]site.Site{shop, near})
	require(t, err)
	require(t, l.Install(ctx, between, after, false))
	start := time.Now()
	for _, name := range []string{"shop.test", "www.shop.test"} {
		status(shop, name, "issued", "")
	}
	t.Log("automatic again after", time.Since(start))
	require(t, l.SweepCertificates(nil))
	if left, err := os.ReadDir(strings.TrimSuffix(key, "/"+now.Route.Certificates[0].ID+".key")); err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
	// Caddy starts again without the files.
	require(t, l.reload(ctx))
	require(t, l.Verify(ctx, shop))
	status(near, "near.shop.test", "issued", kept)
}
