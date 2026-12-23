// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

var errContainerOnly = errors.New("operation requires a PHP, Go or Docker Image site")

func (l layout) publicRoot() string {
	return filepath.Join(filepath.Dir(filepath.Dir(l.sites)), filepath.Base(static.Root))
}

func (m SiteManager) AuthorizeOrigin(ctx context.Context, domain, url string, test bool) (o site.Origin, err error) {
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if s.Type != "proxy" {
			return errors.New("upstream approval requires a proxy site")
		}
		if s.Candidate.Open() {
			return errors.New("resolve the current candidate first")
		}
		if test != (s.EnvironmentName == "staging") {
			return errors.New("use --test-upstream for staging and --upstream for production")
		}
		resolved, e := site.ResolveOrigin(ctx, s.Domain, url)
		if e != nil {
			return e
		}
		o = resolved
		return db.ApproveOrigin(s, o)
	})
	return
}

func (m SiteManager) Prepare(ctx context.Context, domain, kind, input string, expected int64, dry bool) (site.Candidate, error) {
	return m.PrepareFolder(ctx, domain, kind, input, nil, expected, dry)
}

// PrepareFolder resolves the folder before comparing with a waiting
// candidate. Nil keeps the active choice and an empty value clears it.
func (m SiteManager) PrepareFolder(ctx context.Context, domain, kind, input string, folder *string, expected int64, dry bool) (c site.Candidate, err error) {
	prepare := func(db *inventory.Store, s site.Site) error {
		if !s.Direct() || s.Type != kind {
			return errors.New("deployment input does not match site type")
		}
		if !dry && expected != s.Revision {
			return errors.New("active revision changed")
		}
		c.Folder, c.Files = chosenFolder(s, folder), s.Active.Files
		if e := checkFolderChoice(db, s, c); e != nil {
			return e
		}
		if kind == "static" {
			manifest, e := static.Publish(ctx, m.host.publicRoot(), s.ID, input, c.Folder, dry || s.Candidate.Open())
			if e != nil {
				return folderRefusal(e)
			}
			c.Digest, c.IndexHash = manifest.Digest(), manifest.IndexAt(c.Folder)
			if !dry && s.Candidate.Open() && c.SameRelease(s.Candidate) {
				if err := m.checkArtifact(ctx, db, s, s.Candidate); err != nil {
					return err
				}
			}
		} else {
			o, e := db.Approved(s, input)
			if e != nil {
				return e
			}
			c.Origin, c.Digest = o, o.Digest(s.Health)
			if s.Recovery && !strings.HasPrefix(o.URL, "http://127.0.0.1:") {
				return errors.New("private restore requires an approved loopback test origin")
			}
			if !dry {
				if e = o.Probe(ctx, s); e != nil {
					if _, ok := ctx.Value(writerKey{}).(queuedWriter); ok {
						return errors.Join(agent.Refusal("readiness_failed"), e)
					}
					return e
				}
			}
		}
		if dry {
			return nil
		}
		var e error
		c, e = db.StageArtifact(s, c)
		return e
	}
	if !dry {
		err = m.updateSite(ctx, domain, false, prepare)
		return
	}
	err = m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.Site(domain)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return errors.New("foreign site")
		}
		return prepare(db, s)
	})
	return
}

func (m SiteManager) checkArtifact(ctx context.Context, db *inventory.Store, s site.Site, c site.Candidate) error {
	if s.Type == "static" {
		manifest, err := static.Verify(ctx, m.host.publicRoot(), s.ID, c.Digest)
		if err != nil {
			return err
		}
		if manifest.IndexAt(c.Folder) != c.IndexHash {
			return errors.New("static index changed")
		}
		return nil
	}
	if s.Recovery && !strings.HasPrefix(c.Origin.URL, "http://127.0.0.1:") {
		return errors.New("private restore requires an approved loopback test origin")
	}
	o, err := db.Approved(s, c.Origin.URL)
	if err != nil {
		return err
	}
	if o != c.Origin {
		return errors.New("approved address changed; deploy the upstream again")
	}
	return o.Probe(ctx, s)
}

func (m SiteManager) switchDirect(ctx context.Context, db *inventory.Store, s site.Site, mode, op string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if op == "site.rollback" {
		prior, err := previousRelease(db, s)
		if err != nil {
			return err
		}
		if _, ok := ctx.Value(publicationKey{}).(agent.Request); ok {
			if err = m.checkLocalOrigin(ctx, db, prior.Origin); err != nil {
				return err
			}
		}
		if err = m.checkArtifact(ctx, db, s, prior); err != nil {
			return err
		}
		s.Candidate, err = db.StageArtifact(s, prior)
		if err != nil {
			return err
		}
	} else if err := m.checkArtifact(ctx, db, s, s.Candidate); err != nil {
		return err
	}
	return m.publish(ctx, db, s, mode, op, nil)
}
