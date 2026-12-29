// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// proxiedWait leaves most of a review to the check of Caddy.
const proxiedWait = 1500 * time.Millisecond

// protectionState names what a page has read. Another name, password or rule
// gives another one.
func protectionState(r siteRouting) string {
	d := r.active
	return planHash("protection-state/v1", r.site.ID, d.BasicAuth, d.OpenPaths, d.CloudflareOnly, d.BotFilter, d.IPExceptions, d.AccessRules, r.names)
}

// ManagementProtection reads everything the screens Traffic restrictions and IP
// and bot rules show.
func (m SiteManager) ManagementProtection(ctx context.Context, id string) (out management.ProtectionState, err error) {
	var networks []netip.Prefix
	err = m.readSite(ctx, id, func(db *inventory.Store, r siteRouting) error {
		d := r.active
		out = management.ProtectionState{State: protectionState(r), Rules: d.AccessRules, HTTPS: d.HTTPS, Upgrade: r.upgrade, Bots: site.FilteredBots(),
			Private: r.site.Private || r.site.Recovery, Staging: r.site.EnvironmentName == "staging", Changed: map[string]string{},
			Saved: management.Traffic{Basic: d.BasicAuth, Names: []string{}, Paths: d.OpenPaths, Cloudflare: d.CloudflareOnly, Filter: d.BotFilter, Exceptions: d.IPExceptions}}
		for _, v := range r.names {
			out.Saved.Names = append(out.Saved.Names, v.Name)
			out.Changed[v.Name] = utc(v.Changed)
		}
		for _, name := range ownNames(r.site) {
			out.Domains = append(out.Domains, management.ProxiedName{Name: name})
		}
		var e error
		networks, e = cloudflareNetworks(db)
		return e
	})
	if err == nil && !out.Private && !out.Staging {
		m.proxied(ctx, out.Domains, networks)
	}
	return out, err
}

// proxied asks DNS for all names at once. A name leads to Cloudflare when every
// address of it does.
func (m SiteManager) proxied(ctx context.Context, names []management.ProxiedName, networks []netip.Prefix) {
	look := m.tools.lookup
	if look == nil {
		look = func(ctx context.Context, name string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", name+".")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, proxiedWait)
	defer cancel()
	var wait sync.WaitGroup
	for i := range names {
		n := &names[i]
		wait.Go(func() {
			found, err := look(ctx, n.Name)
			var missing *net.DNSError
			if err != nil && !(errors.As(err, &missing) && missing.IsNotFound) {
				n.Unknown = true
				return
			}
			n.Proxied = len(found) > 0 && !slices.ContainsFunc(found, func(a netip.Addr) bool {
				return !slices.ContainsFunc(networks, func(p netip.Prefix) bool { return p.Contains(a.Unmap()) })
			})
		})
	}
	wait.Wait()
}

// protectionChange is a change of the rules on visitors that can be applied.
type protectionChange struct {
	siteRouting
	route    *site.Route
	code     int
	document management.RoutingDocument
	visitors inventory.VisitorChange
	changes  []string
	loosens  []string
}

func (m SiteManager) protectionChange(db *inventory.Store, s site.Site, in management.Selection) (c protectionChange, err error) {
	const invalid = agent.Refusal("invalid")
	if c.siteRouting, err = readRouting(db, s); err != nil {
		return c, err
	}
	if c.upgrade != "" {
		return c, &management.RoutingError{Code: "upgrade_required", Command: c.upgrade}
	}
	if s.Private || s.Recovery || in.Protection == nil {
		return c, invalid // Behind the sign-in of the dashboard.
	}
	if in.Protection.State != protectionState(c.siteRouting) {
		return c, agent.Refusal("stale_plan")
	}
	if err = c.change(in); err != nil {
		return c, err
	}
	c.document = c.active
	in.Protection.Change(&c.document)
	if s.EnvironmentName == "staging" {
		// Its visitors come from the server itself, so these would do nothing.
		if d := c.document; d.CloudflareOnly || len(d.IPExceptions) > 0 || slices.ContainsFunc(d.AccessRules, func(x management.AccessRule) bool { return x.Type != "Bot" }) {
			return c, invalid
		}
	}
	c.siteRouting.names = c.after()
	if c.route, c.code, err = c.checked(c.document); err != nil {
		return c, err
	}
	c.changes = append(management.RoutingChanges(c.active, c.document), c.changes...)
	if len(c.changes) == 0 {
		return c, invalid
	}
	c.loosens = append(c.loosened(c.route), c.loosens...)
	return c, nil
}

// change finds out what happens to the names.
func (c *protectionChange) change(in management.Selection) error {
	t := in.Protection.Traffic
	if t == nil {
		c.visitors.All = true
		if len(in.Logins) > 0 {
			return agent.Refusal("invalid")
		}
		return nil
	}
	c.visitors.Keep = t.Names
	saved := func(name string) bool {
		return slices.ContainsFunc(c.names, func(v inventory.Visitor) bool { return v.Name == name })
	}
	for _, v := range c.names {
		if !slices.Contains(t.Names, v.Name) {
			c.changes = append(c.changes, "Removed visitor "+v.Name)
		}
	}
	for _, name := range t.Names {
		at := slices.IndexFunc(in.Logins, func(v management.VisitorLogin) bool { return v.Name == name })
		if at < 0 {
			if !saved(name) {
				return &management.RoutingError{Code: "password_missing", Field: "passwords"}
			}
			continue
		}
		what := "Added visitor " + name
		if saved(name) {
			what = "New password for visitor " + name
		}
		c.changes, c.loosens = append(c.changes, what), append(c.loosens, what)
		c.visitors.Logins = append(c.visitors.Logins, inventory.VisitorLogin{Name: name, Hash: in.Logins[at].Hash})
	}
	if len(c.visitors.Logins) != len(in.Logins) {
		return agent.Refusal("invalid")
	}
	return nil
}

// after are the names once the change is done.
func (c protectionChange) after() (out []inventory.Visitor) {
	if c.visitors.All {
		return c.names
	}
	for _, name := range c.visitors.Keep {
		out = append(out, inventory.Visitor{Name: name})
	}
	return out
}

// protectionPlan reviews a change of the rules on visitors. The same function
// runs again under the host lock before the change.
func (m SiteManager) protectionPlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	c, err := m.protectionChange(db, s, in)
	if err != nil {
		return p, err
	}
	p.Changes, p.Loosens = c.changes, c.loosens
	next := s
	next.Route = c.route
	before, after, err := renderChange(db, next)
	if err != nil {
		return p, err
	}
	p.Reload = s.Revision > 0
	if p.CurrentLines, err = c.lines(s.Route); err != nil {
		return p, err
	}
	if p.Lines, err = c.lines(c.route); err != nil {
		return p, err
	}
	hashes := sha256.New()
	for _, v := range c.visitors.Logins {
		fmt.Fprintf(hashes, "%s\x00%s\x00", v.Name, v.Hash)
	}
	b.Action = ""
	p.Plan = planHash("protection/v1", b, p, s.Spec, s.Route, c.route, c.code, s.Mode, in.Protection, hashes.Sum(nil))
	if in.ReviewedPlan != "" {
		return p, nil
	}
	// Later the file is checked again, right before it is used.
	if !bytes.Equal(before.File, after.File) || len(c.visitors.Logins) > 0 {
		if err = m.tryRoute(ctx, db, next, c.visitors, after); err != nil {
			return p, err
		}
	}
	if c.document.CloudflareOnly && !c.active.CloudflareOnly {
		networks, err := cloudflareNetworks(db)
		if err != nil {
			return p, err
		}
		for _, name := range ownNames(s) {
			p.NotProxied = append(p.NotProxied, management.ProxiedName{Name: name})
		}
		m.proxied(ctx, p.NotProxied, networks)
		p.NotProxied = slices.DeleteFunc(p.NotProxied, func(n management.ProxiedName) bool { return n.Proxied })
	}
	return p, nil
}

// saveProtection puts a reviewed change into use, and into a draft of the
// Routing tab that waits. That draft would otherwise undo it.
func (m SiteManager) saveProtection(ctx context.Context, domain string, in management.Selection) error {
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		c, err := m.protectionChange(db, s, in)
		if err != nil {
			return err
		}
		key, err := os.ReadFile(m.host.key())
		if err != nil {
			return err
		}
		defer clear(key)
		_, err = m.applyRoute(ctx, db, s, routeEdit{operation: inventory.RoutingOperation, route: c.route, visitors: &c.visitors,
			commit: func(tx *sql.Tx) error {
				return errors.Join(inventory.SetRedirectCode(tx, s.ID, c.code), c.visitors.Save(tx, s, key))
			}})
		if err != nil {
			return fmt.Errorf("%w: %w", routeFailed, err)
		}
		_ = m.host.withActivity(func(a *activity.Store) error { return keepInDraft(a, s, in.Protection.Change, c.document) })
		return nil
	})
}

func keepInDraft(a *activity.Store, s site.Site, change func(*management.RoutingDocument), active management.RoutingDocument) error {
	saved, err := a.Draft(s.ID)
	if err != nil || len(saved.Document) == 0 {
		return err
	}
	d, err := management.ParseRoutingDocument(saved.Document, s.Type)
	if err != nil {
		return err
	}
	change(&d)
	var text []byte
	if !d.Same(active) {
		if text, err = d.Text(); err != nil {
			return err
		}
	}
	_, err = a.SaveDraft(s.ID, saved.Number, text, time.Now())
	return err
}

func (m SiteManager) tryRoute(ctx context.Context, db *inventory.Store, s site.Site, visitors inventory.VisitorChange, to routing.Config) error {
	p, err := m.protectionOf(db, s, visitors)
	defer p.Clear()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, checkWait)
	defer cancel()
	if s.Route.Guarded() {
		router, ok := m.router.(protectRouter)
		if !ok {
			return errNoProtection
		}
		err = router.TryProtected(ctx, to, p)
	} else if caddy, ok := m.router.(routeTrier); ok {
		err = caddy.Try(ctx, to)
	} else {
		return errors.New("this router cannot check a configuration")
	}
	if errors.Is(err, routing.ErrRejected) {
		return routeFailed
	}
	return err
}
