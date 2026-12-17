// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"time"

	"strings"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// Each candidate owns a bridge, including while its predecessor drains.
// Allocate a small prefix explicitly instead of consuming Docker's default pool.
func chooseSubnet(used []netip.Prefix) (netip.Prefix, error) {
	pool := netip.MustParsePrefix("10.246.0.0/16")
	for addr := pool.Addr(); pool.Contains(addr); {
		candidate := netip.PrefixFrom(addr, 29)
		overlap := false
		for _, p := range used {
			if p.Overlaps(candidate) {
				overlap = true
				break
			}
		}
		if !overlap {
			return candidate, nil
		}
		for range 8 {
			addr = addr.Next()
		}
	}
	return netip.Prefix{}, errors.New("no free /29 in application network pool 10.246.0.0/16")
}

// Linux interface names are limited to 15 bytes. The non-hex 's' marks
// staging without falling outside the existing ks-app-* host filter.
func bridgeName(s site.Site) (string, error) {
	id, err := uuid.Parse(s.Candidate.ID)
	if err != nil {
		return "", err
	}
	if s.Isolated() {
		return "ks-app-s" + id.String()[:7], nil
	}
	return "ks-app-" + id.String()[:8], nil
}

func (d *Docker) bridgeOptions(ctx context.Context, s site.Site) (client.NetworkCreateOptions, error) {
	opts := client.NetworkCreateOptions{Driver: "bridge", Labels: labels(s)}
	bridge, err := bridgeName(s)
	if err != nil {
		return opts, err
	}
	opts.Options = map[string]string{"com.docker.network.bridge.name": bridge}
	nets, err := d.api.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil {
		return opts, err
	}
	var used []netip.Prefix
	for _, n := range nets.Items {
		for _, cfg := range n.IPAM.Config {
			if cfg.Subnet.IsValid() {
				used = append(used, cfg.Subnet)
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	data, err := helper.Command(ctx, "/usr/sbin/ip", "-j", "-4", "route", "show", "table", "all").Output()
	if err != nil {
		return opts, errors.New("cannot check host routes for bridge allocation")
	}
	var routes []struct{ Dst string }
	if err = json.Unmarshal(data, &routes); err != nil {
		return opts, err
	}
	for _, r := range routes {
		if r.Dst == "default" || r.Dst == "0.0.0.0/0" {
			continue
		}
		if !strings.Contains(r.Dst, "/") {
			r.Dst += "/32"
		}
		prefix, e := netip.ParsePrefix(r.Dst)
		if e != nil {
			return opts, e
		}
		used = append(used, prefix)
	}
	subnet, err := chooseSubnet(used)
	if err != nil {
		return opts, err
	}
	opts.IPAM = &network.IPAM{Driver: "default", Config: []network.IPAMConfig{{Subnet: subnet}}}
	return opts, nil
}
