// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

func (d *Docker) EphemeralRange() (string, error) {
	b, e := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
	return string(b), e
}

// Networks are the ones of all containers on this server.
func (d *Docker) Networks(ctx context.Context) (out []netip.Prefix, err error) {
	nets, err := d.api.NetworkList(ctx, client.NetworkListOptions{})
	for _, n := range nets.Items {
		for _, cfg := range n.IPAM.Config {
			if cfg.Subnet.IsValid() {
				out = append(out, cfg.Subnet)
			}
		}
	}
	return out, err
}

func reserves(bindings network.PortMap, want uint16) (bool, error) {
	for _, entries := range bindings {
		for _, entry := range entries {
			n, e := strconv.ParseUint(entry.HostPort, 10, 16)
			if e != nil || n == 0 {
				return false, errors.New("invalid managed port binding")
			}
			if uint16(n) == want {
				return true, nil
			}
		}
	}
	return false, nil
}

// Include stopped and not-yet-started containers. Check configured and
// effective host ports, regardless of host interface or wildcard address.
func (d *Docker) ManagedPort(ctx context.Context, port uint16) (bool, error) {
	list, e := d.api.ContainerList(ctx, client.ContainerListOptions{All: true})
	if e != nil {
		return false, e
	}
	for _, c := range list.Items {
		managed := false
		for k := range c.Labels {
			if strings.HasPrefix(k, "dev.keelstead.") {
				managed = true
			}
		}
		for _, name := range c.Names {
			if strings.HasPrefix(name, "/keelstead-") {
				managed = true
			}
		}
		if !managed {
			continue
		}
		r, e := d.api.ContainerInspect(ctx, c.ID, client.ContainerInspectOptions{})
		if e != nil || r.Container.HostConfig == nil || r.Container.NetworkSettings == nil {
			return false, errors.New("cannot inspect managed ports")
		}
		for _, ports := range []network.PortMap{r.Container.HostConfig.PortBindings, r.Container.NetworkSettings.Ports} {
			if held, e := reserves(ports, port); held || e != nil {
				return held, e
			}
		}
	}
	return false, nil
}
