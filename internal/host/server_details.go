// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"fmt"
	"math"
	"net"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
)

// serverAddresses are those of the network cards, without the networks of Docker.
// Only tests change it.
var serverAddresses = func() (all []netip.Addr) {
	cards, _ := net.Interfaces()
	for _, card := range cards {
		if slices.ContainsFunc([]string{"docker", "br-", "veth"}, func(own string) bool { return strings.HasPrefix(card.Name, own) }) {
			continue
		}
		list, _ := card.Addrs()
		for _, a := range list {
			if n, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(n.IP); ok {
					all = append(all, ip.Unmap())
				}
			}
		}
	}
	return all
}

// readServer adds what this server says about itself. Nobody else is asked.
func (m SiteManager) readServer(out *management.ServerSettings) {
	if name, err := hostName(); err == nil && len(name) <= 253 && hostLabel.MatchString(name) {
		out.Hostname = name
	}
	out.System = systemName()
	out.Addresses = shownAddresses(serverAddresses())
	out.Hardware = hardware(runtime.NumCPU(), memoryUsage(), diskUsage(m.host.data))
}

// systemName is the name that the system gives itself, such as Ubuntu 24.04.3 LTS.
func systemName() string {
	raw, err := os.ReadFile(osRelease)
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(raw)) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "PRETTY_NAME="); ok {
			if name = shownName(strings.Trim(name, `"'`)); len(name) <= 100 {
				return name
			}
		}
	}
	return ""
}

// shownAddresses are the public ones. Behind address translation there is none,
// and the private ones help more than nothing.
func shownAddresses(all []netip.Addr) []string {
	public, private := []string{}, []string{}
	shared := netip.MustParsePrefix("100.64.0.0/10")
	for _, ip := range all {
		switch {
		case !ip.IsGlobalUnicast():
		case ip.IsPrivate() || shared.Contains(ip):
			private = append(private, ip.String())
		default:
			public = append(public, ip.String())
		}
	}
	if len(public) == 0 {
		public = private
	}
	return public[:min(len(public), 4)]
}

func hardware(cpus int, memory, disk *management.Usage) string {
	parts := []string{fmt.Sprintf("%d vCPU", cpus)}
	if cpus != 1 {
		parts[0] += "s"
	}
	gib := func(u *management.Usage) int { return int(math.Round(float64(u.TotalBytes) / (1 << 30))) }
	if memory != nil {
		parts = append(parts, fmt.Sprintf("%d GB RAM", gib(memory)))
	}
	if disk != nil {
		parts = append(parts, fmt.Sprintf("%d GB disk", gib(disk)))
	}
	return strings.Join(parts, " · ")
}

// ManagementSaveServerDetails keeps what the operator calls this server.
func (m SiteManager) ManagementSaveServerDetails(ctx context.Context, display, region, timeZone string) error {
	return m.saveServer(ctx, func(ctx context.Context, db *inventory.Store) error {
		if err := serverReady(db); err != nil {
			return err
		}
		return db.SaveServerDetails(ctx, inventory.ServerDetails{Display: display, Region: region, TimeZone: timeZone})
	})
}
