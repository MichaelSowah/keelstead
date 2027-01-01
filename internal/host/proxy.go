// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// The fields that a refusal about a reverse proxy can name.
const (
	fieldUpstream = management.FieldUpstream
	fieldAddress  = "address"
	fieldHealth   = "healthPath"
)

// nextForwards are the versions that a change of a running proxy can make, one
// for each address that DNS gives now. The first one is the best. Without
// another upstream or address the pin stays, and nobody asks DNS.
func (m SiteManager) nextForwards(ctx context.Context, db *inventory.Store, s site.Site, in management.ProxyChange) (out []site.Candidate, err error) {
	health := cmp.Or(in.Health, s.Health)
	if err = checkServingChoice(db, s, site.Serving{Health: health}); err != nil {
		return nil, site.InField(fieldHealth, err)
	}
	now := s.Active
	list := []site.Origin{now.Origin}
	if in.Upstream != "" || in.Address != "" {
		url := cmp.Or(site.CleanOrigin(in.Upstream), now.Origin.URL)
		if list, err = m.upstreams(ctx, db, s.Domain, url); err != nil {
			return nil, site.InField(fieldUpstream, folderRefusal(err))
		}
		list = first(list, preferred(list, now.Origin))
		if in.Address != "" {
			i := slices.IndexFunc(list, func(o site.Origin) bool { return sameAddress(o, in.Address) })
			if i < 0 {
				return nil, site.InField(fieldAddress, folderRefusal(site.OriginAddress))
			}
			list = list[i : i+1]
		}
	} else if err = m.checkDestination(ctx, db, now.Origin); err != nil {
		return nil, site.InField(fieldUpstream, folderRefusal(err))
	}
	next := site.Candidate{Host: cmp.Or(now.Host, site.SendsUpstream), Folder: now.Folder, Files: now.Files, Serving: site.Serving{Health: health}}
	if in.KeepHost != nil {
		next.Host = sends(*in.KeepHost)
	}
	for _, o := range list {
		if err = db.ReviewOrigin(s, o); err != nil {
			return nil, site.InField(fieldUpstream, folderRefusal(err))
		}
		c := next.Forwards(o, health)
		if o.URL == now.Origin.URL && o.Address != now.Origin.Address {
			c.Label = newAddressLabel(o)
		}
		out = append(out, c)
	}
	return out, nil
}

// forwardHost is the name that the next version of a proxy sends if nobody chose
// one. A proxy from before the choices stays as it is.
func forwardHost(db *inventory.Store, s site.Site, o site.Origin) (string, error) {
	ready, err := db.AppsReady()
	switch {
	case err != nil:
		return "", err
	case !ready && !o.Plain():
		return "", db.TooOld(site.OriginUpgrade)
	case !ready:
		return "", nil
	}
	like := s
	if s.Revision == 0 && s.EnvironmentName == "staging" {
		if like, err = db.StagingSource(s); err != nil {
			return "", err
		}
	}
	switch {
	case like.Active.Host != "":
		return like.Active.Host, nil
	case like.Revision > 0 && o.Plain():
		return "", nil
	case like.Revision > 0:
		return site.SendsUpstream, nil
	}
	return o.UsualHost(), nil
}

// newUpstreams are the destinations that somebody can approve for a site.
func (m SiteManager) newUpstreams(ctx context.Context, db *inventory.Store, s site.Site, url string) ([]site.Origin, error) {
	url = site.CleanOrigin(url)
	list, err := site.Lookup(m.tools.lookup).Resolve(ctx, s.Domain, url)
	if err != nil {
		return nil, err
	}
	ready, err := db.AppsReady()
	if err != nil {
		return nil, err
	}
	for _, o := range list {
		if !ready && o.Plain() {
			continue
		}
		if !ready {
			return nil, db.TooOld(site.OriginUpgrade)
		}
		if err = m.checkDestination(ctx, db, o); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func sends(keepHost bool) string {
	if keepHost {
		return site.SendsVisitor
	}
	return site.SendsUpstream
}

func newAddressLabel(o site.Origin) string { return "New address " + o.Address }

// first moves one destination to the front.
func first(list []site.Origin, o site.Origin) []site.Origin {
	return append([]site.Origin{o}, slices.DeleteFunc(slices.Clone(list), func(v site.Origin) bool { return v == o })...)
}

// sameAddress compares with what an operator typed, with or without the port.
func sameAddress(o site.Origin, typed string) bool {
	if ip, err := netip.ParseAddr(typed); err == nil {
		typed = netip.AddrPortFrom(ip, o.Port()).String()
	}
	return o.Address == typed
}

// proxyChange says what a change does to a site. version is false if the one
// online stays.
func proxyChange(s site.Site, in management.ProxyChange) (version, follow bool) {
	follow = s.Follows
	if in.Follow != nil {
		follow = *in.Follow
	}
	// A version from before the choices cannot follow anything.
	return !in.OnlyFollow() || follow && s.Active.Host == "", follow
}

func (m SiteManager) proxyReview(ctx context.Context, db *inventory.Store, s site.Site, p management.DeploymentPlan, in management.Selection, digest func(management.DeploymentPlan) string) (management.DeploymentPlan, error) {
	change := *in.Proxy
	if s.Type != "proxy" || in.Serving() != (site.Serving{}) || in.PHP != nil || in.Static != nil || in.Restart {
		return p, agent.Refusal("invalid")
	}
	if ready, err := db.AppsReady(); err != nil {
		return p, err
	} else if !ready {
		return p, agent.Refusal("upgrade_required")
	}
	switch {
	case s.Candidate.Open():
		return p, agent.Refusal("candidate_pending")
	case s.Revision == 0:
		return p, agent.Refusal("deployment_required")
	case s.Stopped:
		return p, agent.Refusal("site_stopped")
	}
	version, follow := proxyChange(s, change)
	list := []site.Candidate{s.Active}
	if version {
		var err error
		if list, err = m.nextForwards(ctx, db, s, change); err != nil {
			return p, err
		}
	}
	now := management.TargetOf(s.Active, s.Health, s.Follows)
	p.Reload = version && !s.HasForwards()
	for _, c := range list {
		next := management.TargetOf(c, s.As(c).Health, follow)
		if change.Follow != nil && follow && !next.CanFollow {
			return p, folderRefusal(site.OriginFollow)
		}
		if next == now {
			return p, agent.Refusal("same_release")
		}
		p.Proxy = &management.ProxyReview{Current: &now, Next: next, Version: version}
		p.Exposes = s.Mode == "public" && (next.Local || next.Private) && c.Origin != s.Active.Origin
		p.Origin, p.Address = c.Origin.URL, c.Origin.Address
		p.Plan = digest(p)
		// Only the reviewed address may match, in whatever order DNS answers.
		if in.ReviewedPlan == "" || in.ReviewedPlan == p.Plan {
			return p, nil
		}
	}
	return management.DeploymentPlan{}, agent.Refusal("stale_plan")
}

// ChangeProxy gives a running proxy another destination, address, health path or
// name to send. The service has to answer first. approved is the origin that the
// operator reviewed: nobody asks DNS again.
func (m SiteManager) ChangeProxy(ctx context.Context, domain string, in management.ProxyChange, approved site.Origin, expected int64) error {
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if s.Type != "proxy" || s.Revision != expected || s.Revision == 0 || s.Stopped {
			return errors.New("active revision changed")
		}
		version, follow := proxyChange(s, in)
		if version {
			health := cmp.Or(in.Health, s.Health)
			c := site.Candidate{Host: cmp.Or(s.Active.Host, site.SendsUpstream), Folder: s.Active.Folder, Files: s.Active.Files, Serving: site.Serving{Health: health}}
			if in.KeepHost != nil {
				c.Host = sends(*in.KeepHost)
			}
			if c.Label = in.Label; c.Label == "" && approved.URL == s.Active.Origin.URL && approved.Address != s.Active.Origin.Address {
				c.Label = newAddressLabel(approved)
			}
			if err := m.switchForward(ctx, db, s, c.Forwards(approved, health)); err != nil {
				return err
			}
			var err error
			if s, err = db.Site(domain); err != nil {
				return err
			}
		}
		if in.Follow == nil {
			return nil
		}
		return folderRefusal(db.Follow(s, follow))
	})
}

// Follow switches whether a proxy takes a new address of its service itself.
func (m SiteManager) Follow(ctx context.Context, domain string, on bool) error {
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if s.Revision == 0 {
			return errors.New("no active deployment")
		}
		return db.Follow(s, on)
	})
}

// switchForward puts one version of a proxy online if its service answers. The
// approval of the destination is part of the change, so it goes back with it.
func (m SiteManager) switchForward(ctx context.Context, db *inventory.Store, s site.Site, c site.Candidate) (err error) {
	if err = m.checkDestination(ctx, db, c.Origin); err != nil {
		return folderRefusal(err)
	}
	if err = m.checkFiles(ctx, s, c); err != nil {
		return folderRefusal(err)
	}
	undo, err := approveFor(db, s, c.Origin)
	if err != nil {
		return folderRefusal(err)
	}
	if s.Candidate, err = db.BeginForward(s, c); err != nil {
		return undo(err)
	}
	if err = m.askService(ctx, db, s); err == nil {
		err = m.publish(ctx, db, s, s.Mode, inventory.RuntimeOp, nil)
	}
	if err == nil {
		return nil
	}
	return undo(m.settleSwitch(db, nil, s, err))
}

// approveFor approves a destination for one switch. undo gives the approval back
// that was there before, unless the switch happened or nobody knows yet.
func approveFor(db *inventory.Store, s site.Site, o site.Origin) (undo func(error) error, err error) {
	before, err := db.PreviousOriginAddress(s, o.URL)
	if err == nil {
		err = db.ApproveOrigin(s, o)
	}
	return func(cause error) error {
		if before == "" || before == o.Address || requireSettled(db) != nil {
			return cause
		}
		if now, err := db.Site(s.Domain); err != nil || now.Revision != s.Revision {
			return cause
		}
		return errors.Join(cause, db.ApproveOrigin(s, site.Origin{URL: o.URL, Address: before}))
	}, err
}

type rollbackKey struct{}

// rememberTarget keeps the address of one rollback, so that the review and the
// switch cannot get different answers from DNS.
func rememberTarget(ctx context.Context) context.Context {
	if ctx.Value(rollbackKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, rollbackKey{}, new(site.Candidate))
}

// usableTarget gives an earlier version of a proxy the address that it can use
// today: its own one if DNS still gives it or if it is still the approved one. A
// site that follows its upstream takes another one, and any other site only one
// that somebody approved.
func (m SiteManager) usableTarget(ctx context.Context, db *inventory.Store, s site.Site, c site.Candidate) (site.Candidate, error) {
	if !s.HasForwards() {
		return c, nil
	}
	kept, _ := ctx.Value(rollbackKey{}).(*site.Candidate)
	if kept != nil && kept.ID == c.ID {
		return *kept, m.checkDestination(ctx, db, kept.Origin)
	}
	o, err := m.usableOrigin(ctx, db, s, c.Origin)
	if err != nil {
		return c, err
	}
	if o != c.Origin {
		c.Label = newAddressLabel(o)
		c = c.Forwards(o, s.As(c).Health)
	}
	if kept != nil {
		*kept = c
	}
	return c, nil
}

// checkTarget asks the service of an earlier version. Its address can be a new
// one, which only the rollback itself approves.
func (m SiteManager) checkTarget(ctx context.Context, db *inventory.Store, s site.Site, c site.Candidate) error {
	if !s.HasForwards() {
		return m.checkArtifact(ctx, db, s, c)
	}
	if err := m.checkFiles(ctx, s, c); err != nil {
		return err
	}
	if err := db.ReviewOrigin(s, c.Origin); err != nil {
		return folderRefusal(err)
	}
	return m.probeOrigin(ctx, db, s.As(c), c)
}

func (m SiteManager) usableOrigin(ctx context.Context, db *inventory.Store, s site.Site, o site.Origin) (site.Origin, error) {
	approved, err := db.Approved(s, o.URL)
	if err != nil {
		approved = site.Origin{}
	}
	list, err := m.upstreams(ctx, db, s.Domain, o.URL)
	switch {
	case errors.Is(err, site.OriginDNS) && approved == o:
		return o, m.checkDestination(ctx, db, o)
	case err != nil:
		return o, err
	case slices.Contains(list, o):
		return o, nil
	}
	follows, err := db.WantsFollow(s)
	if err != nil {
		return o, err
	}
	if follows && o.CanFollow() {
		if !o.SameNetwork(list[0]) {
			return o, site.OriginNetwork
		}
		// Always the same one of them: DNS changes the order.
		return slices.MinFunc(list, func(a, b site.Origin) int { return cmp.Compare(a.Address, b.Address) }), nil
	}
	if slices.Contains(list, approved) {
		return approved, nil
	}
	if approved == o {
		return o, m.checkDestination(ctx, db, o)
	}
	return o, site.OriginChanged
}

// askService asks the service of a waiting version, and notes what it said.
func (m SiteManager) askService(ctx context.Context, db *inventory.Store, s site.Site) error {
	err := m.tools.upstream.Ask(ctx, s.Candidate, s.As(s.Candidate))
	if err == nil {
		return nil
	}
	var said *site.StatusError
	status := 0
	if errors.As(err, &said) {
		status = said.Status
	}
	return errors.Join(folderRefusal(err), db.SaveFailure(s.Candidate, inventory.ReadinessFailure(status)))
}

// proxySettings are what Runtime settings show. A site without a version has
// none.
func (m SiteManager) proxySettings(db *inventory.Store, s site.Site) (*management.ProxySettings, error) {
	if s.Type != "proxy" || s.Revision == 0 {
		return nil, nil
	}
	ready, err := db.AppsReady()
	if err != nil {
		return nil, err
	}
	out := &management.ProxySettings{ProxyTarget: management.TargetOf(s.Active, s.Health, s.Follows), Host: s.Active.Origin.Name(), Editable: ready && !s.Stopped}
	if out.Previous, out.ChangedAt, err = db.LastAddress(s); err != nil {
		return nil, err
	}
	out.Found, err = foundAddress(db, s)
	return out, err
}

// foundAddress is nil if DNS gave no other address for what is online.
func foundAddress(db *inventory.Store, s site.Site) (*management.FoundAddress, error) {
	n, err := db.ProxyNews(s)
	if err != nil || n.Next == "" && n.Problem == "" || s.Revision == 0 || s.Stopped || (site.Origin{URL: n.URL, Address: n.Address}) != s.Active.Origin {
		return nil, err
	}
	if s.Follows && n.Problem == "" {
		return nil, nil // It takes the address itself at the next check.
	}
	return &management.FoundAddress{Host: s.Active.Origin.Name(), Current: n.Address, Address: n.Next, Since: n.Since.UTC().Format(time.RFC3339), Problem: n.Problem}, nil
}

// exposes reports whether visitors from the internet would reach a service that
// is not on it.
func exposes(mode string, o site.Origin) bool {
	return mode == "public" && (o.Local() || o.Private())
}
