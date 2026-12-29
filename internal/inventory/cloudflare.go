// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

const maxCloudflareNetworks = 256

// CloudflareList is the list of networks that the operator accepted last.
// Without one, Networks is empty and the list of this version counts.
type CloudflareList struct {
	Networks []netip.Prefix
	Accepted string
}

func (s *Store) CloudflareNetworks() (out CloudflareList, err error) {
	if ready, e := s.ProtectionReady(); e != nil || !ready {
		return out, e
	}
	var text string
	err = s.db.QueryRow("SELECT networks,accepted_at FROM cloudflare_networks").Scan(&text, &out.Accepted)
	if errors.Is(err, sql.ErrNoRows) {
		return CloudflareList{}, nil
	}
	if err != nil {
		return CloudflareList{}, err
	}
	for _, line := range strings.Split(text, "\n") {
		network, ok := site.ParseNetwork(line)
		if !ok || network.Bits() == 0 {
			return CloudflareList{}, errors.New("invalid saved networks of Cloudflare")
		}
		out.Networks = append(out.Networks, network)
	}
	return out, nil
}

// AcceptCloudflareNetworks replaces the list. The same networks are always
// saved in the same order, because the Caddyfile is made from them.
func (s *Store) AcceptCloudflareNetworks(networks []netip.Prefix) error {
	if ready, err := s.ProtectionReady(); err != nil {
		return err
	} else if !ready {
		return s.TooOld(ErrProtectionSchema)
	}
	list := slices.Clone(networks)
	slices.SortFunc(list, func(a, b netip.Prefix) int {
		if c := a.Addr().Compare(b.Addr()); c != 0 {
			return c
		}
		return a.Bits() - b.Bits()
	})
	list = slices.Compact(list)
	if len(list) == 0 || len(list) > maxCloudflareNetworks {
		return errors.New("a list of Cloudflare has 1 to 256 networks")
	}
	lines := make([]string, len(list))
	for i, network := range list {
		lines[i] = network.String()
		// One for every address would let everybody pass as Cloudflare.
		if _, ok := site.ParseNetwork(lines[i]); !ok || network.Bits() == 0 {
			return errors.New("invalid network in the list of Cloudflare")
		}
	}
	return s.changeCredential(context.Background(), func(tx *sql.Tx) error { // Together with its request.
		_, err := tx.Exec(`INSERT INTO cloudflare_networks(singleton,networks) VALUES(1,?)
 ON CONFLICT(singleton) DO UPDATE SET networks=excluded.networks,accepted_at=CURRENT_TIMESTAMP`, strings.Join(lines, "\n"))
		return err
	})
}
