// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// ownPorts says what listens on this server. Only tests replace it.
type ownPorts struct {
	addresses func() ([]netip.Addr, error)
	listeners func(port uint16) ([]string, error)
}

// networkInspector knows the networks of every container on this server.
type networkInspector interface {
	portInspector
	Networks(context.Context) ([]netip.Prefix, error)
}

// checkDestination refuses what the rules of site.Origin cannot know: which
// ports and networks this server uses itself, and the rules again. It connects to nothing. Call it
// before each use, because a port can get another owner.
func (m SiteManager) checkDestination(ctx context.Context, db *inventory.Store, o site.Origin) error {
	if err := o.Validate(""); err != nil {
		return err
	}
	pin, err := netip.ParseAddrPort(o.Address)
	if err != nil {
		return site.OriginInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// Another site of this server has its own rules and passwords for visitors.
	if pin.Port() == 80 || pin.Port() == 443 {
		if _, err := netip.ParseAddr(o.Name()); err != nil && o.Name() != "localhost" {
			if taken, err := db.DomainTaken(ctx, o.Name()); err != nil {
				return err
			} else if taken {
				return site.OriginForbidden
			}
		}
	}
	addresses := m.tools.reaches.addresses
	if addresses == nil {
		addresses = ownAddresses
	}
	own, err := addresses()
	if err != nil {
		return errors.Join(agent.Refusal("unavailable"), err)
	}
	here := o.Local() || slices.Contains(own, pin.Addr())
	if !here && !o.Private() {
		return nil
	}
	if here && site.ReservedPort(pin.Port()) {
		return site.OriginForbidden
	}
	if m.connect == nil {
		return agent.Refusal("unavailable")
	}
	d, err := m.connect()
	if err != nil {
		return errors.Join(agent.Refusal("unavailable"), err)
	}
	defer d.Close()
	reader, ok := d.(networkInspector)
	if !ok {
		return agent.Refusal("unavailable")
	}
	// An address of this server can also lie in one of these: its own end of a
	// network of containers.
	networks, err := reader.Networks(ctx)
	if err != nil {
		return errors.Join(agent.Refusal("unavailable"), err)
	}
	if slices.ContainsFunc(networks, func(p netip.Prefix) bool { return p.Contains(pin.Addr()) }) {
		return site.OriginForbidden
	}
	if !here {
		return nil
	}
	return m.freePort(ctx, db, reader, pin.Port())
}

// freePort refuses a port of this server that belongs to Keelstead, to a
// container of a site, to SSH or to a database. Docker takes the ports of the
// containers from the temporary range, so none of these can be a destination.
func (m SiteManager) freePort(ctx context.Context, db *inventory.Store, d portInspector, port uint16) error {
	raw, err := d.EphemeralRange()
	if err != nil {
		return errors.Join(agent.Refusal("unavailable"), err)
	}
	var low, high uint16
	if n, err := fmt.Sscan(raw, &low, &high); err != nil || n != 2 || low == 0 || low > high {
		return agent.Refusal("unavailable")
	}
	if port >= low && port <= high {
		return site.OriginTemporary
	}
	held, err := db.AssignedPort(ctx, port)
	if err == nil && !held {
		held, err = d.ManagedPort(ctx, port)
	}
	if err != nil {
		return errors.Join(agent.Refusal("unavailable"), err)
	}
	if held {
		return site.OriginForbidden
	}
	listeners := m.tools.reaches.listeners
	if listeners == nil {
		listeners = func(port uint16) ([]string, error) { return portOwners("/proc", port) }
	}
	names, err := listeners(port)
	if err != nil {
		return errors.Join(agent.Refusal("unavailable"), err)
	}
	if slices.ContainsFunc(names, protectedProgram) {
		return site.OriginForbidden
	}
	return nil
}

// protectedProgram knows the programs that no visitor may reach, on whatever
// port the operator put them. systemd holds the port of SSH for it.
func protectedProgram(name string) bool {
	switch name {
	case "systemd", "caddy", "postgres", "mysqld", "mariadbd", "dockerd", "containerd", "redis-server", "valkey-server", "memcached", "mongod":
		return true
	}
	return strings.HasPrefix(name, "sshd") || strings.HasPrefix(name, "keelstead")
}

// portOwners names the programs that listen on a port of this server.
func portOwners(proc string, port uint16) (names []string, err error) {
	sockets := map[string]bool{}
	for _, file := range []string{"net/tcp", "net/tcp6"} {
		data, err := os.ReadFile(filepath.Join(proc, file))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(data)) {
			f := strings.Fields(line)
			if len(f) < 10 || f[3] != "0A" { // It listens.
				continue
			}
			_, text, _ := strings.Cut(f[1], ":")
			if n, err := strconv.ParseUint(text, 16, 16); err == nil && uint16(n) == port {
				sockets["socket:["+f[9]+"]"] = true
			}
		}
	}
	if len(sockets) == 0 {
		return nil, nil
	}
	links, err := filepath.Glob(filepath.Join(proc, "[0-9]*/fd/*"))
	if err != nil {
		return nil, err
	}
	for _, link := range links {
		if to, err := os.Readlink(link); err != nil || !sockets[to] {
			continue
		}
		name, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(link)), "comm"))
		if err != nil {
			continue // It ended in between.
		}
		if s := string(bytes.TrimSpace(name)); !slices.Contains(names, s) {
			names = append(names, s)
		}
	}
	if len(names) == 0 {
		return nil, errors.New("cannot see which program listens on this port")
	}
	return names, nil
}

// upstreams asks DNS for the destinations of an address and applies every rule
// to each of them. Nothing has been connected to when it refuses.
func (m SiteManager) upstreams(ctx context.Context, db *inventory.Store, domain, url string) ([]site.Origin, error) {
	list, err := site.Lookup(m.tools.lookup).Resolve(ctx, domain, url)
	if err != nil {
		return nil, err
	}
	for _, o := range list {
		if err := m.checkDestination(ctx, db, o); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// preferred is the address in use if DNS still gives it, and the first one
// otherwise. The order of the answers means nothing.
func preferred(list []site.Origin, now site.Origin) site.Origin {
	if slices.Contains(list, now) {
		return now
	}
	return list[0]
}

// checkUse checks the destination of one version before it is used. A version
// from before the choices keeps the rules that it was approved under.
func (m SiteManager) checkUse(ctx context.Context, db *inventory.Store, c site.Candidate) error {
	if c.Host == "" {
		return m.checkLocalOrigin(ctx, db, c.Origin)
	}
	return m.checkDestination(ctx, db, c.Origin)
}

// upstreamRefusal gives a dashboard job the reason why a service did not pass.
func upstreamRefusal(err error) error {
	var status *site.StatusError
	if errors.As(err, &status) {
		return errors.Join(agent.Refusal(site.OriginStatus), err)
	}
	var code site.OriginError
	if errors.As(err, &code) {
		return errors.Join(agent.Refusal(code), err)
	}
	return err
}
