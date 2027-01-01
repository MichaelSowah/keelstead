// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	proxyPeriod = 5 * time.Minute
	// In one day a proxy takes this many addresses by itself while the one in
	// use still answers, and more of them if it does not. Some names give other
	// addresses each minute, and every change is a version.
	steadyChanges = 3
	neededChanges = 12
	// One check asks this many new addresses at most.
	newAddresses = 4
)

// followQueue is the queue of the agent.
type followQueue interface {
	Accepts() bool
	SubmitFollow(agent.Request) (agent.Job, error)
}

func (m SiteManager) watchProxies(ctx context.Context, tick <-chan time.Time, q followQueue) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			_ = m.checkProxies(ctx, q)
		}
	}
}

// checkProxies compares the address of each running proxy with DNS. While the
// queue is paused it asks nobody: somebody upgrades this server.
func (m SiteManager) checkProxies(ctx context.Context, q followQueue) error {
	if !q.Accepts() {
		return nil
	}
	var items []site.Site
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		ready, err := db.AppsReady()
		if err != nil || !ready {
			return err
		}
		items, err = db.Sites()
		return err
	})
	var failed []error
	for _, s := range items {
		if _, numeric := netip.ParseAddr(s.Active.Origin.Name()); s.Type != "proxy" || s.Revision == 0 || s.Stopped || s.Candidate.Open() || numeric == nil || s.Active.Origin.Local() {
			continue
		}
		if ctx.Err() != nil || !q.Accepts() {
			break
		}
		one, cancel := context.WithTimeout(ctx, 30*time.Second)
		failed = append(failed, m.checkProxy(one, s, q))
		cancel()
	}
	return errors.Join(err, errors.Join(failed...))
}

// checkProxy does nothing if DNS does not answer, or while the address in use is
// still one of its answers and works.
func (m SiteManager) checkProxy(ctx context.Context, s site.Site, q followQueue) error {
	var before inventory.ProxyNews
	list, wrong := site.Lookup(m.tools.lookup).Resolve(ctx, s.Domain, s.Active.Origin.URL)
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (err error) {
		if before, err = db.ProxyNews(s); err != nil || wrong != nil {
			return err
		}
		for _, o := range list {
			if !s.Active.Origin.SameNetwork(o) {
				wrong = site.OriginNetwork
			} else {
				wrong = m.checkDestination(ctx, db, o)
			}
			if wrong != nil {
				break
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	now := m.proxyTime()
	next := inventory.ProxyNews{URL: s.Active.Origin.URL, Address: s.Active.Origin.Address}
	if before.URL == next.URL {
		next.Taken = slices.DeleteFunc(slices.Clone(before.Taken), func(t time.Time) bool { return now.Sub(t) >= 24*time.Hour })
		if len(next.Taken) == len(before.Taken) {
			next.Taken = before.Taken
		}
	}
	if before.URL != next.URL || before.Address != next.Address {
		before = inventory.ProxyNews{URL: next.URL, Address: next.Address, Taken: before.Taken}
	}
	var code site.OriginError
	take := false
	switch {
	case errors.Is(wrong, site.OriginDNS), errors.Is(wrong, site.OriginUnknown):
		return nil
	case errors.As(wrong, &code):
		next.Problem = string(code)
	case wrong != nil:
		return wrong // Docker does not answer, so nobody can tell.
	default:
		take = m.newAddress(ctx, s, list, before, &next, now)
	}
	if next.Next != "" || next.Problem != "" {
		next.Since = now
		if !before.Since.IsZero() && (before.Next != "" || before.Problem != "") {
			next.Since = before.Since
		}
	}
	if err = m.saveNews(ctx, s, before, next, q); err != nil || !take {
		return err
	}
	_, err = q.SubmitFollow(agent.Request{ID: uuid.NewString(), Operation: agent.FollowAddress, Domain: s.Domain, ExpectedRevision: s.Revision, Upstream: next.Next})
	return err
}

// newAddress looks for an address that works instead of the one in use, and
// decides whether the site takes it now. Every address obeys the rules already.
func (m SiteManager) newAddress(ctx context.Context, s site.Site, list []site.Origin, before inventory.ProxyNews, next *inventory.ProxyNews, now time.Time) bool {
	here := slices.Contains(list, s.Active.Origin)
	_, err := m.asks(ctx, s, s.Active.Origin)
	var said *site.StatusError
	answers := err == nil || errors.As(err, &said)
	if here && answers {
		return false
	}
	others := slices.DeleteFunc(slices.Clone(list), func(o site.Origin) bool { return o == s.Active.Origin })
	// The one from the last check first. DNS changes the order.
	slices.SortFunc(others, func(a, b site.Origin) int {
		if (a.Address == before.Next) != (b.Address == before.Next) {
			if a.Address == before.Next {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Address, b.Address)
	})
	if !s.Active.Origin.CanFollow() {
		// Only an operator decides that another machine of a private network is
		// the same service. Until then nothing connects to it.
		if len(others) > 0 {
			next.Next = others[0].Address
		}
		return false
	}
	problem := ""
	for _, o := range others[:min(len(others), newAddresses)] {
		code, err := m.asks(ctx, s, o)
		if err != nil {
			problem = cmp.Or(problem, code)
			continue
		}
		next.Next = o.Address
		if !s.Follows {
			return false
		}
		limit := neededChanges
		if answers {
			limit = steadyChanges
		}
		if len(next.Taken) >= limit {
			next.Problem = string(site.OriginUnsteady)
			return false
		}
		// While nothing is broken, an address has to be there twice.
		return !answers || before.Next == o.Address
	}
	if !here && len(others) > 0 {
		next.Next, next.Problem = others[0].Address, problem
	}
	return false
}

// asks sends one request for the health path to an address of the same service.
func (m SiteManager) asks(ctx context.Context, s site.Site, o site.Origin) (string, error) {
	c := s.Active
	c.Origin = o
	err := m.tools.upstream.Ask(ctx, c, s)
	code := site.OriginUnreachable
	errors.As(err, &code)
	if errors.Is(err, site.OriginStatus) {
		code = site.OriginStatus
	}
	return string(code), err
}

// saveNews writes only what changed, and only while the same version is online.
func (m SiteManager) saveNews(ctx context.Context, s site.Site, before, next inventory.ProxyNews, q followQueue) error {
	a, err := json.Marshal(before)
	if err != nil {
		return err
	}
	b, err := json.Marshal(next)
	if err != nil || string(a) == string(b) {
		return err
	}
	short, cancel := context.WithTimeout(asCaller(ctx, agentWriter), 5*time.Second)
	defer cancel()
	return m.inventoryContext(short, true, func(db *inventory.Store, _ inventory.Server) error {
		if !q.Accepts() {
			return nil
		}
		now, err := db.ActiveEnvironment(ctx, s.ID)
		if err != nil || now.Revision != s.Revision {
			return err
		}
		return db.SaveProxyNews(s, next)
	})
}

// followAddress puts a new address of the same service online. It trusts nothing
// from the check that asked for it: DNS, the rules, the certificate and the
// health path all have to agree again.
func (m SiteManager) followAddress(ctx context.Context, domain, address string, expected int64) error {
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if s.Type != "proxy" || s.Revision != expected || s.Revision == 0 || s.Stopped || !s.Follows {
			return errors.New("active revision changed")
		}
		list, err := m.upstreams(ctx, db, s.Domain, s.Active.Origin.URL)
		if err != nil {
			return folderRefusal(err)
		}
		o := site.Origin{URL: s.Active.Origin.URL, Address: address}
		if !s.Active.Origin.SameNetwork(o) {
			return folderRefusal(site.OriginNetwork)
		}
		if !slices.Contains(list, o) || o == s.Active.Origin {
			return folderRefusal(site.OriginAddress)
		}
		n, err := db.ProxyNews(s)
		if err != nil {
			return err
		}
		if n.URL != o.URL {
			n = inventory.ProxyNews{}
		}
		// Also counted if the service does not answer, so that this ends.
		n.URL, n.Address, n.Next = o.URL, s.Active.Origin.Address, address
		n.Taken = append(n.Taken, m.proxyTime())
		if err = db.SaveProxyNews(s, n); err != nil {
			return err
		}
		c := s.Active
		next := site.Candidate{Host: c.Host, Folder: c.Folder, Files: c.Files, Serving: site.Serving{Health: s.Health}, Label: newAddressLabel(o)}
		return m.switchForward(ctx, db, s, next.Forwards(o, s.Health))
	})
}

func (m SiteManager) proxyTime() time.Time {
	clock := m.tools.clock
	if clock == nil {
		clock = time.Now
	}
	return clock().UTC().Truncate(time.Second)
}
