// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/composer"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/helper"
)

// Composer has a bridge and rules of its own, in files of their own. So the
// rules of the sites stay as they are, and a server where the command below was
// not repeated only refuses Composer.
const (
	packagePolicyPath = "/etc/keelstead-composer.nft"
	packageUnitPath   = "/etc/systemd/system/keelstead-composer.service"
	packageTable      = "keelstead_composer"
	protectCommand    = "keelstead network protect --apply"
)

// Everything from this bridge is closed, except HTTPS to the addresses in the
// set. Keelstead fills it while Composer runs. Every address in it has an end,
// so the bridge closes by itself if the agent dies. Loading the file empties
// the set. A refusal is sent for TCP, or Composer would wait for a minute.
const packageRules = `destroy table inet keelstead_composer
table inet keelstead_composer {
 set open {
  type ipv4_addr
  flags timeout
 }
 chain protect_host {
  type filter hook input priority -10; policy accept;
  iifname "` + engine.PackageBridge + `" drop
 }
 chain protect_network {
  type filter hook forward priority -10; policy accept;
  iifname "` + engine.PackageBridge + `" ip daddr @open tcp dport 443 accept
  iifname "` + engine.PackageBridge + `" meta l4proto tcp reject with tcp reset
  iifname "` + engine.PackageBridge + `" drop
  oifname "` + engine.PackageBridge + `" ct state established,related accept
  oifname "` + engine.PackageBridge + `" drop
 }
}
`

// Docker does not need this unit. Without the rules no Composer starts. The
// usual file of nftables.service removes all rules, so this unit follows it. It
// loads the rules of the sites again too. Their own unit cannot follow: Docker
// requires it, so a restart of it restarts Docker and with it every site.
const packageUnit = `[Unit]
Description=Keelstead Composer network policy, and all Keelstead rules after nftables.service
After=nftables.service
PartOf=nftables.service
ReloadPropagatedFrom=nftables.service
Before=docker.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/sbin/nft -f /etc/keelstead-network.nft
ExecStart=/usr/sbin/nft -f /etc/keelstead-composer.nft
ExecReload=/usr/sbin/nft -f /etc/keelstead-network.nft
ExecReload=/usr/sbin/nft -f /etc/keelstead-composer.nft

[Install]
WantedBy=docker.service nftables.service
`

// nftCommand runs nft with rules on its input.
type nftCommand func(ctx context.Context, input string, args ...string) (string, error)

func nft(ctx context.Context, input string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := helper.Command(ctx, "/usr/sbin/nft", args...)
	cmd.Env, cmd.Stdin = environment, strings.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New("nft failed; check the network rules of this server")
	}
	return string(out), nil
}

// listRules reads live rules. This can fail once while Docker changes its own.
func listRules(ctx context.Context, run nftCommand, args ...string) (string, error) {
	once := func() (string, error) {
		short, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return run(short, "", append([]string{"-y", "list"}, args...)...)
	}
	out, err := once()
	if err != nil && sleep(ctx, 250*time.Millisecond) == nil {
		out, err = once()
	}
	return out, err
}

func (f networkFiles) protectPackages(out io.Writer, run func(io.Writer, string, ...string) error) error {
	if f.packages == "" {
		return nil
	}
	if err := errors.Join(managedFile(f.packages, []byte(packageRules)), managedFile(f.packagesUnit, []byte(packageUnit))); err != nil {
		return err
	}
	for _, c := range [][]string{
		{"/usr/sbin/nft", "--check", "-f", f.packages},
		{"/usr/bin/systemctl", "daemon-reload"},
		{"/usr/bin/systemctl", "enable", "keelstead-composer.service"},
		{"/usr/bin/systemctl", "start", "keelstead-composer.service"},
		// The unit can be active although another program removed the rules.
		{"/usr/sbin/nft", "-f", f.packages},
	} {
		if err := run(out, c[0], c[1:]...); err != nil {
			return err
		}
	}
	return nil
}

// ErrPackageWarning is a server that can do everything but install the packages
// of projects.
var ErrPackageWarning = errors.New("packages of projects cannot be installed on this server")

var openAddresses = regexp.MustCompile(`elements = \{[^}]*\}`)

// packagesReady reports whether the files and the live rules are exactly ours.
// What is in the set does not count: opening replaces it.
func (f networkFiles) packagesReady(ctx context.Context, run nftCommand) error {
	for path, data := range map[string]string{f.packages: packageRules, f.packagesUnit: packageUnit} {
		if err := verifyManaged(path, textDigest(data)); err != nil {
			return fmt.Errorf("%w; run %s: %v", ErrPackageWarning, protectCommand, err)
		}
	}
	live, err := listRules(ctx, run, "table", "inet", packageTable)
	if err != nil {
		return fmt.Errorf("%w; run %s: %v", ErrPackageWarning, protectCommand, err)
	}
	if _, want, _ := strings.Cut(packageRules, "\n"); !slices.Equal(strings.Fields(openAddresses.ReplaceAllString(live, "")), strings.Fields(want)) {
		return fmt.Errorf("%w; its network rules were changed. Run %s", ErrPackageWarning, protectCommand)
	}
	return nil
}

func networkRefusal() *composer.Refusal {
	return &composer.Refusal{Code: composer.NetworkPolicy, Command: protectCommand}
}

func closePackages(ctx context.Context, run nftCommand) error {
	_, err := run(ctx, "flush set inet "+packageTable+" open\n", "-f", "-")
	return err
}

// openPackages lets the bridge reach exactly these addresses, in one step, and
// for a limited time. What was open before is closed.
func openPackages(ctx context.Context, run nftCommand, addresses []netip.Addr, limit time.Duration) error {
	if len(addresses) == 0 || limit <= 0 {
		return errors.New("no address to open for Composer")
	}
	var list []string
	for _, a := range addresses {
		if !a.Is4() || specialAddress(a) {
			return errors.New("refusing to open a special address for Composer")
		}
		if e := fmt.Sprintf("%s timeout %ds", a, int(limit/time.Second)+1); !slices.Contains(list, e) {
			list = append(list, e)
		}
	}
	_, err := run(ctx, "flush set inet "+packageTable+" open\nadd element inet "+packageTable+" open { "+strings.Join(list, ", ")+" }\n", "-f", "-")
	return err
}

// packagesOpen reports whether the addresses are still open. They are not after
// somebody loaded the rules again, and then a download would only hang.
func packagesOpen(ctx context.Context, run nftCommand, addresses []netip.Addr) error {
	live, err := listRules(ctx, run, "set", "inet", packageTable, "open")
	if err == nil && slices.ContainsFunc(addresses, func(a netip.Addr) bool { return !strings.Contains(live, a.String()) }) {
		err = &composer.Refusal{Code: composer.NetworkPolicy, Reason: "the network rules of this server were loaded again while Composer ran; try again"}
	}
	return err
}

var specialNetworks = func() (out []netip.Prefix) {
	for _, p := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24",
		"192.31.196.0/24", "192.52.193.0/24", "192.88.99.0/24", "192.168.0.0/16", "192.175.48.0/24", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "224.0.0.0/3",
		// IPv6 is public only in 2000::/3. These parts of it are not, or carry
		// an IPv4 address inside.
		"2001::/23", "2001:db8::/32", "2002::/16", "2620:4f:8000::/48", "3fff::/20",
	} {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}()

var publicIPv6 = netip.MustParsePrefix("2000::/3")

// specialAddress reports every address that is not an ordinary public one.
func specialAddress(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.Zone() != "" || a.Is6() && !publicIPv6.Contains(a) {
		return true
	}
	return slices.ContainsFunc(specialNetworks, func(p netip.Prefix) bool { return p.Contains(a) })
}

type lookup func(ctx context.Context, host string) ([]netip.Addr, error)

func lookupHost(ctx context.Context, host string) ([]netip.Addr, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// The dot at the end keeps the search list of this server out of it.
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host+".")
}

// ownAddresses are those of this server. Composer never reaches it.
func ownAddresses() (out []netip.Addr, err error) {
	all, err := net.InterfaceAddrs()
	for _, a := range all {
		if p, e := netip.ParsePrefix(a.String()); e == nil {
			out = append(out, p.Addr().Unmap())
		}
	}
	return out, err
}

// packageAddresses looks a host up once. The answer goes into the container and
// into the rules as it is, so a later change of the name opens nothing. One
// address that is not public refuses the host, because a public host has none.
func packageAddresses(ctx context.Context, find lookup, own []netip.Addr, host string) ([]netip.Addr, error) {
	blocked := func(reason string) error {
		return &composer.Refusal{Code: composer.HostBlocked, Host: host, Reason: reason}
	}
	if !composer.ValidHost(host) {
		return nil, blocked("a host needs a full name")
	}
	all, err := find(ctx, host)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || len(all) == 0 {
		return nil, blocked("this server cannot find an address for it")
	}
	var out []netip.Addr
	for _, a := range all {
		a = a.Unmap()
		if specialAddress(a) {
			return nil, blocked("it has a private or special address")
		}
		if slices.Contains(own, a) {
			return nil, blocked("it leads to this server")
		}
		if a.Is4() && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return nil, blocked("it has no IPv4 address")
	}
	return out[:min(len(out), 16)], nil
}
