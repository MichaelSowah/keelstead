// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	draftChanged = agent.Refusal("draft_changed")
	routeFailed  = agent.Refusal("route_failed")

	// checkWait leaves time for the answer. See management.Deadline.
	checkWait = 3500 * time.Millisecond
)

// routeTrier lets Caddy check a file without using it.
type routeTrier interface {
	Try(context.Context, routing.Config) error
}

// checkHealthPath refuses a health path that a redirect or a rewrite in use
// takes away from the application. Keelstead asks for it after every switch.
// Whoever changes the health path of a site calls this under the host lock
// before anything is saved, also with the path that a rollback brings back.
func checkHealthPath(s site.Site, health string) error {
	if s.Route != nil && s.Route.Rules.Covers(health) {
		return errors.Join(errRuleHealth, errors.New("a redirect or a rewrite of this site covers its health path "+health+"; change the rule first"))
	}
	return nil
}

const errRuleHealth = agent.Refusal("rule_health")

// siteRouting is what one read of the inventory says about a site.
type siteRouting struct {
	site   site.Site
	sites  []site.Site
	code   int
	active management.RoutingDocument
	ready  bool
	// upgrade is the command to run before the settings of v0.4.7 can be saved.
	upgrade string
	// names may enter with a password.
	names []inventory.Visitor
}

func readRouting(db *inventory.Store, s site.Site) (r siteRouting, err error) {
	r.site = s
	if r.ready, err = db.RoutingReady(); err != nil {
		return r, err
	}
	if newest, err := db.ProtectionReady(); err != nil {
		return r, err
	} else if !newest {
		if r.upgrade, err = db.NextStep(); err != nil {
			return r, err
		}
	}
	if r.sites, err = db.Sites(); err != nil {
		return r, err
	}
	if r.code, err = db.RedirectCode(s.ID); err != nil {
		return r, err
	}
	if r.names, err = db.Visitors(s.ID); err != nil {
		return r, err
	}
	r.active = management.RoutingOf(rulesOf(s.Route), r.code, s.Type)
	return r, nil
}

func rulesOf(r *site.Route) *site.Routing {
	if r == nil {
		return nil
	}
	return r.Rules
}

// with is the route of the site with other settings. Names and certificates
// belong to Domains and stay.
func (r siteRouting) with(rules *site.Routing, code int) *site.Route {
	next := site.Route{Rules: rules}
	if now := r.site.Route; now != nil {
		next.Names, next.Certificates = now.Names, now.Certificates
		// The clear command belongs to the page Cache, and stays too.
		var clear *site.ClearCommand
		if now.Rules != nil {
			clear = now.Rules.Clear
		}
		next.Rules = clearedBy(rules, clear)
	}
	next.Code = code
	return next.Clean()
}

// loosened says how other settings let in visitors who are kept out now.
func (r siteRouting) loosened(route *site.Route) []string {
	var before, after site.Routing
	if rules := rulesOf(r.site.Route); rules != nil {
		before = *rules
	}
	if rules := rulesOf(route); rules != nil {
		after = *rules
	}
	return site.Loosens(before, after)
}

// lines are the Caddyfile for reading, with other settings.
func (r siteRouting) lines(route *site.Route) ([]string, error) {
	sites := slices.Clone(r.sites)
	for i := range sites {
		if sites[i].ID == r.site.ID {
			sites[i].Route = route
		}
	}
	return routing.View(sites, r.site.ID)
}

// checked returns what a document leads to, or the place to correct.
func (r siteRouting) checked(d management.RoutingDocument) (*site.Route, int, error) {
	rules, code, err := d.Settings(r.site.Type, r.site.Health)
	if err != nil {
		return nil, 0, err
	}
	if err = management.Later(rules, r.upgrade); err == nil && r.upgrade != "" {
		err = d.NeedsUpgrade(r.upgrade)
	}
	if err != nil {
		return nil, 0, err
	}
	if rules.Login != nil && len(r.names) == 0 {
		// Nobody could enter. An earlier version never brings a name back.
		return nil, 0, &management.RoutingError{Code: "names_required", Field: "basicAuth"}
	}
	return r.with(rules, code), code, nil
}

// describe fills in what a tab shows for a draft.
func (r siteRouting) describe(saved activity.Draft) (out management.RoutingDraft, err error) {
	out = management.RoutingDraft{Number: saved.Number, Changes: []string{}}
	if len(saved.Document) == 0 {
		return out, nil
	}
	d, err := management.ParseRoutingDocument(saved.Document, r.site.Type)
	if err == nil && d.Same(r.active) {
		return out, nil // It was applied, and the program ended before it was discarded.
	}
	out.Saved = saved.Saved.Format(time.RFC3339)
	var route *site.Route
	if err == nil {
		out.Document, out.Changes = &d, management.RoutingChanges(r.active, d)
		route, _, err = r.checked(d)
	}
	var wrong *management.RoutingError
	if errors.As(err, &wrong) {
		// The site changed since the draft was saved.
		out.Error = wrong.Problem()
		return out, nil
	}
	if err == nil {
		out.Lines, err = r.lines(route)
	}
	return out, err
}

func (m SiteManager) readSite(ctx context.Context, id string, fn func(*inventory.Store, siteRouting) error) error {
	return m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		s, err := db.ActiveEnvironment(ctx, id)
		if err != nil {
			return err
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		r, err := readRouting(db, s)
		if err != nil {
			return err
		}
		return fn(db, r)
	})
}

func (m SiteManager) savedDraft(id string) (d activity.Draft, err error) {
	err = m.host.withActivity(func(s *activity.Store) error {
		var e error
		d, e = s.Draft(id)
		return e
	})
	return d, err
}

// ManagementRouting reads everything the Routing tab shows.
func (m SiteManager) ManagementRouting(ctx context.Context, id string) (out management.RoutingState, err error) {
	err = m.readSite(ctx, id, func(db *inventory.Store, r siteRouting) error {
		s := r.site
		out = management.RoutingState{Document: r.active, Names: []management.RoutingName{}, History: []management.RoutingVersion{},
			Draft:   management.RoutingDraft{Changes: []string{}},
			Managed: management.RoutingFacts{Domain: s.Domain, Type: s.Type, Port: s.Port, Health: s.Health, Online: s.Revision > 0 && !s.Private}}
		if ready, err := db.AppsReady(); err != nil {
			return err
		} else if ready && s.Type == "proxy" && s.Revision > 0 {
			keeps := s.Active.Host == site.SendsVisitor
			out.Managed.KeepHost = &keeps
		}
		if s.Route != nil {
			for _, n := range s.Route.Names {
				out.Names = append(out.Names, management.RoutingName{Name: n.Name, Serves: n.Serves})
			}
		}
		var e error
		if out.Lines, e = r.lines(s.Route); e != nil {
			return e
		}
		if !r.ready {
			out.Refusal = string(errNeeds32)
			out.Upgrade = r.upgrade
			return nil
		}
		out.SettingsUpgrade = r.upgrade
		versions, e := db.RoutingVersions(id)
		if e != nil {
			return e
		}
		out.History = routingHistory(versions, r)
		for _, v := range out.History {
			if v.Active {
				out.Active = v.Number
			}
		}
		draft, e := m.savedDraft(id)
		if e == nil {
			out.Draft, e = r.describe(draft)
		}
		return e
	})
	return out, err
}

// routingHistory says for each version how it differs from the one before.
// The code of further names is not part of a version, so it never differs.
func routingHistory(versions []inventory.RoutingVersion, r siteRouting) []management.RoutingVersion {
	out := make([]management.RoutingVersion, 0, len(versions))
	document := func(v inventory.RoutingVersion) management.RoutingDocument {
		return management.RoutingOf(v.Rules, r.code, r.site.Type)
	}
	for i, v := range versions {
		label := "First settings"
		if i+1 < len(versions) {
			label = management.RoutingLabel(management.RoutingChanges(document(versions[i+1]), document(v)))
		} else if v.Number > 1 {
			label = "Oldest version that is kept"
		}
		out = append(out, management.RoutingVersion{Number: v.Number, Applied: utc(v.Applied), Label: label, Active: v.Active})
	}
	return out
}

// ManagementRoutingVersion reads one version, to look at or to load as the
// draft. Loading is a normal save of its document. It has no names and no
// certificates, so those never come back with it.
func (m SiteManager) ManagementRoutingVersion(ctx context.Context, id string, number int64) (out management.RoutingVersionDetail, err error) {
	err = m.readSite(ctx, id, func(db *inventory.Store, r siteRouting) error {
		versions, e := db.RoutingVersions(id)
		if e != nil {
			return e
		}
		at := slices.IndexFunc(versions, func(v inventory.RoutingVersion) bool { return v.Number == number })
		if at < 0 {
			return site.ErrMissing
		}
		out.RoutingVersion = routingHistory(versions, r)[at]
		out.Document = management.RoutingOf(versions[at].Rules, r.code, r.site.Type)
		out.Changes = management.RoutingChanges(r.active, out.Document)
		out.Lines, e = r.lines(r.with(versions[at].Rules, r.code))
		return e
	})
	return out, err
}

// ManagementRoutingDraft saves the whole document over the draft with this
// number. A document that means the same as the settings in use leaves nothing
// to continue, so saving that one is how a draft is discarded.
func (m SiteManager) ManagementRoutingDraft(ctx context.Context, id string, in management.RoutingSave) (out management.RoutingDraft, err error) {
	err = m.readSite(ctx, id, func(db *inventory.Store, r siteRouting) error {
		if !r.ready {
			return needs32(db)
		}
		if r.site.Recovery {
			return agent.Refusal("invalid") // As every other change before it goes online.
		}
		d, e := management.ParseRoutingDocument(in.Document, r.site.Type)
		if e != nil {
			return e
		}
		if r.upgrade == "" {
			if e = management.CheckPage(in.Document); e != nil {
				return e
			}
		}
		if _, _, e = r.checked(d); e != nil {
			return e
		}
		var document []byte
		if !d.Same(r.active) {
			if document, e = d.Text(); e != nil {
				return e
			}
			if len(document) > activity.MaxDraft {
				return &management.RoutingError{Code: "routing_too_large"}
			}
		}
		var saved activity.Draft
		e = m.host.withActivity(func(s *activity.Store) error {
			_, e := s.SaveDraft(id, in.Number, document, time.Now())
			if e != nil && !errors.Is(e, activity.ErrDraftChanged) {
				return e
			}
			var read error
			if saved, read = s.Draft(id); read != nil {
				return read
			}
			// The same save again, after its answer was lost.
			if e != nil && !bytes.Equal(saved.Document, document) {
				return draftChanged
			}
			return nil
		})
		if e != nil {
			return e
		}
		out, e = r.describe(saved)
		return e
	})
	return out, err
}

// routingPlan reviews the saved draft. The same function runs again under the
// host lock before the change, and must then come to the same plan.
func (m SiteManager) routingPlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	change, err := m.draftChange(db, s, in.RoutingDraft)
	if err != nil {
		return p, err
	}
	p.RoutingDraft, p.Changes, p.Loosens = in.RoutingDraft, change.changes, change.loosens
	next := s
	next.Route = change.route
	before, after, err := renderChange(db, next)
	if err != nil {
		return p, err
	}
	p.Reload = !bytes.Equal(before.File, after.File)
	if p.CurrentLines, err = change.lines(s.Route); err != nil {
		return p, err
	}
	if p.Lines, err = change.lines(change.route); err != nil {
		return p, err
	}
	if in.ReviewedPlan == "" && p.Reload {
		// Later the file is checked again, right before it is used.
		if err = m.tryRoute(ctx, db, next, inventory.VisitorChange{All: true}, after); err != nil {
			return p, err
		}
	}
	b.Action = ""
	p.Plan = planHash("routing/v1", b, p, s.Spec, s.Route, change.route, change.code, s.Mode, s.Private)
	return p, nil
}

// draftedChange is a draft that can be applied.
type draftedChange struct {
	siteRouting
	route   *site.Route
	code    int
	changes []string
	loosens []string
}

func (m SiteManager) draftChange(db *inventory.Store, s site.Site, number int64) (c draftedChange, err error) {
	if c.siteRouting, err = readRouting(db, s); err != nil {
		return c, err
	}
	if !c.ready {
		return c, needs32(db)
	}
	saved, err := m.savedDraft(s.ID)
	if err != nil {
		return c, err
	}
	if saved.Number != number || len(saved.Document) == 0 {
		return c, draftChanged
	}
	d, err := management.ParseRoutingDocument(saved.Document, s.Type)
	if err != nil {
		return c, err
	}
	if c.changes = management.RoutingChanges(c.active, d); len(c.changes) == 0 {
		return c, draftChanged
	}
	if c.route, c.code, err = c.checked(d); err == nil {
		c.loosens = c.loosened(c.route)
	}
	return c, err
}

// applyDraft puts the draft with this number into use. The draft stays when
// that fails. When the program ends after the commit, the draft equals the
// settings in use, and every read then takes it as discarded.
func (m SiteManager) applyDraft(ctx context.Context, domain string, number int64) error {
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		c, err := m.draftChange(db, s, number)
		if err != nil {
			return err
		}
		if err = m.applySettings(ctx, db, s, c.route, c.code); err != nil {
			return err
		}
		_ = m.host.withActivity(func(a *activity.Store) error {
			_, e := a.SaveDraft(s.ID, number, nil, time.Now())
			return e
		})
		return nil
	})
}

func (m SiteManager) applySettings(ctx context.Context, db *inventory.Store, s site.Site, route *site.Route, code int) error {
	_, err := m.applyRoute(ctx, db, s, routeEdit{operation: inventory.RoutingOperation, route: route,
		commit: func(tx *sql.Tx) error { return inventory.SetRedirectCode(tx, s.ID, code) }})
	if err != nil {
		return fmt.Errorf("%w: %w", routeFailed, err)
	}
	return nil
}

// routingRequest applies a reviewed draft. Only the journal says whether an
// uncertain change took effect.
func (m SiteManager) routingRequest(ctx context.Context, db *inventory.Store, r agent.Request) agent.Result {
	err := m.applyDraft(ctx, r.Domain, r.Selection.RoutingDraft)
	return routingResult(db, r, err)
}

func routingResult(db *inventory.Store, r agent.Request, err error) agent.Result {
	if err == nil {
		return agent.Result{State: agent.Success, Info: "complete"}
	}
	state, info, e := db.RoutingOutcome(r.ID)
	if e != nil || state == agent.Review {
		return interrupted
	}
	var code agent.Refusal
	var wrong *management.RoutingError
	if info == inventory.RefusedBefore && errors.As(err, &wrong) {
		info = wrong.Code
	} else if info == inventory.RefusedBefore && errors.As(err, &code) {
		info = string(code)
	}
	return agent.Result{State: state, Info: info}
}
