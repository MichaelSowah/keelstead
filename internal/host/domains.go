// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// The operations of the journal.
const (
	namesOp       = "site.names"
	certificateOp = "site.certificate"
)

// namesReview describes a change on the screen Domains. A name that cannot be
// used does not fail the review. It has its reason, and nobody can send it.
func (m SiteManager) namesReview(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, op string, in management.Selection) (management.DeploymentPlan, error) {
	const invalid = agent.Refusal("invalid")
	if v, err := db.BackupSchema(); err != nil {
		return p, err
	} else if v < inventory.RoutingSchemaVersion {
		return p, agent.Refusal("needs_32")
	}
	if s.Private || s.Recovery || s.EnvironmentName != "production" || !management.ValidNames(op, in) {
		return p, invalid
	}
	// A site that was never online has no route to load yet.
	p.Reload = s.Revision > 0
	names := chosenNames(s, op, in)
	for _, name := range names {
		reason, err := unfitName(db, s, op, name)
		if err != nil {
			return p, err
		}
		p.Names = append(p.Names, management.NameReview{Name: name, Refused: reason})
	}
	if len(names) == 0 {
		return p, agent.Refusal("not_found")
	}
	fingerprint := ""
	switch op {
	case management.AddNames:
		if err := m.listedNames(db, s, in, p.Names); err != nil {
			return p, err
		}
		if s.Route != nil && len(s.Route.Names)+len(names) > site.MaxNames {
			return p, agent.Refusal("domain_limit")
		}
		m.lookUp(ctx, p.Names)
	case management.AutomaticCertificate:
		p.KeyInBackups = true
		if management.Refused(p) == "" {
			stillListed(s, &p, names)
			if p.Reload && !m.stored(s, names) {
				p.Reloads = 2
			}
		}
		m.lookUp(ctx, p.Names)
	case management.InstallCertificate:
		if management.Refused(p) != "" {
			return p, agent.Refusal("not_found")
		}
		pair, err := m.enteredCertificate(db, s, in.Certificate)
		if err != nil {
			return p, err
		}
		defer pair.Clear()
		// The review shows the names that nobody chose but that Caddy would
		// serve this certificate for.
		names = withListed(s, pair.Covers, names)
		p.Names = nil
		for _, name := range names {
			p.Names = append(p.Names, management.NameReview{Name: name})
		}
		p.Certificate, fingerprint = certificateReview(pair, names), pair.Fingerprint
	case management.ChangeMainName:
		if err := m.mainNameReview(ctx, db, s, &p); err != nil {
			return p, err
		}
	}
	b.Action = ""
	p.Plan = planHash("names/v1", b, op, s.ID, s.Spec, s.Mode, s.Route, s.Active, s.Candidate, s.Stopped, names, in.Mode, fingerprint, p.Restarts, p.MovesAddress, p.Staging)
	return p, nil
}

// chosenNames are the names a request is about. All stands for every name with
// an automatic certificate to replace, or with an imported one to return.
func chosenNames(s site.Site, op string, in management.Selection) []string {
	if !in.All {
		return in.Names
	}
	return slices.DeleteFunc(ownNames(s), func(name string) bool {
		_, imported := s.Route.Certificate(name)
		return op == management.AutomaticCertificate && !imported
	})
}

func ownNames(s site.Site) []string {
	return append(s.Route.Serving(s.Domain), s.Route.Redirecting()...)
}

// unfitName is the reason why a name cannot be used for this change.
func unfitName(db *inventory.Store, s site.Site, op, name string) (string, error) {
	own := slices.Contains(ownNames(s), name)
	if op != management.AddNames {
		_, imported := s.Route.Certificate(name)
		switch {
		case !own, op == management.AutomaticCertificate && !imported:
			return "not_found", nil
		case name == s.Domain && op != management.AutomaticCertificate && op != management.InstallCertificate:
			return "invalid", nil
		}
		return "", nil
	}
	if own {
		return "name_taken", nil
	}
	// All names of a site are public ones, or all are local ones.
	if routing.CheckMode(name, setupMode(s.Domain)) != nil {
		return "invalid", nil
	}
	if s.Type == "proxy" {
		if loop, err := db.OwnOrigin(s, name); err != nil || loop {
			return "invalid", err
		}
	}
	taken, err := db.NameTaken(s, name)
	if err != nil || !taken {
		return "", err
	}
	return "domain_taken", nil
}

// listedNames marks the new names that a certificate of the site already lists.
// They use it from the start.
func (m SiteManager) listedNames(db *inventory.Store, s site.Site, in management.Selection, names []management.NameReview) error {
	route := changedRoute(s, management.AddNames, in)
	var key []byte
	defer func() { clear(key) }()
	for i := range names {
		n := &names[i]
		c, ok := route.Certificate(n.Name)
		if !ok || n.Refused != "" {
			continue
		}
		n.Source = "imported"
		if key == nil {
			var err error
			if key, err = os.ReadFile(m.host.key()); err != nil {
				return err
			}
		}
		pair, err := db.OpenCertificate(s, c, key)
		if err != nil {
			return err
		}
		// Caddy also reads the common name, which browsers ignore.
		if !pair.Fits(n.Name) {
			n.Refused = "not_covered"
		}
		pair.Clear()
	}
	return nil
}

// stillListed refuses the names that the certificate of another name lists. It
// stays loaded, and Caddy would go on serving it for them.
func stillListed(s site.Site, p *management.DeploymentPlan, names []string) {
	if p.Together = together(s, names); len(p.Together) == 0 {
		return
	}
	for _, c := range withoutNames(s.Route.Certificates, names) {
		for i := range p.Names {
			if c.Lists(p.Names[i].Name) {
				p.Names[i].Refused = "still_listed"
			}
		}
	}
}

// lookUp asks DNS for all names at once, as a visitor would.
func (m SiteManager) lookUp(ctx context.Context, names []management.NameReview) {
	points := m.tools.points
	if points == nil {
		points = domainPoints
	}
	var wait sync.WaitGroup
	for i := range names {
		n := &names[i]
		if n.Refused != "" {
			continue
		}
		wait.Go(func() {
			var err error
			n.DNS, err = points(ctx, n.Name)
			switch {
			case err != nil:
				n.DNS, n.Refused = "unknown", "dns_unavailable"
			case n.DNS == "missing":
				n.Refused = "dns_missing"
			}
		})
	}
	wait.Wait()
}

// mainNameReview says what a new main name does to the running site.
func (m SiteManager) mainNameReview(ctx context.Context, db *inventory.Store, s site.Site, p *management.DeploymentPlan) error {
	switch {
	case s.Revision == 0:
		return agent.Refusal("deployment_required")
	case s.Stopped:
		return agent.Refusal("site_stopped")
	case s.Candidate.Open():
		return agent.Refusal("candidate_pending")
	case s.Active.Config != s.Config:
		return agent.Refusal("settings_pending")
	case s.Container() && s.Allows(s.Active.Image) != nil:
		return agent.Refusal("stale_plan")
	}
	if held, err := db.SetupHolds(s); err != nil {
		return err
	} else if held {
		return agent.Refusal("setup_pending")
	}
	n := &p.Names[0]
	if n.Refused != "" {
		return nil
	}
	if s.Type == "proxy" {
		if loop, err := db.OwnOrigin(s, n.Name); err != nil {
			return err
		} else if loop {
			n.Refused = "invalid"
			return nil
		}
	}
	if !m.certified(ctx, s, n.Name) {
		n.Refused = "certificate_waiting"
	}
	p.Restarts = !s.Direct()
	if p.Restarts {
		key, err := os.ReadFile(m.host.key())
		if err != nil {
			return err
		}
		defer clear(key)
		if p.MovesAddress, err = db.MovesAddress(s, n.Name, key); err != nil {
			return err
		}
	}
	items, err := db.Sites()
	p.Staging = slices.ContainsFunc(items, func(o site.Site) bool {
		return o.ID != s.ID && o.ApplicationID == s.ID && o.EnvironmentName == "staging"
	})
	return err
}

// certified reports whether visitors can open a name without a warning now.
func (m SiteManager) certified(ctx context.Context, s site.Site, name string) bool {
	reader, ok := m.router.(certificateRouter)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	switch reader.NameCertificate(ctx, s, name).Status {
	case "issued", "expiring", "renew_by_hand":
		return true
	}
	return false
}

// changeNames applies a reviewed change. Execute has just repeated the review
// under the same lock.
func (m SiteManager) changeNames(ctx context.Context, r agent.Request) error {
	if r.Operation == management.ChangeMainName {
		return m.ChangeMainName(ctx, r.Domain, r.Selection.Names[0], r.ExpectedRevision)
	}
	return m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error {
		if s.Revision != r.ExpectedRevision {
			return errors.New("active revision changed")
		}
		in := *r.Selection
		in.Names = chosenNames(s, r.Operation, in)
		if r.Operation == management.InstallCertificate {
			return m.installCertificate(ctx, db, s, in)
		}
		route := changedRoute(s, r.Operation, in)
		edit := routeEdit{operation: namesOp, route: &route, commit: dropRetired(s)}
		if r.Operation == management.AutomaticCertificate {
			// The imported key is deleted, so the automatic certificate must work.
			edit.operation, edit.certified = certificateOp, in.Names
		}
		for _, name := range in.Names {
			if _, ok := route.Certificate(name); ok && r.Operation == management.AddNames {
				edit.certified = append(edit.certified, name)
			}
		}
		_, err := m.applyRoute(ctx, db, s, edit)
		return err
	})
}

// dropRetired deletes the keys that the change made useless.
func dropRetired(s site.Site) func(*sql.Tx) error {
	return func(tx *sql.Tx) error { return inventory.DropRetired(tx, s.ID) }
}

// changedRoute returns the route of a site after a change of its names.
func changedRoute(s site.Site, op string, in management.Selection) (route site.Route) {
	if s.Route != nil {
		route = *s.Route
	}
	chosen := func(name string) bool { return slices.Contains(in.Names, name) }
	switch op {
	case management.AddNames:
		if route.Code == 0 {
			route.Code = site.DefaultRedirect
		}
		route.Names = slices.Clone(route.Names)
		for _, name := range in.Names {
			route.Names = append(route.Names, site.Name{Name: name, Serves: in.Mode == management.NameServes})
		}
		coverListed(s.Domain, &route)
	case management.EditNames:
		route.Names = slices.Clone(route.Names)
		for i, n := range route.Names {
			if chosen(n.Name) {
				route.Names[i].Serves = in.Mode == management.NameServes
			}
		}
	case management.RemoveNames:
		route.Names = slices.DeleteFunc(slices.Clone(route.Names), func(n site.Name) bool { return chosen(n.Name) })
		route.Certificates = withoutNames(route.Certificates, in.Names)
	case management.AutomaticCertificate:
		route.Certificates = withoutNames(route.Certificates, in.Names)
	}
	return route
}

// withoutNames takes names away from their certificates. One that nobody uses
// goes too.
func withoutNames(list []site.Certificate, names []string) (out []site.Certificate) {
	for _, c := range list {
		c.Names = slices.DeleteFunc(slices.Clone(c.Names), func(name string) bool { return slices.Contains(names, name) })
		if len(c.Names) > 0 {
			out = append(out, c)
		}
	}
	return out
}

// ReturnNames turns the further names and the certificates of a restored site on
// again, in one change. Before the site has its real name, they wait.
func (m SiteManager) ReturnNames(ctx context.Context, domain string) (out ReturnedNames, err error) {
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		out, err = m.returnNames(ctx, db, s)
		return err
	})
	return out, err
}

// ReturnedNames says what came back after a restore.
type ReturnedNames struct {
	Names []string
	// Dropped are names that another site took meanwhile.
	Dropped []string
	// Automatic are names whose imported certificate is expired or would now
	// answer for another site. They get an automatic one.
	Automatic []string
}

func (m SiteManager) returnNames(ctx context.Context, db *inventory.Store, s site.Site) (out ReturnedNames, err error) {
	w, err := db.WaitingNames(s)
	if err != nil || len(w.Names)+len(w.Certificates) == 0 {
		return out, err
	}
	if s.Private || s.Recovery {
		return out, site.ErrPrivate
	}
	route := site.Route{}
	if s.Route != nil {
		route = *s.Route
	}
	route.Names = slices.Clone(route.Names)
	if route.Code == 0 {
		route.Code = w.Code
	}
	for _, n := range w.Names {
		reason, err := unfitName(db, s, management.AddNames, n.Name)
		if err != nil {
			return out, err
		}
		switch {
		case reason == "name_taken": // Someone added it again already.
		case reason != "" || len(route.Names) >= site.MaxNames:
			out.Dropped = append(out.Dropped, n.Name)
		default:
			route.Names = append(route.Names, n)
			out.Names = append(out.Names, n.Name)
		}
	}
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return out, err
	}
	defer clear(key)
	back := s
	back.Route = &route
	files := map[string]*certificate.Pair{}
	defer func() {
		for _, pair := range files {
			pair.Clear()
		}
	}()
	for _, c := range w.Certificates {
		// A name keeps the certificate it got since. An old one, or one that
		// would now answer for another site, stays away.
		c.Names = slices.DeleteFunc(slices.Clone(c.Names), func(name string) bool {
			_, imported := route.Certificate(name)
			return imported || !slices.Contains(ownNames(back), name)
		})
		if len(c.Names) == 0 {
			continue
		}
		pair, err := db.OpenCertificate(s, c, key)
		if err != nil {
			return out, err
		}
		other, err := db.CoversOther(back, c.Covers)
		if err != nil {
			pair.Clear()
			return out, err
		}
		if now := time.Now(); other || routing.ReservedCovers(c.Covers) || now.After(pair.NotAfter) || now.Before(pair.NotBefore) {
			pair.Clear()
			out.Automatic = append(out.Automatic, c.Names...)
			continue
		}
		files[c.ID] = pair
		route.Certificates = append(slices.Clip(route.Certificates), c)
	}
	// A certificate also takes the names that the site got since.
	for _, name := range coverListed(s.Domain, &route) {
		c, _ := route.Certificate(name)
		pair := files[c.ID]
		if pair == nil {
			if pair, err = db.OpenCertificate(s, c, key); err != nil {
				return ReturnedNames{}, err
			}
			defer pair.Clear()
		}
		if !pair.Fits(name) {
			return ReturnedNames{}, agent.Refusal("not_covered")
		}
	}
	_, err = m.applyRoute(ctx, db, s, routeEdit{operation: namesOp, route: &route,
		files: func() error { return m.writeCertificates(files) },
		commit: func(tx *sql.Tx) error {
			return errors.Join(inventory.DropWaitingIn(tx, s.ID), inventory.DropRetired(tx, s.ID))
		}})
	if err != nil {
		return ReturnedNames{}, err
	}
	return out, nil
}

func newCertificateID() string { return uuid.NewString() }
