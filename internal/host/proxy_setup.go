// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"slices"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// forward is the version that the form of a reverse proxy asks for.
func (f plannedForm) forward(o site.Origin) site.Candidate {
	host := o.UsualHost()
	if f.KeepHost != nil {
		host = sends(*f.KeepHost)
	}
	return site.Candidate{Host: host}.Forwards(o, f.Health)
}

// reviewForward shows where a new proxy will send visitors: to the address that
// the form showed. Only a later try may take another one. With a reviewed plan,
// only the address of that plan counts, in whatever order DNS answers.
func (m SiteManager) reviewForward(ctx context.Context, db *inventory.Store, s site.Site, f plannedForm, p *management.DeploymentPlan, reviewed string, digest func(management.DeploymentPlan) string) error {
	list, err := m.newUpstreams(ctx, db, s, f.Upstream)
	if err != nil {
		return site.InField(fieldUpstream, folderRefusal(err))
	}
	i := slices.IndexFunc(list, func(o site.Origin) bool { return sameAddress(o, f.Shown) })
	switch {
	case i >= 0:
		list = first(list, list[i])
	case f.Shown != "" && reviewed == "" && p.Action == "setup":
		return site.InField(fieldUpstream, folderRefusal(site.OriginAddress))
	default:
		list = first(list, preferred(list, site.Origin{}))
	}
	if f.Follow && !list[0].CanFollow() {
		return folderRefusal(site.OriginFollow)
	}
	for _, o := range list {
		if err = db.ReviewOrigin(s, o); err != nil {
			return site.InField(fieldUpstream, folderRefusal(err))
		}
		c := f.forward(o)
		p.Proxy = &management.ProxyReview{Next: management.TargetOf(c, f.Health, f.Follow), Version: true}
		p.Origin, p.Address, p.Release, p.Exposes = o.URL, o.Address, c.Digest, exposes(p.Visibility, o)
		if p.Plan = digest(*p); reviewed == "" || reviewed == p.Plan {
			return nil
		}
		p.Plan = ""
	}
	return agent.Refusal("stale_plan")
}

// forward approves the reviewed destination and prepares the first version.
func (x setupRun) forward(ctx context.Context, s site.Site) (site.Candidate, error) {
	o := *x.form.Origin
	if err := x.m.checkDestination(ctx, x.db, o); err != nil {
		return site.Candidate{}, folderRefusal(err)
	}
	if err := x.db.ApproveOrigin(s, o); err != nil {
		return site.Candidate{}, folderRefusal(err)
	}
	keep := x.form.forward(o).Host == site.SendsVisitor
	out, err := x.m.PrepareRelease(ctx, s.Domain, DirectRelease{Kind: s.Type, Input: o.URL, Health: s.Health, KeepHost: &keep})
	return out.Candidate, err
}
