// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

const publishOp = "site.publish"

// PutOnline replaces the temporary address of a private site with its first
// public name. The same release starts under the new name beside the private
// one, which serves until HTTPS works. A restored private site also gets its
// normal network and all of its settings back here.
func (m SiteManager) PutOnline(ctx context.Context, domain, address string, expected int64) error {
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) (err error) {
		if s.Revision != expected {
			return errors.New("active revision changed")
		}
		if s.Candidate.Open() || s.Active.Config != s.Config {
			return errors.New("resolve the pending deployment or settings before going online")
		}
		next, err := db.PublishTarget(s, address)
		if err != nil {
			return err
		}
		next.Mode = setupMode(address)
		if err = routing.CheckMode(address, next.Mode); err != nil {
			return err
		}
		if s.Direct() {
			return m.staticOnline(ctx, db, s, address, next.Mode)
		}
		if err = m.requireServices(); err != nil {
			return err
		}
		docker, err := m.connect()
		if err != nil {
			return err
		}
		defer docker.Close()
		if err = m.addressBackup(ctx, db, s); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, moveTime(s))
		defer cancel()
		if err = checkNewRelease(ctx, db, docker, next); err != nil {
			return err
		}
		if next.Candidate, err = db.BeginPublish(s, address); err != nil {
			return err
		}
		defer func() { err = m.endMove(ctx, db, s, err) }()
		next.Candidate.ImageID = s.Active.ImageID
		if s.Candidate, err = m.launchMoved(ctx, db, docker, s, next); err != nil {
			return err
		}
		if err = m.publishAs(ctx, db, s, address, next.Mode, publishOp, docker); err != nil {
			return m.dropSwitch(db, docker, s, err)
		}
		return nil
	})
}

// staticOnline does it for a static site: the same files, without a container.
func (m SiteManager) staticOnline(ctx context.Context, db *inventory.Store, s site.Site, address, mode string) (err error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err = m.checkArtifact(ctx, db, s, s.Active); err != nil {
		return err
	}
	if s.Candidate, err = db.BeginPublish(s, address); err != nil {
		return err
	}
	if err = m.publishAs(ctx, db, s, address, mode, publishOp, nil); err != nil {
		return m.dropSwitch(db, nil, s, err)
	}
	return nil
}

// closePreview takes the temporary address away. It runs once the change is
// saved, so HTTPS already works on the public name, and before the release
// behind the temporary address stops. A repair repeats it.
func (m SiteManager) closePreview(ctx context.Context, db *inventory.Store, p inventory.Change, s site.Site) error {
	open, closed, err := previewRoutes(db, p, s)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err = m.router.Restore(ctx, open, closed, s); err != nil {
		return fmt.Errorf("site online, temporary address not closed yet; run keelstead site reconcile: %w", err)
	}
	return nil
}

// previewRoutes returns the routes with and without the temporary address of a
// site that has just gone online.
func previewRoutes(db *inventory.Store, p inventory.Change, s site.Site) (open, closed routing.Config, err error) {
	if p.Previous == "" || s.Private || s.Revision != p.Revision || s.Active.ID != p.CandidateID {
		return open, closed, errors.New("inconsistent route journal")
	}
	old := s
	old.Private, old.Domain, old.Mode, old.Revision = true, p.Previous, "local", p.Revision-1
	if old.Active, _, err = db.Deployment(s, old.Revision); err != nil {
		return
	}
	closed, open, err = renderChange(db, s, old)
	return
}

// dropSwitch removes a release that was made for one switch, once the switch
// is certain not to have happened.
func (m SiteManager) dropSwitch(db *inventory.Store, d candidateEngine, s site.Site, cause error) error {
	// Do not guess the commit outcome. If reverting HTTPS already finished,
	// remove the new release before releasing the writer.
	if p, err := db.PendingRoute(); err == nil && p.ID == "" {
		if prior, err := db.Site(s.Domain); err == nil && prior.ID == s.ID && prior.Revision == s.Revision && prior.Candidate.ID == s.Candidate.ID {
			if prior.Direct() {
				return errors.Join(cause, db.DiscardArtifact(prior))
			}
			if _, renamed, e := db.OneSwitch(prior.Candidate.ID); e != nil {
				return errors.Join(cause, e)
			} else if renamed {
				prior.Recovery = false
			}
			return errors.Join(cause, m.removeCandidate(db, d, prior, "failed"))
		}
	}
	return fmt.Errorf("switch incomplete; inspect status and run site reconcile: %w", cause)
}

func (m SiteManager) publishReview(ctx context.Context, db *inventory.Store, s site.Site, p *management.DeploymentPlan, address string) error {
	mode := setupMode(address)
	name, err := site.Domain(address)
	if err != nil || name != address || !s.Private || site.CheckCustomerDomain(address) != nil || routing.CheckMode(address, mode) != nil {
		return agent.Refusal("invalid")
	}
	switch {
	case s.Revision == 0 || s.Container() && s.Allows(s.Active.Image) != nil:
		return agent.Refusal("stale_plan")
	case s.Stopped:
		return agent.Refusal("site_stopped")
	case s.Candidate.Open():
		return agent.Refusal("candidate_pending")
	case s.Active.Config != s.Config:
		return agent.Refusal("settings_pending")
	}
	if held, err := db.SetupHolds(s); err != nil {
		return err
	} else if held {
		return agent.Refusal("setup_pending")
	}
	if _, err = db.PublishTarget(s, address); errors.Is(err, site.ErrConflict) {
		return agent.Refusal("domain_taken")
	} else if err != nil {
		return err
	}
	points := m.tools.points
	if points == nil {
		points = domainPoints
	}
	if p.DNS, err = points(ctx, address); err != nil {
		return agent.Refusal("dns_unavailable")
	}
	p.NewDomain, p.Visibility = address, mode
	return nil
}

// domainPoints looks the name up as a visitor would. Names under .test never
// leave this server.
func domainPoints(ctx context.Context, name string) (string, error) {
	if setupMode(name) == "local" {
		return "here", nil
	}
	found, err := publicAddresses(ctx, name)
	if err != nil {
		return "", err
	}
	own, err := interfaceAddresses()
	if err != nil {
		return "", err
	}
	return pointsTo(found, own), nil
}

// publicAddresses is empty for a name without an address.
func publicAddresses(ctx context.Context, name string) ([]netip.Addr, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// The final dot keeps the search domains of this server out of it.
	found, err := net.DefaultResolver.LookupNetIP(ctx, "ip", strings.TrimSuffix(name, ".")+".")
	var missing *net.DNSError
	if err != nil && !(errors.As(err, &missing) && missing.IsNotFound) {
		return nil, err
	}
	return found, nil
}

func interfaceAddresses() (own []netip.Addr, err error) {
	list, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok {
				own = append(own, ip)
			}
		}
	}
	return own, nil
}

// pointsTo answers "here" only when every address is one of this server's. A
// proxy, or a server behind address translation, is "elsewhere".
func pointsTo(found, own []netip.Addr) string {
	if len(found) == 0 {
		return "missing"
	}
	for _, a := range found {
		a = a.Unmap()
		if !a.IsGlobalUnicast() || !slices.ContainsFunc(own, func(o netip.Addr) bool { return o.Unmap() == a }) {
			return "elsewhere"
		}
	}
	return "here"
}
