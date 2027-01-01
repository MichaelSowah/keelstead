// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

var (
	errContainerOnly = errors.New("operation requires a PHP, Go or Docker Image site")
	errOriginChanged = errors.New("approved address changed; deploy the upstream again")
	// The terminal has no page that shows what it is, so it asks for one more word.
	errPrivateUpstream = errors.New("this service is on this server or in a private network; add --allow-private to approve it")
)

func (l layout) publicRoot() string {
	return filepath.Join(filepath.Dir(filepath.Dir(l.sites)), filepath.Base(static.Root))
}

// AuthorizeOrigin approves a destination on the internet, or a loopback port as
// before v0.7.1. AuthorizePrivate also approves any other private one.
func (m SiteManager) AuthorizeOrigin(ctx context.Context, domain, url string, test bool) (site.Origin, error) {
	return m.authorizeOrigin(ctx, domain, url, test, false)
}

func (m SiteManager) AuthorizePrivate(ctx context.Context, domain, url string, test bool) (site.Origin, error) {
	return m.authorizeOrigin(ctx, domain, url, test, true)
}

func (m SiteManager) authorizeOrigin(ctx context.Context, domain, url string, test, private bool) (o site.Origin, err error) {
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
		list, e := m.newUpstreams(ctx, db, s, url)
		if e != nil {
			return e
		}
		if o = list[0]; !private && (o.Local() || o.Private()) && !o.Plain() {
			return errPrivateUpstream
		}
		return db.ApproveOrigin(s, o)
	})
	return
}

func (m SiteManager) Prepare(ctx context.Context, domain, kind, input string, expected int64, dry bool) (site.Candidate, error) {
	out, err := m.PrepareRelease(ctx, domain, DirectRelease{Kind: kind, Input: input, Expected: expected, Dry: dry})
	return out.Candidate, err
}

// DirectRelease selects a build directory or an approved upstream. Nil keeps
// the active folder or files and an empty value clears them.
type DirectRelease struct {
	Kind, Input   string
	Folder, Files *string
	// Health is another readiness path of an upstream. Empty keeps the site's.
	Health string
	// KeepHost of a proxy sends the visitor's domain. Nil keeps the site's.
	KeepHost *bool
	Expected int64
	Dry      bool
	// Sent replaces Input for a static site, see SentFiles.
	Sent   *SentFiles
	Choice StaticChoice
	// Label is what the operator calls this version.
	Label string
}

// Prepared adds what visitors can download without the application.
type Prepared struct {
	site.Candidate
	Site   site.Site // As it was before this candidate.
	Served static.Served
	// LeftOut names the sent files that are not published.
	LeftOut []string
}

// PrepareRelease resolves the folder and files before comparing with a
// waiting candidate.
func (m SiteManager) PrepareRelease(ctx context.Context, domain string, r DirectRelease) (out Prepared, err error) {
	prepare := func(db *inventory.Store, s site.Site) error {
		if !s.Direct() || s.Type != r.Kind || r.Files != nil && s.Type != "proxy" || (r.Sent != nil || r.Choice != StaticChoice{}) && s.Type != "static" {
			return errors.New("deployment input does not match site type")
		}
		if !r.Dry && r.Expected != s.Revision {
			return errors.New("active revision changed")
		}
		out.Site = s
		c, preview := &out.Candidate, r.Dry || s.Candidate.Open()
		c.Folder, c.Label = chosenFolder(s, r.Folder), r.Label
		if s.Type == "static" {
			if e := checkFolderChoice(db, s, *c); e != nil {
				return e
			}
			files, e := m.staticFiles(ctx, db, s, r, preview, c)
			if e != nil {
				return folderRefusal(e)
			}
			out.LeftOut = files.LeftOut()
			if !r.Dry && s.Candidate.Open() && c.SameRelease(s.Candidate) {
				if err := m.checkArtifact(ctx, db, s, s.Candidate); err != nil {
					return err
				}
			}
		} else {
			o, e := db.Approved(s, site.CleanOrigin(r.Input))
			if e != nil {
				return e
			}
			c.Serving = site.Serving{Health: r.Health}
			if e = checkServingChoice(db, s, c.Serving); e != nil {
				return e
			}
			if c.Host, e = forwardHost(db, s, o); e != nil {
				return e
			}
			if r.KeepHost != nil {
				c.Host = sends(*r.KeepHost)
			}
			*c = c.Forwards(o, s.As(*c).Health)
			if e = recoveryOrigin(db, s, o); e != nil {
				return e
			}
			probe := func() error {
				if r.Dry {
					return nil
				}
				return m.probeOrigin(ctx, db, s.As(*c), *c)
			}
			if e = m.proxyFiles(ctx, db, s, r, preview, &out, probe); e != nil {
				return folderRefusal(e)
			}
		}
		if r.Dry {
			return nil
		}
		var e error
		if p := pushOf(ctx); p != nil {
			out.Candidate, e = db.StagePushed(s, *c, p.grant.Actor, p.grant.Mode)
			return keyError(e)
		}
		out.Candidate, e = db.StageArtifact(s, *c)
		return e
	}
	if !r.Dry {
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

// proxyFiles publishes new files, or verifies the ones a release keeps. The
// first staging release starts from a separate copy of production's files.
// The application is probed after every refusal and before files are written.
func (m SiteManager) proxyFiles(ctx context.Context, db *inventory.Store, s site.Site, r DirectRelease, preview bool, out *Prepared, probe func() error) error {
	c, root := &out.Candidate, m.host.publicRoot()
	ready, err := db.FoldersReady()
	if err != nil {
		return err
	}
	src, kept, copied := "", s.Active.Files, ""
	switch {
	case r.Files != nil && *r.Files != "":
		if !ready {
			return site.FolderUpgrade
		}
		src = *r.Files
	case r.Files != nil:
		kept = ""
		if r.Folder == nil {
			c.Folder = ""
		}
	case ready && s.Revision == 0 && s.EnvironmentName == "staging":
		prod, err := db.StagingSource(s)
		if err != nil {
			return err
		}
		if prod.Active.Files != "" {
			if r.Folder == nil {
				c.Folder = prod.Active.Folder
			}
			// Verify production first. The copy must then match its record.
			if err = m.checkFiles(ctx, prod, prod.Active); err != nil {
				return fmt.Errorf("production files: %w", err)
			}
			dir, err := static.Directory(root, prod.ID, prod.Active.Files)
			if err != nil {
				return err
			}
			src, copied = filepath.Join(dir, "public"), prod.Active.Files
		}
	}
	check := func(b static.Manifest) error {
		c.Files = b.Digest()
		if copied != "" && c.Files != copied {
			return errors.New("production files changed while copying")
		}
		if err := db.CheckFolder(s, *c); err != nil {
			return err
		}
		if err := b.CheckFiles(c.Folder, s.As(*c).Health); err != nil {
			return err
		}
		return probe()
	}
	var manifest static.Manifest
	switch {
	case src != "":
		manifest, err = static.Publish(ctx, root, s.ID, src, site.TerminalRule, check, preview)
	case kept != "":
		if manifest, err = static.Verify(ctx, root, s.ID, kept, site.TerminalRule); err == nil {
			err = check(manifest)
		}
	default:
		if err = db.CheckFolder(s, *c); err != nil {
			return err
		}
		return probe()
	}
	out.Served = manifest.Serves(c.Folder)
	return err
}

var errRecoveryOrigin = errors.New("private restore requires an approved loopback test origin")

// probeOrigin asks the service of one version. It gives a dashboard job the
// reason for a failed probe.
func (m SiteManager) probeOrigin(ctx context.Context, db *inventory.Store, s site.Site, c site.Candidate) error {
	if c.Host != "" {
		if err := m.checkUse(ctx, db, c); err != nil {
			return err
		}
		return folderRefusal(m.tools.upstream.Ask(ctx, c, s))
	}
	err := m.tools.upstream.Ask(ctx, c, s)
	if _, ok := ctx.Value(writerKey{}).(queuedWriter); ok && err != nil {
		return errors.Join(agent.Refusal("readiness_failed"), err)
	}
	return err
}

// bundleCheck ties published files to the release that recorded them.
func bundleCheck(s site.Site, c site.Candidate) func(static.Manifest) error {
	return func(b static.Manifest) error {
		if b.Digest() != s.Bundle(c) || s.Type == "static" && (b.IndexOf(c) != c.IndexHash || c.Static.Chosen() && b.CheckChoice(c.Folder, c.Static) != nil) {
			return errors.New("static release changed")
		}
		if s.Type == "proxy" {
			return b.CheckFiles(c.Folder, s.As(c).Health)
		}
		return nil
	}
}

func (m SiteManager) checkFiles(ctx context.Context, s site.Site, c site.Candidate) error {
	if s.Bundle(c) == "" {
		return nil
	}
	manifest, err := static.Verify(ctx, m.host.publicRoot(), s.ID, s.Bundle(c), staticRule(c))
	if err != nil {
		return err
	}
	return bundleCheck(s, c)(manifest)
}

func (m SiteManager) checkArtifact(ctx context.Context, db *inventory.Store, s site.Site, c site.Candidate) error {
	if err := presentFiles(ctx, db, s, c); err != nil {
		return err
	}
	if err := m.checkFiles(ctx, s, c); err != nil || s.Type == "static" {
		return err
	}
	return m.checkOrigin(ctx, db, s, c)
}

func (m SiteManager) checkOrigin(ctx context.Context, db *inventory.Store, s site.Site, c site.Candidate) error {
	if err := recoveryOrigin(db, s, c.Origin); err != nil {
		return err
	}
	if db.Approves(s, c) != nil {
		if o, err := db.Approved(s, c.Origin.URL); err != nil {
			return err
		} else if o != c.Origin {
			return errOriginChanged
		}
	}
	return m.probeOrigin(ctx, db, s.As(c), c)
}

func (m SiteManager) switchDirect(ctx context.Context, db *inventory.Store, s site.Site, mode, op string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if op == "site.rollback" {
		prior, err := m.rollbackTarget(ctx, db, s)
		if err != nil {
			return err
		}
		if _, ok := ctx.Value(publicationKey{}).(agent.Request); ok {
			if err = m.checkUse(ctx, db, prior); err != nil {
				return err
			}
		}
		undo := func(cause error) error { return cause }
		if s.HasForwards() {
			if undo, err = approveFor(db, s, prior.Origin); err != nil {
				return err
			}
		}
		if err = m.checkArtifact(ctx, db, s, prior); err != nil {
			return undo(err)
		}
		s.Candidate, err = db.StageArtifact(s, prior)
		if err != nil {
			return undo(err)
		}
		if err = m.publish(ctx, db, s, mode, op, nil); err != nil {
			return undo(err)
		}
		return nil
	} else if err := m.checkArtifact(ctx, db, s, s.Candidate); err != nil {
		return err
	}
	return m.publish(ctx, db, s, mode, op, nil)
}
