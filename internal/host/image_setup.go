// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// ownImage writes the kept folders and the start command of a form for a Docker
// site as its first version has them.
func (f plannedForm) ownImage() (plannedForm, error) {
	folders, err := management.Takes("docker", f.Writable, "")
	if err != nil {
		return f, folderRefusal(err)
	}
	start, err := management.StartOf(f.Start)
	if err != nil {
		return f, folderRefusal(err)
	}
	f.Writable = append([]management.WritableFolder{}, f.Writable...)
	f.Tree = &site.Tree{Folders: site.EncodeFolders(folders), Start: start}
	return f, nil
}

// otherImage takes folders and a start command for a setup that did not finish,
// because its image needed them. Changed says that the version is another one.
func (m SiteManager) otherImage(db *inventory.Store, s site.Site, c inventory.PlannedChange, f plannedForm, given *management.Setup) (_ inventory.PlannedChange, _ plannedForm, changed bool, err error) {
	if given == nil {
		given = &management.Setup{}
	}
	if given.Prepared != "" || given.Folder != nil || given.SPA != nil || f.Tree == nil {
		return c, f, false, agent.Refusal("invalid")
	}
	if s.Revision > 0 {
		if given.Writable != nil || given.Start != "" {
			return c, f, false, agent.Refusal("stale_plan")
		}
		return c, f, false, nil
	}
	was := *f.Tree
	if given.Writable != nil {
		f.Writable, c.Folders = given.Writable, siteFolders(given.Writable)
	} else {
		list, err := db.Folders(s.ID)
		if err != nil {
			return c, f, false, err
		}
		f.Writable = savedRows(list)
	}
	if given.Start != "" {
		f.Start = given.Start
	}
	if f, err = f.ownImage(); err != nil || *f.Tree == was {
		return c, f, false, err
	}
	c, err = replan(c, f, c.Image)
	return c, f, true, err
}

func savedRows(list []inventory.SiteFolder) []management.WritableFolder {
	rows := []management.WritableFolder{}
	for _, f := range list {
		if f.Listed {
			rows = append(rows, folderSetting(f))
		}
	}
	return rows
}

// reviewImage shows what a version of a Docker site is started with besides its
// image.
func reviewImage(s site.Site, next site.Candidate, rows []management.WritableFolder, p *management.DeploymentPlan) {
	if !next.Listed() {
		return
	}
	now, _ := s.Active.WritableFolders()
	p.Folders = []management.FolderRow{}
	for _, r := range rows {
		p.Folders = append(p.Folders, management.FolderRow{WritableFolder: r, Used: slices.Contains(now, site.Folder{Path: r.Path, Kept: true})})
	}
	p.Start = next.Tree.StartLine()
	if s.Active.ID != "" {
		p.StartChange = startChange(s.Active, next)
	}
	p.Interrupts = interrupts(s, next)
}

// interrupts says that a review has to announce that the site is off for a
// moment.
func interrupts(s site.Site, next site.Candidate) bool {
	return s.Revision > 0 && !s.Stopped && s.StopsFirst(next)
}

// describeTime leaves room for the answer to the page. See agent.lookupImage.
const describeTime = 2500 * time.Millisecond

// describeImage reads what the image says about itself. Only a wrong processor
// is a refusal. Any other failure leaves the form for the operator to fill in.
func describeImage(ctx context.Context, d candidateEngine, found management.ImageLookup) (out management.ImageDescription, err error) {
	reader, ok := d.(interface {
		Describe(ctx context.Context, repository, digest string) (engine.Description, error)
	})
	if !ok {
		return out, nil
	}
	ctx, cancel := context.WithTimeout(ctx, describeTime)
	defer cancel()
	v, err := reader.Describe(ctx, found.Repository, found.Digest)
	if errors.Is(err, engine.ErrImagePlatform) {
		return out, agent.Refusal("wrong_platform")
	}
	if err != nil {
		return out, nil
	}
	out = management.ImageDescription{Folders: append([]string{}, v.Folders...), Start: v.Start, Administrator: v.Administrator}
	if len(v.Ports) == 1 {
		out.Port = v.Ports[0]
	} else {
		out.Ports = v.Ports
	}
	return out, nil
}

// nextImage gives a reviewed version of a Docker site its folders and its start
// command, as the launch will. The first version of a staging copy has those of
// production.
func (m SiteManager) nextImage(db *inventory.Store, s, owner site.Site, next *site.Candidate, p *management.DeploymentPlan) error {
	if s.Type != "docker" {
		return nil
	}
	var rows []management.WritableFolder
	if owner.ID != s.ID {
		if !next.Listed() {
			return nil
		}
		folders, err := next.WritableFolders()
		if err != nil {
			return err
		}
		rows = management.FolderRows(folders)
	} else {
		r, err := db.NextRelease(s, site.Release{Image: next.Image})
		if err != nil {
			return folderRefusal(err)
		}
		next.Tree = r.Tree
		list, err := db.Folders(s.ID)
		if err != nil {
			return err
		}
		rows = savedRows(list)
	}
	reviewImage(s, *next, rows, p)
	return nil
}

// restarts reports a request that puts the version online again.
func restarts(op string, in management.Selection) bool {
	switch management.StageVerb(op) {
	case "restart", "publish", management.ChangeMainName, management.ApplicationPassword:
		return true
	case "runtime", "env-set", "env-unset":
		return in.Restart
	}
	return false
}

func overlapPlan(s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	if in.Overlap == nil || s.Type != "docker" || !s.Managed {
		return p, agent.Refusal("invalid")
	}
	if *in.Overlap == s.Overlap {
		return p, agent.Refusal("stale_plan")
	}
	if s.Candidate.Open() {
		return p, agent.Refusal("candidate_pending")
	}
	p.Scope, p.Overlap = s.EnvironmentName, in.Overlap
	p.Plan = planHash("overlap/v1", b.Server, b.Inventory, s.ID, s.Revision, s.Overlap)
	return p, nil
}

func (m SiteManager) saveOverlap(ctx context.Context, r agent.Request) error {
	return m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error {
		return changeOverlap(db, s, *r.Selection.Overlap)
	})
}

// changeOverlap waits for the end of a deployment. If one failed, the version
// before comes back only because the site says that it was stopped.
func changeOverlap(db *inventory.Store, s site.Site, overlap bool) error {
	if s.Candidate.Open() {
		return agent.Refusal("candidate_pending")
	}
	return db.SaveOverlap(s, overlap)
}

// ChangeStart puts the same version of a Docker site online again with another
// start command. An empty one is that of the image.
func (m SiteManager) ChangeStart(ctx context.Context, domain, start string, expected int64) error {
	return m.changeRuntime(ctx, domain, site.Serving{}, ownSettings{start: &start}, true, expected)
}

// checkStart returns a start command as a version saves it.
func checkStart(db *inventory.Store, s site.Site, line string) (string, error) {
	if s.Type != "docker" {
		return "", agent.Refusal("invalid")
	}
	if err := db.CanSaveFolders(s); err != nil {
		return "", folderRefusal(err)
	}
	start, err := management.StartOf(line)
	return start, folderRefusal(err)
}

func imageModel(db *inventory.Store, s site.Site) (*management.ImageModel, error) {
	if s.Type != "docker" {
		return nil, nil
	}
	ready, err := db.AppsReady()
	if err != nil {
		return nil, err
	}
	v := &management.ImageModel{Start: s.Active.Tree.StartLine(), Overlap: s.Overlap}
	if !ready {
		v.Reason = "upgrade_required"
		return v, nil
	}
	next, err := db.NextRelease(s, site.Release{Image: s.Active.Image})
	v.StopsFirst = s.StopsFirst(site.Candidate{Tree: next.Tree})
	return v, err
}
