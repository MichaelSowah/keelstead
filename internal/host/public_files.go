// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
	"github.com/keelstead/keelstead/internal/tree"
)

// publicFiles is the version that one folder of checked files makes on a static
// site.
type publicFiles struct {
	prepared inventory.Prepared
	report   checkRecord
	folder   string
	next     site.Candidate
}

// publicOf makes it from the list of the files alone, for a review. Nil keeps
// the choice of the version online.
func (m SiteManager) publicOf(s site.Site, p inventory.Prepared, folder *string, spa *bool) (f publicFiles, err error) {
	f.prepared = p
	if err = json.Unmarshal([]byte(p.Report), &f.report); err != nil {
		return f, err
	}
	if f.report.Working {
		f.prepared.Origin, f.prepared.Name = site.EditedOrigin, ""
	}
	if folder == nil {
		return f, agent.Refusal("invalid")
	}
	f.folder = *folder
	choice := StaticChoice{SPA: spa}
	if !slices.ContainsFunc(f.report.View.Public, func(v management.PublicFolder) bool { return v.Path == f.folder }) {
		return f, folderRefusal(site.FolderMissing)
	}
	list, err := tree.Read(m.host.treeRoot(), p.Files)
	if err != nil {
		return f, errors.Join(agent.Refusal("prepared_changed"), err)
	}
	files, err := static.Sent(list, f.folder)
	if err != nil {
		return f, folderRefusal(err)
	}
	if files.FileAt("", site.IndexFile(s.Active)) == "" {
		// The new files have none with the name that was chosen before.
		index := site.StaticIndexFile
		choice.Index = &index
	}
	sent := f.sent()
	f.next = site.Candidate{Digest: files.Digest(), Static: nextStatic(s, sent.record(), choice, "", files)}
	f.next.IndexHash = files.IndexOf(f.next)
	return f, folderRefusal(files.CheckChoice("", f.next.Static))
}

func (f publicFiles) sent() SentFiles {
	p := f.prepared
	return SentFiles{Tree: p.Files, Folder: f.folder, Origin: p.Origin, Revision: p.Revision, Name: p.Name, Digest: f.next.Digest}
}

// release publishes these files with exactly the choices of the review.
func (f publicFiles) release(expected int64) DirectRelease {
	sent, next := f.sent(), f.next.Static
	choice := StaticChoice{Index: &next.Index, SPA: &next.SPA}
	if next.Missing == site.NoMissingPage {
		choice.Missing = new(bool)
	}
	return DirectRelease{Kind: "static", Expected: expected, Sent: &sent, Choice: choice}
}

// review shows the version beside the one online.
func (m SiteManager) reviewPublic(s site.Site, f publicFiles, p *management.DeploymentPlan) {
	v := f.report.View
	if v.Commit != nil {
		v.Commit.Online = v.Commit.ID == s.Active.Revision()
	}
	p.Project, p.Release = &v, f.next.Digest
	p.CurrentCode, p.TargetCode = m.codeOf(s.Active), m.codeOf(f.next)
	p.Static = staticAnswers(s, f.next)
	if s.Revision > 0 {
		p.CurrentStatic = staticAnswers(s, s.Active)
	}
}

func staticAnswers(s site.Site, c site.Candidate) *management.StaticAnswers {
	a := management.StaticAnswers{Index: site.IndexFile(c), SPA: s.SinglePage(c), NotFound: c.Static.Missing}
	if a.NotFound == site.NoMissingPage {
		a.NotFound = ""
	}
	return &a
}

// checkedPublic finds the files that the form of a new static site was checked
// with.
func (m SiteManager) checkedPublic(db *inventory.Store, form management.Setup) (f publicFiles, from site.Source, err error) {
	if err = db.FilesReadyFor(site.Site{Spec: form.Spec()}); err != nil {
		return f, from, folderRefusal(err)
	}
	r, err := m.newSiteCheck(form.Prepared)
	if err != nil {
		return f, from, err
	}
	p, from, err := r.first()
	if err != nil {
		return f, from, err
	}
	f, err = m.publicOf(site.Site{Spec: form.Spec()}, p, form.Folder, form.SPA)
	return f, from, err
}

// publicFor finds checked files of a static site again. Call it under the lock
// of the server, see preparedFor.
func (m SiteManager) publicFor(ctx context.Context, db *inventory.Store, s site.Site, id string, folder *string, spa *bool) (f publicFiles, err error) {
	if err = takesFiles(db, s); err != nil {
		return f, err
	}
	p, err := m.preparedFor(ctx, db, s, id, engine.OwnImage{}, nil)
	if err != nil {
		return f, err
	}
	return m.publicOf(s, p, folder, spa)
}

// onlyPublic reports a request for checked files of a static site. It has no
// image, port, commands or database.
func onlyPublic(in management.Selection) bool {
	other := in
	other.Prepared, other.Folder, other.SPA, other.Label, other.Backup, other.Pushed, other.ReviewedPlan = "", nil, nil, "", false, false, ""
	return in.Prepared != "" && in.Folder != nil && in.SPA != nil && string(other.Body()) == "{}"
}

// staticUpdate reviews the next version of a static site from checked files.
func (m SiteManager) staticUpdate(ctx context.Context, db *inventory.Store, s site.Site, in management.Selection, p *management.DeploymentPlan) error {
	if !onlyPublic(in) || in.Label != "" && !site.ValidLabel(in.Label) || routing.CheckMode(s.Domain, s.Mode) != nil {
		return agent.Refusal("invalid")
	}
	if err := changesStatic(s); err != nil {
		return err
	}
	f, err := m.publicFor(ctx, db, s, in.Prepared, in.Folder, in.SPA)
	if err != nil {
		return err
	}
	if err = m.reviewFolder(p, db, s, s, f.next); err != nil {
		return err
	}
	m.reviewPublic(s, f, p)
	p.Folder = &f.folder
	return losesFiles(ctx, db, s, f.next, p)
}

// changesStatic refuses a new version while the site cannot take one.
func changesStatic(s site.Site) error {
	switch {
	case s.Revision == 0:
		return agent.Refusal("deployment_required")
	case s.Stopped:
		return agent.Refusal("site_stopped")
	case s.Candidate.Open():
		return agent.Refusal("candidate_pending")
	}
	return nil
}

// losesFiles names the versions whose files go once the next one is online. See
// cleanPublic. One from the terminal removes nothing.
func losesFiles(ctx context.Context, db *inventory.Store, s site.Site, next site.Candidate, p *management.DeploymentPlan) error {
	if next.Static.Rule != site.UploadRule {
		return nil
	}
	old, err := db.OldFiles(ctx, s, next.Digest)
	for _, r := range old {
		p.RemovesFiles = append(p.RemovesFiles, management.RemovedVersion{Revision: r.Revision, PublishedAt: r.Published.UTC().Format(time.RFC3339), Label: r.Label, Files: r.Digest})
	}
	return err
}

// launchPublic makes the version of a review. The files and choices must still
// be the ones that it showed.
func (m SiteManager) launchPublic(ctx context.Context, db *inventory.Store, s site.Site, in management.Selection, reviewed site.Candidate, expected int64) (site.Candidate, error) {
	f, err := m.publicFor(ctx, db, s, in.Prepared, in.Folder, in.SPA)
	if err != nil {
		return site.Candidate{}, err
	}
	if f.next != reviewed {
		return site.Candidate{}, agent.Refusal("prepared_changed")
	}
	r := f.release(expected)
	r.Label = in.Label
	out, err := m.PrepareRelease(ctx, s.Domain, r)
	return out.Candidate, err
}

// publish puts these files into the form of a new site, as use does for others.
func (f plannedForm) publish(n publicFiles) plannedForm {
	p := n.prepared
	f.Prepared, f.Digest, f.Folder, f.SPA = p.ID, n.next.Digest, &n.folder, &n.next.Static.SPA
	f.Tree, f.Static = &site.Tree{Files: p.Files, Origin: p.Origin, Revision: p.Revision, Name: p.Name}, &n.next.Static
	return f
}

// planned are the files of a setup that goes on, without its check.
func (f plannedForm) planned() publicFiles {
	return publicFiles{folder: *f.Folder, next: f.candidate(""),
		prepared: inventory.Prepared{ID: f.Prepared, Files: f.Tree.Files, Origin: f.Tree.Origin, Revision: f.Tree.Revision, Name: f.Tree.Name}}
}

// otherPublic takes another check for the setup of a static site.
func (m SiteManager) otherPublic(ctx context.Context, db *inventory.Store, s site.Site, c inventory.PlannedChange, f plannedForm, given *management.Setup) (inventory.PlannedChange, plannedForm, publicFiles, error) {
	var n publicFiles
	if s.Revision > 0 || given.Writable != nil || given.Start != "" {
		return c, f, n, agent.Refusal("invalid")
	}
	folder, spa := f.Folder, f.SPA
	if given.SPA != nil {
		folder, spa = given.Folder, given.SPA
	}
	n, err := m.publicFor(ctx, db, s, given.Prepared, folder, spa)
	if err != nil {
		return c, f, n, err
	}
	f = f.publish(n)
	c, err = replan(c, f, "")
	return c, f, n, err
}

// stagePublic finds files that were checked on the production site, for its
// staging copy. The first version of a copy answers as production does.
func (m SiteManager) stagePublic(ctx context.Context, db *inventory.Store, prod, stage site.Site, in management.Selection) (f publicFiles, err error) {
	if err = takesFiles(db, stage); err != nil {
		return f, err
	}
	if stage.Stopped {
		return f, agent.Refusal("site_stopped")
	}
	if stage.Candidate.Open() && !copyWaits(prod, stage) {
		return f, agent.Refusal("candidate_pending")
	}
	p, err := m.preparedFor(ctx, db, prod, in.Prepared, engine.OwnImage{}, nil)
	if err != nil {
		return f, err
	}
	if stage.Revision == 0 {
		stage.Active = prod.Active
	}
	return m.publicOf(stage, p, in.Folder, in.SPA)
}

// copyWaits reports a new copy that only has the version of production, which
// Keelstead put there itself. Another version can take its place.
func copyWaits(prod, stage site.Site) bool {
	return stage.Revision == 0 && stage.Candidate.Open() && stage.Candidate.SameRelease(prod.Active)
}

// staticStaging reviews checked files for a staging copy.
func (m SiteManager) staticStaging(ctx context.Context, db *inventory.Store, prod, stage site.Site, in management.Selection, p *management.DeploymentPlan) error {
	if !onlyPublic(in) || in.Label != "" || in.Backup || in.Pushed {
		return agent.Refusal("invalid")
	}
	f, err := m.stagePublic(ctx, db, prod, stage, in)
	if err != nil {
		return err
	}
	owner := stage
	if stage.Revision == 0 {
		owner = prod
	}
	if err = m.reviewFolder(p, db, stage, owner, f.next); err != nil {
		return err
	}
	m.reviewPublic(stage, f, p)
	p.Folder = &f.folder
	return nil
}

// launchStatic makes the version of that review.
func (m SiteManager) launchStatic(ctx context.Context, domain string, in management.Selection, expected int64) (c site.Candidate, err error) {
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, stage site.Site) error {
		prod, e := db.StagingSource(stage)
		if e != nil {
			return e
		}
		f, e := m.stagePublic(ctx, db, prod, stage, in)
		if e == nil {
			e = m.verifiedTree(ctx, f.prepared.Files)
		}
		if e != nil {
			return e
		}
		waits := copyWaits(prod, stage)
		if waits {
			// Only one version can wait. A stop from here on leaves a copy without
			// one, and the same request then works again.
			if e = db.DiscardArtifact(stage); e != nil {
				return e
			}
		}
		out, e := m.PrepareRelease(ctx, stage.Domain, f.release(expected))
		if e != nil && waits {
			if now, err := db.Site(stage.Domain); err != nil {
				e = errors.Join(e, err)
			} else if !now.Candidate.Open() {
				_, err = db.StageArtifact(now, stage.Candidate)
				e = errors.Join(e, err)
			}
		}
		c = out.Candidate
		return e
	})
	return
}
