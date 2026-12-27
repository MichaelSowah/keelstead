// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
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

	l.install([]site.Site{now, near}, []site.Site{shop, near})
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
