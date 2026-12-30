// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"net/netip"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/vault"
)

func networks(list ...string) (out []netip.Prefix) {
	for _, text := range list {
		out = append(out, netip.MustParsePrefix(text))
	}
	return out
}

func TestCloudflareNetworks(t *testing.T) {
	s, _, old := setupFixture(t, 35)
	saved := func() []netip.Prefix {
		t.Helper()
		list, err := s.CloudflareNetworks()
		workerCheck(t, err)
		if (list.Accepted == "") != (list.Networks == nil) {
			t.Error(list)
		}
		return list.Networks
	}
	if saved() != nil {
		t.Fatal("a list that nobody accepted")
	}
	workerCheck(t, s.AcceptCloudflareNetworks(networks("2400:cb00::/32", "173.245.48.0/20", "103.21.244.0/22", "173.245.48.0/20")))
	want := networks("103.21.244.0/22", "173.245.48.0/20", "2400:cb00::/32")
	if got := saved(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	var many []netip.Prefix
	for i := range maxCloudflareNetworks + 1 {
		many = append(many, netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(i >> 8), byte(i), 0}), 24))
	}
	for name, list := range map[string][]netip.Prefix{
		"empty": nil, "every address": networks("0.0.0.0/0"), "every IPv6 address": networks("::/0"),
		"host bits": networks("103.21.244.1/22"), "no network": {netip.Prefix{}}, "too long": many,
	} {
		if err := s.AcceptCloudflareNetworks(list); err == nil || !slices.Equal(saved(), want) {
			t.Error(name, err)
		}
	}
	// It is not a setting of a site, and a restored server renders the same file.
	records, err := s.BackupRecords(t.Context(), old)
	workerCheck(t, err)
	if records["cloudflare_networks"] != nil {
		t.Error("in the backup of a site")
	}
	target, err := s.Server()
	workerCheck(t, err)
	target.ID, target.Job = uuid.NewString(), uuid.NewString()
	workerCheck(t, s.Rebind(target, 1, hostKey(t, s), vault.Generate(), uuid.NewString()))
	if !slices.Equal(saved(), want) {
		t.Error("lost in a restore")
	}
	rows{t, s}.must("UPDATE cloudflare_networks SET networks='0.0.0.0/0'")
	if _, err = s.CloudflareNetworks(); err == nil {
		t.Error("read a damaged list")
	}

	older, _, _ := setupFixture(t, 34)
	if list, err := older.CloudflareNetworks(); err != nil || list.Networks != nil {
		t.Error(list, err)
	}
	if err := older.AcceptCloudflareNetworks(want); !errors.Is(err, ErrProtectionSchema) {
		t.Error(err)
	}
}
