// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
	"github.com/keelstead/keelstead/internal/tree"
)

// StaticChoice is how the next version of a static site answers. Nil keeps what
// the version online does.
type StaticChoice struct {
	Index *string
	SPA   *bool
	// Missing shows the site's own 404.html at an address without a file.
	Missing *bool
}

// SentFiles are files that the locked helper has unpacked and checked. Only
// Folder is published. Tree is their digest in the private store, and the other
// fields say where they came from.
type SentFiles struct {
	Tree, Folder, Origin, Revision, Name string
	// Digest is the one that a review showed for the public folder.
	Digest string
}

// record is what the version keeps of them.
func (f SentFiles) record() site.Static {
	return site.Static{Rule: site.UploadRule, Origin: f.Origin, Revision: f.Revision, Name: f.Name, Folder: publicFolder(f.Folder)}
}

// staticFiles publishes the files of a new version, or only reads them for a
// preview. The version gets its own choices if the inventory can save them.
func (m SiteManager) staticFiles(ctx context.Context, db *inventory.Store, s site.Site, r DirectRelease, preview bool, c *site.Candidate) (static.Manifest, error) {
	src, rule := r.Input, site.TerminalRule
	from := site.Static{Origin: "terminal"}
	compare := func(static.Manifest) error { return nil }
	if r.Sent != nil {
		if r.Input != "" || r.Folder != nil {
			return static.Manifest{}, errors.New("expected a build directory or sent files, not both")
		}
		c.Folder, rule = "", site.UploadRule
		from = r.Sent.record()
		dir, check, release, err := m.sentFiles(ctx, *r.Sent)
		if err != nil {
			return static.Manifest{}, err
		}
		defer release()
		src, compare = dir, check
	}
	ready, err := db.StaticFilesReady()
	if err != nil {
		return static.Manifest{}, err
	}
	chosen := ready || r.Sent != nil || r.Choice != StaticChoice{}
	from.Rule = rule
	if !preview {
		// A stop can have left the same files, whose removal is recorded already.
		if err = m.takeLeft(ctx, db, s); err != nil {
			return static.Manifest{}, err
		}
	}
	return static.Publish(ctx, m.host.publicRoot(), s.ID, src, rule, func(b static.Manifest) error {
		if chosen {
			c.Static = nextStatic(s, from, r.Choice, c.Folder, b)
			if err := db.CheckFolder(s, *c); err != nil {
				return err
			}
		}
		c.Digest, c.IndexHash = b.Digest(), b.IndexOf(*c)
		return errors.Join(b.CheckChoice(c.Folder, c.Static), compare(b))
	}, preview)
}

func publicFolder(folder string) string {
	if folder == "." {
		return ""
	}
	return folder
}

// nextStatic returns the choices of a new version. What nobody chose stays as it
// is online. The page 404.html is used as soon as the files have one, unless the
// operator turned it off.
func nextStatic(s site.Site, from site.Static, choice StaticChoice, folder string, files static.Manifest) site.Static {
	now, next := s.Active.Static, from
	next.Index, next.SPA, next.Clean = site.IndexFile(s.Active), s.SinglePage(s.Active), true
	if choice.Index != nil {
		next.Index = cmp.Or(*choice.Index, site.StaticIndexFile)
	}
	if choice.SPA != nil {
		next.SPA = *choice.SPA
	}
	off := now.Missing == site.NoMissingPage
	if choice.Missing != nil {
		off = !*choice.Missing
	}
	switch {
	case off:
		next.Missing = site.NoMissingPage
	case choice.Missing != nil, !next.SPA && files.FileAt(folder, site.MissingPage) != "":
		next.Missing = site.MissingPage
	}
	return next
}

// sentFiles holds a checked tree while its public folder is copied. The copy
// must have the names, sizes and contents that the check saw.
func (m SiteManager) sentFiles(ctx context.Context, sent SentFiles) (string, func(static.Manifest) error, func(), error) {
	fail := func(err error) (string, func(static.Manifest) error, func(), error) { return "", nil, nil, err }
	root, folder := m.host.treeRoot(), publicFolder(sent.Folder)
	if folder != "" {
		if err := site.ValidFolder(folder); err != nil {
			return fail(err)
		}
	}
	app, err := tree.Dir(root, sent.Tree)
	if err != nil {
		return fail(err)
	}
	release, err := tree.Hold(ctx, root, sent.Tree)
	if err != nil {
		return fail(err)
	}
	list, err := tree.Verify(ctx, root, sent.Tree)
	if err == nil && folder != "" && !list.HasFolder(folder) {
		err = site.FolderMissing
	}
	if err != nil {
		release()
		return fail(err)
	}
	files := map[string]tree.Entry{}
	for _, e := range list.Entries {
		files[e.Path] = e
	}
	return filepath.Join(app, folder), func(b static.Manifest) error {
		if sent.Digest != "" && b.Digest() != sent.Digest {
			return agent.Refusal("prepared_changed")
		}
		for _, f := range b.Files {
			e, ok := files[filepath.Join(folder, f.Path)]
			if !ok || e.Kind != "" || e.Bytes != f.Bytes || e.SHA256 != f.SHA256 {
				return errors.New("the checked files changed")
			}
		}
		return nil
	}, release, nil
}

// staticRule is the rule that the files of a version were accepted with. Files
// in front of a proxy always come from the terminal.
func staticRule(c site.Candidate) string { return cmp.Or(c.Static.Rule, site.TerminalRule) }

// presentFiles refuses a version whose files Keelstead removed on purpose.
func presentFiles(ctx context.Context, db *inventory.Store, s site.Site, c site.Candidate) error {
	gone, err := withoutFiles(ctx, db, s, c)
	if err == nil && gone {
		err = folderRefusal(site.StaticRemoved)
	}
	return err
}

func withoutFiles(ctx context.Context, db *inventory.Store, s site.Site, c site.Candidate) (bool, error) {
	if s.Type != "static" {
		return false, nil
	}
	removed, err := db.RemovedFiles(ctx, s)
	for _, digest := range removed {
		if digest == c.Digest {
			return true, err
		}
	}
	return false, err
}

// privateFiles checks the files of a private static site against their list.
// Nothing reads them through Caddy there: the guard refuses Keelstead too, and
// no container answers in their place.
func (m SiteManager) privateFiles(ctx context.Context, s site.Site) error {
	if !s.Private || s.Type != "static" || s.Stopped {
		return nil
	}
	return m.checkFiles(ctx, s, s.Active)
}

// privateIndex does the same for a status, but only for the start page.
func (m SiteManager) privateIndex(s site.Site) error {
	if !s.Private || s.Type != "static" || s.Stopped {
		return nil
	}
	return static.CheckIndex(m.host.publicRoot(), s.ID, s.Active)
}
