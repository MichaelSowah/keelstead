// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wordpress"
)

var _ agent.PanelHost = SiteManager{}

var (
	panelCertificateWait = 90 * time.Second
	panelAnswerWait      = 15 * time.Second
	panelPause           = time.Second
)

// panelRouter is the part of Caddy for the public address of the dashboard.
type panelRouter interface {
	PublicPanel() routing.Panel
	OpenPanel(ctx context.Context, base routing.Config, domain string) error
	KeepPanel(domain string) error
	SuspendPanel() error
	ClosePanel(ctx context.Context, base routing.Config, id string, pending ...routing.Config) error
	PanelCertificate(ctx context.Context, domain string) routing.Certificate
	ProbePanel(ctx context.Context, domain string) error
}

func (m SiteManager) panelRouter() (panelRouter, error) {
	if r, ok := m.router.(panelRouter); ok {
		return r, nil
	}
	return nil, errors.New("this router has no public address for the dashboard")
}

func panelRefusal(err error) error {
	switch {
	case errors.Is(err, inventory.PanelUpgrade):
		return agent.Refusal(management.CIUpgradeNeeded)
	case errors.Is(err, inventory.ErrPanelOn):
		return agent.Refusal("panel_on")
	case errors.Is(err, site.ErrConflict):
		return agent.Refusal("domain_taken")
	case errors.Is(err, ErrAdmissionTimeout):
		return agent.Refusal("busy")
	}
	return err
}

// PanelName accepts a name that can lead to the dashboard.
func (m SiteManager) PanelName(text string) (string, error) {
	name, err := site.Domain(strings.ToLower(strings.TrimSpace(text)))
	// The names of the previews are longer by a copy's own name.
	if err != nil || len(name) > 200 || routing.CheckMode(name, "public") != nil || site.CheckCustomerDomain(name) != nil {
		return "", agent.Refusal("invalid")
	}
	return name, nil
}

// OpenPanel gives the dashboard a public address. It says which step it is at.
// The address counts only after it was tried from here, and every failure brings
// the old state back.
func (m SiteManager) OpenPanel(ctx context.Context, domain string, step func(string)) error {
	router, err := m.panelRouter()
	if err != nil {
		return err
	}
	if domain, err = m.PanelName(domain); err != nil {
		return err
	}
	return panelRefusal(m.inventoryContext(ctx, true, func(db *inventory.Store, h inventory.Server) error {
		step(management.PanelPoints)
		if err := requireSettled(db); err != nil {
			return agent.Refusal("busy")
		}
		if err := errors.Join(m.endPublicSessions(ctx), db.OpenPanel(ctx, domain)); err != nil {
			return err
		}
		err := m.tryPanel(ctx, db, router, domain, step)
		if err == nil {
			return nil
		}
		// This has to work although the time of the attempt is over.
		back, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
		defer cancel()
		if undo := m.closePanel(back, db, h, router); undo != nil {
			return fmt.Errorf("the public address is closed and its lines stay until the next change: %w", errors.Join(err, undo))
		}
		return err
	}))
}

func (m SiteManager) tryPanel(ctx context.Context, db *inventory.Store, router panelRouter, domain string, step func(string)) error {
	known, err := cloudflareNetworks(db)
	if err != nil {
		return err
	}
	switch points, err := m.panelPoints(ctx, domain, known); {
	case err != nil:
		return agent.Refusal("dns_unavailable")
	case points != "here":
		return agent.Refusal("dns_" + points)
	}
	items, err := db.Sites()
	if err != nil {
		return err
	}
	base, err := routing.Render(items)
	if err != nil {
		return err
	}
	step(management.PanelCertificate)
	if err = router.OpenPanel(ctx, base, domain); err != nil {
		return err
	}
	if !await(ctx, panelCertificateWait, func(ctx context.Context) bool {
		status := router.PanelCertificate(ctx, domain).Status
		return status == "issued" || status == "expiring"
	}) {
		return agent.Refusal("certificate_failed")
	}
	step(management.PanelAnswers)
	if !await(ctx, panelAnswerWait, func(ctx context.Context) bool { return router.ProbePanel(ctx, domain) == nil }) {
		return agent.Refusal("panel_silent")
	}
	return router.KeepPanel(domain)
}

// await asks again until the answer is yes or the time is over.
func await(ctx context.Context, limit time.Duration, ready func(context.Context) bool) bool {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		if ready(ctx) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(panelPause):
		}
	}
}

// panelPoints is like domainPoints, but a name that leads somewhere else is no
// good for the dashboard.
func (m SiteManager) panelPoints(ctx context.Context, name string, cloudflare []netip.Prefix) (string, error) {
	if m.tools.points != nil {
		return m.tools.points(ctx, name)
	}
	found, err := publicAddresses(ctx, name)
	if err != nil {
		return "", err
	}
	own, err := ownAddresses()
	return panelLeads(found, own, cloudflare), err
}

// panelLeads also accepts Cloudflare in front, and a server that does not know
// its own public address because it is behind address translation. The
// certificate then shows whether the name leads here.
func panelLeads(found, own []netip.Addr, cloudflare []netip.Prefix) string {
	if points := pointsTo(found, own); points != "elsewhere" {
		return points
	}
	known := func(six bool) bool {
		return slices.ContainsFunc(own, func(a netip.Addr) bool {
			return a.Is6() == six && a.IsGlobalUnicast() && !a.IsPrivate()
		})
	}
	for _, a := range found {
		a = a.Unmap()
		proxied := slices.ContainsFunc(cloudflare, func(n netip.Prefix) bool { return n.Contains(a) })
		if !proxied && (!a.IsGlobalUnicast() || a.IsPrivate() || known(a.Is6()) && !slices.Contains(own, a)) {
			return "elsewhere"
		}
	}
	return "here"
}

// ClosePanel takes the public address away. It is closed for everybody before
// anything here can wait or fail.
func (m SiteManager) ClosePanel(ctx context.Context) error {
	router, err := m.panelRouter()
	if err != nil {
		return err
	}
	closed := errors.Join(router.SuspendPanel(), m.endPublicSessions(ctx))
	return panelRefusal(errors.Join(closed, m.inventoryContext(asCaller(ctx, apiDisable), true, func(db *inventory.Store, h inventory.Server) error {
		return m.closePanel(ctx, db, h, router)
	})))
}

// closePanel needs no agent and no working address. The sessions end once more,
// because somebody could have signed in until the address was closed.
func (m SiteManager) closePanel(ctx context.Context, db *inventory.Store, h inventory.Server, router panelRouter) error {
	items, err := db.Sites()
	if err != nil {
		return err
	}
	base, err := routing.Render(items)
	if err != nil {
		return err
	}
	pending, err := pendingManagementRoute(db)
	if err != nil {
		return err
	}
	if err = router.ClosePanel(ctx, base, h.ID, pending...); err != nil {
		return err
	}
	if ready, err := db.ServerReady(); err != nil {
		return err
	} else if ready {
		if err = db.ClosePanel(ctx); err != nil {
			return err
		}
	}
	return m.endPublicSessions(ctx)
}

func (m SiteManager) endPublicSessions(ctx context.Context) error {
	return agent.EndPublicSessions(ctx, filepath.Join(m.host.data, "queue.db"), "")
}

// recoverPanel closes an address whose change was cut off, and one that the
// inventory does not know. The next writer and the agent do this.
func (m SiteManager) recoverPanel(ctx context.Context, db *inventory.Store, h inventory.Server) error {
	router, err := m.panelRouter()
	if err != nil {
		return nil
	}
	state := router.PublicPanel()
	saved, err := db.Panel(ctx)
	if err != nil || state.Domain == saved.Domain && !state.Pending {
		return err
	}
	return m.closePanel(ctx, db, h, router)
}

// keepPanel finishes such a change without waiting for a writer to come.
func (m SiteManager) keepPanel(ctx context.Context, tick <-chan time.Time) {
	for {
		if router, err := m.panelRouter(); err == nil && router.PublicPanel().Pending {
			_ = m.inventoryContext(ctx, true, func(*inventory.Store, inventory.Server) error { return nil })
		}
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
	}
}

// PublicHost is where the dashboard answers the internet now, or nothing.
func (m SiteManager) PublicHost() string {
	router, err := m.panelRouter()
	if err != nil {
		return ""
	}
	if p := router.PublicPanel(); p.On() {
		return p.Domain
	}
	return ""
}

// PanelGuard is what the agent judges visitors with. An address that the
// inventory does not know gets nothing.
func (m SiteManager) PanelGuard(ctx context.Context) (g management.PanelGuard, err error) {
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return g, err
	}
	defer clear(key)
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		p, err := db.Panel(ctx)
		if err != nil {
			return err
		}
		g.Domain, g.User, g.Networks = p.Domain, p.Username, p.Networks
		if p.Username != "" {
			if g.Hash, err = db.Secret(key, inventory.PanelScope()); err != nil {
				return errors.New("cannot read the saved password in front of the dashboard")
			}
		}
		known, err := cloudflareNetworks(db)
		g.Cloudflare = networkTexts(known)
		return err
	})
	return g, err
}

// SavePanel changes the protection. hash is empty when the password stays.
func (m SiteManager) SavePanel(ctx context.Context, user string, hash []byte, networks []string) error {
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return err
	}
	defer clear(key)
	return panelRefusal(m.atOnce(ctx, func(db *inventory.Store) error {
		return db.SavePanel(ctx, key, inventory.Panel{Username: user, Networks: networks}, hash)
	}))
}

// ManagementPanel is the page Panel access without what the agent adds.
func (m SiteManager) ManagementPanel(ctx context.Context) (out management.Panel, err error) {
	out.Networks = []string{}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		ready, err := db.ServerReady()
		if err == nil && !ready {
			out.UpgradeCommand, err = db.NextStep()
			return err
		}
		if err != nil {
			return err
		}
		p, err := db.Panel(ctx)
		out.Domain, out.User, out.Basic = p.Domain, p.Username, p.Username != ""
		out.Networks = append(out.Networks, p.Networks...)
		return err
	})
	if err != nil || out.UpgradeCommand != "" {
		return out, err
	}
	if out.On = out.Domain != "" && m.PublicHost() == out.Domain; !out.On {
		out.Domain = ""
		return out, nil
	}
	router, err := m.panelRouter()
	if err != nil {
		return out, err
	}
	short, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if c := router.PanelCertificate(short, out.Domain); !c.NotAfter.IsZero() {
		out.ExpiresAt = c.NotAfter.UTC().Format(time.RFC3339)
	}
	out.Previews = m.PanelPreviews(short, out.Domain)
	return out, nil
}

// PanelPreviews reports whether every name below the address leads here. Nobody
// can have made an entry for a name that nobody knew before.
func (m SiteManager) PanelPreviews(ctx context.Context, domain string) bool {
	var known []netip.Prefix
	if m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (err error) {
		known, err = cloudflareNetworks(db)
		return err
	}) != nil {
		return false
	}
	points, err := m.panelPoints(ctx, "check-"+uuid.NewString()[:8]+"."+domain, known)
	return err == nil && points == "here"
}

// PreviewMoves reports whether a private site works under the public address too.
// WordPress needs the settings file of v0.8.1 for it.
func (m SiteManager) PreviewMoves(ctx context.Context, id string) (moves bool) {
	_ = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		s, err := db.ActiveEnvironment(ctx, id)
		if err != nil || !ownWordPress(s) {
			moves = err == nil
			return err
		}
		app, err := tree.Dir(m.host.treeRoot(), s.Active.Tree.Files)
		if err != nil {
			return err
		}
		config, err := os.ReadFile(filepath.Join(app, wordpress.ConfigPath))
		moves = err == nil && wordpress.Moves(config)
		return err
	})
	return moves
}

// ClosePublicPanel is keelstead api public --off. It works without the agent and
// without the dashboard.
func ClosePublicPanel(ctx context.Context) (string, error) {
	if err := Supported(); err != nil {
		return "", err
	}
	m := Sites()
	on := m.PublicHost()
	if err := m.ClosePanel(ctx); err != nil {
		return "", err
	}
	if err := agent.EndPublicSessions(ctx, filepath.Join(m.host.data, "queue.db"), "panel.off"); err != nil {
		return "", err
	}
	if on == "" {
		return "The dashboard has no public address. The tunnel works as before.", nil
	}
	return "The dashboard is no longer at " + on + ". Its sessions have ended. The tunnel works as before.", nil
}
