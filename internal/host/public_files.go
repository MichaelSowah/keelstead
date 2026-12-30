// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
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
	choice   StaticChoice
	next     site.Candidate
}

// publicOf makes it from the list of the files alone, for a review. Nil keeps
// the choice of the version online.
func (m SiteManager) publicOf(s site.Site, p inventory.Prepared, folder *string, spa *bool) (f publicFiles, err error) {
	f.prepared = p
	if err = json.Unmarshal([]byte(p.Report), &f.report); err != nil {
		return f, err
	}
	if folder == nil {
		return f, agent.Refusal("invalid")
	}
	f.folder, f.choice.SPA = *folder, spa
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
		f.choice.Index = &index
	}
	sent := f.sent()
	f.next = site.Candidate{Digest: files.Digest(), Static: nextStatic(s, sent.record(), f.choice, "", files)}
	f.next.IndexHash = files.IndexOf(f.next)
	return f, folderRefusal(files.CheckChoice("", f.next.Static))
}

func (f publicFiles) sent() SentFiles {
	p := f.prepared
	return SentFiles{Tree: p.Files, Folder: f.folder, Origin: p.Origin, Revision: p.Revision, Name: p.Name, Digest: f.next.Digest}
}

// release publishes these files with the choices of the review.
func (f publicFiles) release(expected int64) DirectRelease {
	sent := f.sent()
	return DirectRelease{Kind: "static", Expected: expected, Sent: &sent, Choice: f.choice}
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

// publish puts these files into the form of a new site, as use does for others.
func (f plannedForm) publish(n publicFiles) plannedForm {
	p := n.prepared
	f.Prepared, f.Digest, f.Folder, f.SPA = p.ID, n.next.Digest, &n.folder, &n.next.Static.SPA
	f.Tree, f.Static = &site.Tree{Files: p.Files, Origin: p.Origin, Revision: p.Revision, Name: p.Name}, &n.next.Static
	return f
}

// planned are the files of a setup that goes on, without its check.
func (f plannedForm) planned() publicFiles {
	return publicFiles{folder: *f.Folder, choice: StaticChoice{SPA: f.SPA}, next: f.candidate(""),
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
