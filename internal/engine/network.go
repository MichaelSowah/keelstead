// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

const releaseBits = 26
const releaseAddresses = (1 << (32 - releaseBits)) - 3 // network, broadcast and gateway

// BridgeCapacityError contains only operator-safe counts and guidance.
type BridgeCapacityError struct {
	Bits, Need, Available int
}

func (e *BridgeCapacityError) Error() string {
	msg := fmt.Sprintf("release bridge /%d needs %d container IPv4 addresses but only %d are available", e.Bits, e.Need, e.Available)
	if e.Bits > releaseBits && e.Need <= releaseAddresses {
		return msg + ". Deploy again first to get a larger /26 bridge"
	}
	return msg + ". Reduce the total worker count or free addresses on this bridge"
}

var ErrBridgePool = errors.New("not enough free /26 networks in application pool 10.246.0.0/16")
var ErrNoAddress = errors.New("Docker has no available IPv4 addresses on the release bridge")

func containerError(err error, fallback string) error {
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "no available ipv4 addresses") {
		return ErrNoAddress
	}
	if err != nil && strings.Contains(err.Error(), "no space left on device") {
		return fmt.Errorf("%s: %w", fallback, syscall.ENOSPC)
	}
	return errors.New(fallback)
}

// CheckReleaseSize counts the web container even when it is stopped.
func CheckReleaseSize(processes int) error {
	if processes+1 > releaseAddresses {
		return &BridgeCapacityError{releaseBits, processes + 1, releaseAddresses}
	}
	return nil
}

// Each candidate owns a bridge, including while its predecessor drains.
// Allocate a small prefix explicitly instead of consuming Docker's default pool.
func chooseSubnet(used []netip.Prefix) (netip.Prefix, error) {
	return findSubnets(used, 1)
}

func findSubnets(used []netip.Prefix, count int) (netip.Prefix, error) {
	pool := netip.MustParsePrefix("10.246.0.0/16")
	for addr := pool.Addr(); pool.Contains(addr); {
		candidate := netip.PrefixFrom(addr, releaseBits)
		overlap := false
		for _, p := range used {
			if p.Overlaps(candidate) {
				overlap = true
				break
			}
		}
		if !overlap {
			count--
			if count == 0 {
				return candidate, nil
			}
		}
		for range 1 << (32 - releaseBits) {
			addr = addr.Next()
		}
	}
	return netip.Prefix{}, ErrBridgePool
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
	used, err := d.usedSubnets(ctx)
	if err != nil {
		return opts, err
	}
	subnet, err := chooseSubnet(used)
	if err != nil {
		return opts, err
	}
	opts.IPAM = &network.IPAM{Driver: "default", Config: []network.IPAMConfig{{Subnet: subnet}}}
	return opts, nil
}

// CheckNewBridges preflights the whole restore set without allocating any
// networks. Create repeats selection after the pull under the host writer.
func (d *Docker) CheckNewBridges(ctx context.Context, count int) error {
	used, err := d.usedSubnets(ctx)
	if err != nil {
		return err
	}
	_, err = findSubnets(used, count)
	return err
}

func (d *Docker) usedSubnets(ctx context.Context) ([]netip.Prefix, error) {
	nets, err := d.api.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil {
		return nil, err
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
		return nil, errors.New("cannot check host routes for bridge allocation")
	}
	var routes []struct{ Dst string }
	if err = json.Unmarshal(data, &routes); err != nil {
		return nil, err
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
			return nil, e
		}
		used = append(used, prefix)
	}
	return used, nil
}

// CheckBridge accounts for missing desired slots and for endpoints that
// still consume an address (e.g. a stuck scale-down or an external client).
// The caller selects the release in s.Candidate, including for active sites.
func (d *Docker) CheckBridge(ctx context.Context, s site.Site, wanted []site.Process, extra int) error {
	free, err := d.BridgeHeadroom(ctx, s, wanted)
	if err != nil {
		return err
	}
	if extra > free.Free {
		return &BridgeCapacityError{free.Bits, free.Need + extra, free.Available}
	}
	return nil
}

type BridgeRoom struct{ Bits, Need, Available, Free int }

func (d *Docker) BridgeHeadroom(ctx context.Context, s site.Site, wanted []site.Process) (room BridgeRoom, err error) {
	n, err := d.productionBridge(ctx, s)
	if err != nil {
		return room, err
	}
	var subnet netip.Prefix
	for _, cfg := range n.IPAM.Config {
		if !cfg.Subnet.Addr().Is4() {
			continue
		}
		if subnet.IsValid() || cfg.IPRange.IsValid() || len(cfg.AuxAddress) != 0 || cfg.Subnet.Bits() > 30 {
			return room, errors.New("unsupported release bridge IPv4 address pool")
		}
		subnet = cfg.Subnet
	}
	if !subnet.IsValid() {
		return room, errors.New("cannot determine release bridge IPv4 capacity")
	}
	available := (1 << (32 - subnet.Bits())) - 3
	names := map[string]bool{name(s): true}
	for _, p := range wanted {
		if p.Enabled {
			names[p.ContainerName(s)] = true
		}
	}
	for _, ep := range n.Containers {
		if !names[ep.Name] {
			available--
		}
	}
	return BridgeRoom{subnet.Bits(), len(names), available, available - len(names)}, nil
}

func (d *Docker) productionBridge(ctx context.Context, s site.Site) (network.Inspect, error) {
	n, err := d.api.NetworkInspect(ctx, name(s), client.NetworkInspectOptions{})
	bridge, e := bridgeName(s)
	if e != nil || err != nil || n.Network.ID == "" || n.Network.Driver != "bridge" || !owned(s, n.Network.Labels) || n.Network.Options["com.docker.network.bridge.name"] != bridge {
		return network.Inspect{}, errors.New("cannot verify production bridge")
	}
	return n.Network, nil
}
