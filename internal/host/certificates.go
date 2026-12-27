// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// certificateRouter also gives Caddy the files of imported certificates.
type certificateRouter interface {
	nameRouter
	WriteCertificate(id string, p *certificate.Pair) error
	RepairCertificate(id string, p *certificate.Pair) error
	SweepCertificates(used map[string]bool) error
	NameCertificate(context.Context, site.Site, string) routing.Certificate
	StoredCertificate(s site.Site, name string) bool
}

var errNoCertificates = errors.New("this router cannot load certificates")

// enteredCertificate checks what the operator entered against this server. The
// caller clears the result.
func (m SiteManager) enteredCertificate(db *inventory.Store, s site.Site, in *certificate.Input) (*certificate.Pair, error) {
	if in == nil {
		// The agent started again after the review, and nobody saved the key.
		return nil, agent.Refusal("draft_expired")
	}
	pair, err := certificate.Read(*in, time.Now(), nil)
	if err != nil {
		var known certificate.Error
		if errors.As(err, &known) {
			return nil, site.InField(known.Field, agent.Refusal(known.Code))
		}
		return nil, agent.Refusal("invalid")
	}
	other, err := db.CoversOther(s, pair.Covers)
	if err == nil && (other || routing.ReservedCovers(pair.Covers)) {
		err = site.InField(certificate.FieldCertificate, agent.Refusal("covers_other_site"))
	}
	if err != nil {
		pair.Clear()
		return nil, err
	}
	return pair, nil
}

// withListed adds the other names of the site that a certificate lists. Caddy
// offers it for them whatever their block says, so they count as chosen.
func withListed(s site.Site, covers, names []string) []string {
	c := site.Certificate{Covers: covers}
	return slices.DeleteFunc(ownNames(s), func(name string) bool { return !slices.Contains(names, name) && !c.Lists(name) })
}

// coverListed gives the names that a certificate of the route lists to that
// certificate. It returns them.
func coverListed(main string, route *site.Route) []string {
	names := route.Listed(main)
	if len(names) > 0 {
		route.Certificates = slices.Clone(route.Certificates)
	}
	for _, name := range names {
		i := slices.IndexFunc(route.Certificates, func(c site.Certificate) bool { return c.Lists(name) })
		c := &route.Certificates[i]
		c.Names = append(slices.Clone(c.Names), name)
	}
	return names
}

// together returns the names that must go back to automatic HTTPS along with
// the chosen ones, because the certificate that they keep lists a chosen one.
func together(s site.Site, chosen []string) []string {
	names := slices.Clone(chosen)
	for again := true; again; {
		again = false
		for _, c := range withoutNames(s.Route.Certificates, names) {
			if slices.ContainsFunc(names, c.Lists) {
				names, again = append(names, c.Names...), true
			}
		}
	}
	names = names[len(chosen):]
	slices.Sort(names)
	return names
}

func certificateReview(p *certificate.Pair, names []string) *management.CertificateReview {
	out := management.CertificateReview{Issuer: p.Issuer, ValidFrom: p.NotBefore.UTC().Format(time.RFC3339), ExpiresAt: p.NotAfter.UTC().Format(time.RFC3339),
		Fingerprint: p.Fingerprint, Covered: []string{}, Missing: []string{}, Trusted: p.Trusted}
	for _, name := range names {
		if p.Fits(name) {
			out.Covered = append(out.Covered, name)
		} else {
			out.Missing = append(out.Missing, name)
		}
	}
	return &out
}

// installCertificate puts an imported certificate in use for some names of a
// site. The one they had before stays until the new one answers.
func (m SiteManager) installCertificate(ctx context.Context, db *inventory.Store, s site.Site, in management.Selection) error {
	pair, err := m.enteredCertificate(db, s, in.Certificate)
	if err != nil {
		return err
	}
	defer pair.Clear()
	in.Names = withListed(s, pair.Covers, in.Names)
	if len(certificateReview(pair, in.Names).Missing) > 0 {
		return agent.Refusal("not_covered")
	}
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return err
	}
	defer clear(key)
	id := newCertificateID()
	route := changedRoute(s, management.AutomaticCertificate, in)
	route.Certificates = append(route.Certificates, site.Certificate{ID: id, Fingerprint: pair.Fingerprint, Names: slices.Clone(in.Names), Covers: pair.Covers})
	_, err = m.applyRoute(ctx, db, s, routeEdit{operation: certificateOp, route: &route, certified: in.Names,
		begin:  func(tx *sql.Tx, job string) error { return inventory.AddCertificate(tx, job, s, id, key, pair) },
		files:  func() error { return m.writeCertificates(map[string]*certificate.Pair{id: pair}) },
		commit: dropRetired(s)})
	return err
}

func (m SiteManager) writeCertificates(files map[string]*certificate.Pair) error {
	if len(files) == 0 {
		return nil
	}
	router, ok := m.router.(certificateRouter)
	if !ok {
		return errNoCertificates
	}
	for id, pair := range files {
		if err := router.WriteCertificate(id, pair); err != nil {
			return err
		}
	}
	return nil
}

// repairCertificates gives Caddy the files of all certificates in use again. The
// folder can be lost or come from an older snapshot of the disk, and then Caddy
// accepts no change of any site. So this comes before anything asks Caddy. One
// that cannot be read does not hold up the others.
func (m SiteManager) repairCertificates(db *inventory.Store) error {
	router, ok := m.router.(certificateRouter)
	if !ok {
		return nil
	}
	items, err := db.Sites()
	if err != nil {
		return err
	}
	var key []byte
	defer func() { clear(key) }()
	var problems []error
	for _, s := range items {
		if s.Route == nil {
			continue
		}
		for _, c := range s.Route.Certificates {
			if key == nil {
				if key, err = os.ReadFile(m.host.key()); err != nil {
					return err
				}
			}
			pair, err := db.OpenCertificate(s, c, key)
			if err == nil {
				err = router.RepairCertificate(c.ID, pair)
				pair.Clear()
			}
			if err != nil {
				problems = append(problems, fmt.Errorf("the certificate files of %s: %w", s.Domain, err))
			}
		}
	}
	return errors.Join(problems...)
}

// sweepCertificates deletes the files of keys that no site uses any more, and
// those of a change that was cut off.
func (m SiteManager) sweepCertificates(db *inventory.Store) error {
	router, ok := m.router.(certificateRouter)
	if !ok {
		return nil
	}
	used, err := db.LoadedCertificates()
	if err != nil {
		return err
	}
	return router.SweepCertificates(used)
}
