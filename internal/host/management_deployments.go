// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func (m SiteManager) deploymentRead(ctx context.Context, id string, read func(*inventory.Store, site.Site) error) error {
	return m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		s, err := db.ActiveEnvironment(ctx, id)
		if err != nil {
			return err
		}
		if s.ServerID != h.ID || s.ID != id {
			return site.ErrMissing
		}
		return read(db, s)
	})
}

var (
	phpRelease = regexp.MustCompile(`^FrankenPHP v[0-9.]+ (PHP 8\.[456]\.[0-9]{1,9}) extensions `)
	goRelease  = regexp.MustCompile(`^go([0-9]{1,9}\.[0-9]{1,9}(?:\.[0-9]{1,9})?(?:rc[0-9]{1,9})?)$`)
)

// artifact adds the folder and files a visitor or operator should know of.
func (m SiteManager) artifact(s site.Site, c site.Candidate) (management.Artifact, error) {
	a, err := deploymentArtifact(s, c)
	a.Folder, a.Files = c.Folder, m.served(s, c)
	if s.Type != "static" {
		at := s.As(c)
		a.Port, a.Health, a.RanWith = at.Port, at.Health, ranWith(s, c)
	}
	if s.Type == "php" && c.FromFiles() && err == nil {
		var v site.PHPSettings
		v, err = c.PHP()
		a.PHP = &v
	}
	if c.Listed() && err == nil {
		var folders []site.Folder
		folders, err = c.WritableFolders()
		a.Kept, a.Start = paths(folders), c.Tree.StartLine()
	}
	return a, err
}

// Never project raw runtime output, registry paths or origin addresses.
func deploymentArtifact(s site.Site, c site.Candidate) (management.Artifact, error) {
	if s.Direct() {
		// Inventory validates the stored artifact when loading it.
		return management.Artifact{Kind: s.Type, Digest: "sha256:" + c.Digest}, nil
	}
	if err := s.Allows(c.Image); err != nil {
		return management.Artifact{}, err
	}
	_, digest, _ := strings.Cut(c.Image, "@")
	a := management.Artifact{Kind: "image", Digest: digest}
	switch s.Type {
	case "php":
		if v := phpRelease.FindStringSubmatch(c.Runtime); v != nil {
			a.Runtime = v[1]
		}
	case "go":
		if v := goRelease.FindStringSubmatch(c.Runtime); v != nil {
			a.Runtime = "Go " + v[1]
		}
	case "node", "python":
		if s.ValidRuntime(c.Runtime) {
			a.Runtime = c.Runtime
		}
	}
	return a, nil
}

func (m SiteManager) ManagementRelease(ctx context.Context, id string, revision int64) (out management.ReleaseDetail, err error) {
	err = m.deploymentRead(ctx, id, func(db *inventory.Store, s site.Site) error {
		r, e := db.PublishedRelease(ctx, id, revision)
		if e != nil {
			return e
		}
		c, _, e := db.Deployment(s, revision)
		if e != nil {
			return e
		}
		out.EnvironmentID = id
		out.Release = m.history(r, s.Revision)
		out.Artifact, e = m.artifact(s, c)
		out.Folder = out.Artifact.Folder
		return e
	})
	return
}

func candidateCode(step string) string {
	switch step {
	case "pulling", "creating", "starting", "probing", "ready", "removing", "failed", "discarded":
		return step
	}
	return "other"
}

func (m SiteManager) ManagementCandidate(ctx context.Context, id string) (out management.CandidateStatus, err error) {
	err = m.deploymentRead(ctx, id, func(_ *inventory.Store, s site.Site) error {
		out.EnvironmentID = id
		c := s.Candidate
		if !c.Open() {
			return nil
		}
		if candidateCode(c.Step) == "other" {
			return errors.New("invalid private candidate state")
		}
		a, e := m.artifact(s, c)
		if e != nil {
			return e
		}
		out.Candidate = &management.PrivateCandidate{ID: c.ID, Step: c.Step, Artifact: a}
		return nil
	})
	return
}

func (m SiteManager) ManagementCI(ctx context.Context, id string) (out management.CIHistory, err error) {
	err = m.deploymentRead(ctx, id, func(db *inventory.Store, s site.Site) error {
		rows, e := db.CIHistoryContext(ctx, id)
		if e != nil {
			return e
		}
		out.EnvironmentID = id
		out.Items = make([]management.CIRequest, 0, len(rows))
		for _, r := range rows {
			code := ""
			if skipped, e := db.CISkipped(r.Job); e != nil {
				return e
			} else if skipped {
				code = management.CISkipped
			}
			at, e := time.Parse(time.DateTime, r.Started)
			if e != nil {
				return e
			}
			if s.Allows(r.Image) != nil || (r.Mode != "local" && r.Mode != "public") {
				return errors.New("invalid CI record")
			}
			_, digest, _ := strings.Cut(r.Image, "@")
			step := r.Switch
			switch step {
			case "":
				step = "none"
			case "switching", "failed", "draining", "complete":
			default:
				step = "other"
			}
			out.Items = append(out.Items, management.CIRequest{
				StartedAt: at.UTC().Format(time.RFC3339), Visibility: r.Mode,
				ExpectedRevision: r.Expected, CommittedRevision: r.Revision,
				CandidateStep: candidateCode(r.Candidate), RouteStep: step, Digest: digest, Code: code,
			})
		}
		return nil
	})
	return
}

func (m SiteManager) ManagementSources(ctx context.Context, id string) (management.ApprovedSources, error) {
	out := management.ApprovedSources{EnvironmentID: id, Origins: []management.ApprovedOrigin{}}
	err := m.deploymentRead(ctx, id, func(db *inventory.Store, s site.Site) error {
		switch {
		case s.Type == "proxy":
			rows, more, e := db.OriginPage(ctx, s)
			if e != nil {
				return e
			}
			for _, o := range rows {
				out.Origins = append(out.Origins, management.ApprovedOrigin{URL: o.URL, Address: o.Address})
			}
			out.Truncated = more
			if s.Revision > 0 && !s.Recovery {
				if pin, err := db.Approved(s, s.Active.Origin.URL); err == nil && pin == s.Active.Origin {
					out.Active = &management.ApprovedOrigin{URL: pin.URL, Address: pin.Address}
				}
			}
		case s.Container():
			// ActiveEnvironment validates the repository using site.Repository.
			out.Repository = s.Repository
		}
		return nil
	})
	if err != nil {
		return management.ApprovedSources{}, err
	}
	return out, nil
}
