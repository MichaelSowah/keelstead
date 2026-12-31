// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// CheckUpstream says what an address is, and asks its service. Every rule comes
// before the first connection, so nobody learns from it what listens at an
// address that is forbidden. A service in the private network is only asked by
// the job, after the password, unless this site uses it already. It holds no lock
// while it waits.
func (m SiteManager) CheckUpstream(ctx context.Context, in management.UpstreamInput) (out management.UpstreamCheck, err error) {
	s := site.Site{Spec: site.Spec{Domain: in.Domain, Type: "proxy", Health: cmp.Or(in.Health, "/")}}
	host := ""
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		ready, err := db.AppsReady()
		if err != nil {
			return err
		}
		if !ready {
			return folderRefusal(db.TooOld(site.OriginUpgrade))
		}
		if in.Environment == "" {
			return nil
		}
		now, err := db.ActiveEnvironment(ctx, in.Environment)
		if err != nil {
			return err
		}
		if now.Type != "proxy" {
			return agent.Refusal("invalid")
		}
		s, host = now, now.Active.Host
		s.Health = cmp.Or(in.Health, now.Health)
		return nil
	})
	if err != nil {
		return out, err
	}
	if (site.Spec{Domain: "any.test", Type: "proxy", Health: s.Health}).Validate() != nil {
		return out, site.InField(fieldHealth, agent.Refusal("invalid"))
	}
	refused := func(err error) error { return site.InField(fieldUpstream, folderRefusal(err)) }
	// A change of something else keeps the address, also if DNS has left it.
	list := []site.Origin{s.Active.Origin}
	if url := site.CleanOrigin(in.Upstream); in.Address == "" || url != s.Active.Origin.URL || !sameAddress(s.Active.Origin, in.Address) {
		if list, err = site.Lookup(m.tools.lookup).Resolve(ctx, s.Domain, url); err != nil {
			return out, refused(err)
		}
	}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		for _, o := range list {
			if err := m.checkDestination(ctx, db, o); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return out, refused(err)
	}
	o := preferred(list, s.Active.Origin)
	if in.Address != "" {
		i := slices.IndexFunc(list, func(o site.Origin) bool { return sameAddress(o, in.Address) })
		if i < 0 {
			return out, site.InField(fieldAddress, folderRefusal(site.OriginAddress))
		}
		o = list[i]
	}
	c := site.Candidate{Host: cmp.Or(host, o.UsualHost())}
	if in.KeepHost != nil {
		c.Host = sends(*in.KeepHost)
	}
	c = c.Forwards(o, s.Health)
	out = management.UpstreamCheck{ProxyTarget: management.TargetOf(c, s.Health, false), Host: o.Name()}
	if o.Private() && o != s.Active.Origin {
		return out, nil
	}
	err = m.tools.upstream.Ask(ctx, c, s)
	var said *site.StatusError
	var code site.OriginError
	switch {
	case err == nil:
	case errors.As(err, &said):
		out.Code, out.Status, out.Path = string(site.OriginStatus), said.Status, said.Path
	case errors.As(err, &code):
		out.Code = string(code)
	default:
		out.Code = string(site.OriginUnreachable)
	}
	return out, nil
}
