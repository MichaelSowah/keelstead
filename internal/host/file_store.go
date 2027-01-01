// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// ManagementCheck is one check, whoever started it.
func (m SiteManager) ManagementCheck(ctx context.Context, id string) (out management.FileCheck, err error) {
	if !backup.ValidID(id) {
		return out, site.ErrMissing
	}
	c, err := readCheck(filepath.Join(m.host.incoming(), checkPrefix+id))
	if errors.Is(err, os.ErrNotExist) || err == nil && (c.bad || c.old()) {
		return out, site.ErrMissing
	}
	if err != nil {
		return out, err
	}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		list, e := db.PreparedFiles(ctx, "")
		if e != nil {
			return e
		}
		sources, e := db.FileSources(ctx)
		if e != nil {
			return e
		}
		out, e = m.checkView(ctx, db, c, list, sources)
		return e
	})
	return out, err
}

// checkView completes what a stopped process could not write any more.
func (m SiteManager) checkView(ctx context.Context, db *inventory.Store, c checkFile, ready []inventory.Prepared, sources map[string]site.Source) (management.FileCheck, error) {
	r := c.rec
	if r.View.State == "running" && !c.live {
		r = endedCheck(r, ready)
	}
	if r.View.State == "ready" && r.View.Site != "" {
		var online site.Candidate
		if r.Again != "" || r.Working || r.Base != "" {
			s, err := db.ActiveEnvironment(ctx, r.View.Site)
			if err != nil {
				return r.View, err
			}
			online = s.Active
		}
		r.View.Changed = r.changed(sources[r.View.Site], online, m.imageNames())
	}
	return r.View, nil
}

func (m SiteManager) imageNames() (names []string) {
	for _, p := range m.allImages() {
		names = append(names, p.Image)
	}
	return names
}

// endedCheck is the result of a check whose process is gone. The inventory knows if
// it was finished.
func endedCheck(r checkRecord, ready []inventory.Prepared) checkRecord {
	at := slices.IndexFunc(ready, func(p inventory.Prepared) bool { return p.ID == r.View.ID })
	var full checkRecord
	if at >= 0 && json.Unmarshal([]byte(ready[at].Report), &full) == nil {
		full.Files = ready[at].Files
		return full
	}
	r.View.State, r.View.Refusal, r.Files = "failed", &management.CheckRefusal{Code: "interrupted"}, ""
	for i := range r.View.Steps {
		if r.View.Steps[i].State == "running" {
			r.View.Steps[i].State = "failed"
		}
	}
	return r
}

// newerImage finds a newer image of the version of the language that a site
// runs.
func (m SiteManager) newerImage(s site.Site) *management.NewerImage {
	all := m.images(s.Type)
	at := slices.IndexFunc(all, func(p engine.OwnImage) bool { return p.Image == s.Active.Image })
	if at < 0 || !s.Active.FromFiles() {
		return nil
	}
	if now, err := m.image(s.Type, all[at].Release()); err == nil && now.Image != s.Active.Image {
		return &management.NewerImage{From: all[at].Version, To: now.Version}
	}
	return nil
}

// ManagementFiles is the page of a site: where files come from, which versions
// of its language there are, and its checks.
func (m SiteManager) ManagementFiles(ctx context.Context, id string) (out management.SiteFiles, err error) {
	out.PHP, out.Checks = []string{}, []management.FileCheck{}
	checks, err := m.host.checks()
	if err != nil {
		return out, err
	}
	var online site.Candidate
	err = m.deploymentRead(ctx, id, func(db *inventory.Store, s site.Site) error {
		versions, images := &out.PHP, m.images(s.Type)
		switch s.Type {
		case "node":
			versions, out.NodeVersion = &out.Node, m.release(s)
		case "python":
			versions, out.PythonVersion = &out.Python, m.release(s)
			groups, e := db.PackageGroups(s.ID)
			if e != nil {
				return e
			}
			out.Groups = groups
		case "go":
			images = nil // It has one, and nobody chooses it.
			online = s.Active
		case "static":
			images = nil // Nothing runs there.
		default:
			out.Version = m.release(s)
		}
		out.Start = s.Active.Tree.StartLine()
		for _, p := range images {
			if !slices.Contains(*versions, p.Release()) {
				*versions = append(*versions, p.Release())
			}
		}
		if e := takesFiles(db, s); e != nil {
			var code agent.Refusal
			if !errors.As(e, &code) {
				return e
			}
			if out.Reason = string(code); site.FilesError(code).Upgrade() {
				out.Upgrade, e = db.NextStep()
				return e
			}
			return nil
		}
		sources, e := db.FileSources(ctx)
		if e != nil {
			return e
		}
		out.Source, out.Newer = sources[s.ID], m.newerImage(s)
		ready, e := db.PreparedFiles(ctx, s.ID)
		if e != nil {
			return e
		}
		for _, c := range checks {
			if !c.bad && !c.old() && c.rec.View.Site == s.ID {
				v, e := m.checkView(ctx, db, c, ready, sources)
				if e != nil {
					return e
				}
				out.Checks = append(out.Checks, v)
			}
		}
		return nil
	})
	if err == nil && online.FromFiles() && m.hasFiles(online.Tree) {
		// Reading them takes a moment, and needs nothing of the inventory.
		all, _, e := m.programsOf(ctx, online)
		if e != nil {
			return out, e
		}
		out.Programs = usable(all)
	}
	return out, err
}

// preparedFor gives a deployment exactly the files that its review showed. A
// changed source, another PHP image or folders that the files do not have need
// a new check.
//
// Call it under the writer lock of the server and record the version before that
// lock ends. The row of the check goes away after two newer ones, and until the
// version names the files, only this lock keeps those out.
func (m SiteManager) preparedFor(ctx context.Context, db *inventory.Store, s site.Site, id string, image engine.OwnImage, writable []site.Folder) (p inventory.Prepared, err error) {
	ready, err := db.PreparedFiles(ctx, s.ID)
	if err != nil {
		return p, err
	}
	at := slices.IndexFunc(ready, func(p inventory.Prepared) bool { return p.ID == id })
	if at < 0 {
		return p, agent.Refusal("prepared_changed")
	}
	p = ready[at]
	source, err := db.FileSource(s.ID)
	if err != nil {
		return p, err
	}
	var r checkRecord
	if err = json.Unmarshal([]byte(p.Report), &r); err != nil {
		return p, err
	}
	if made, _ := time.Parse(time.DateTime, p.Created); time.Since(made) >= waitingTime || p.Image != image.Image || r.changed(source, s.Active, m.imageNames()) != "" {
		return p, agent.Refusal("prepared_changed")
	}
	list, err := tree.Read(m.host.treeRoot(), p.Files)
	if err != nil {
		return p, errors.Join(agent.Refusal("prepared_changed"), err)
	}
	for _, f := range writable {
		if !list.HasFolder(f.Path) {
			return p, agent.Refusal("prepared_changed")
		}
	}
	return p, nil
}

// cleanFiles removes what nobody used: uploads and checks after 24 hours, more
// than two finished checks of a site and two of its CI, and everything that a
// stopped process left. What another process works on stays.
func (m SiteManager) cleanFiles(ctx context.Context) error {
	l := m.host
	done, err := l.openIncoming(ctx)
	if err != nil {
		return busyRefusal(err)
	}
	defer done()
	_, err = l.sending() // This removes those of CI.
	uploads, e := l.uploads()
	if e != nil {
		return errors.Join(err, e)
	}
	for _, u := range uploads {
		if u.Begun.IsZero() {
			err = errors.Join(err, os.RemoveAll(u.dir))
		}
	}
	checks, e := l.checks()
	if e != nil {
		return errors.Join(err, e)
	}
	ready, _, e := m.preparedRows(ctx)
	if e != nil {
		return errors.Join(err, e)
	}
	rows := map[string]bool{}
	for _, p := range ready {
		rows[p.ID] = true
	}
	kept := map[string]int{}
	var gone []checkFile
	var drop []string
	for _, c := range checks {
		if c.live {
			delete(rows, c.rec.View.ID) // It can be the last moment of its check.
			continue
		}
		if !c.bad && c.rec.View.State == "running" {
			c.rec = endedCheck(c.rec, ready)
			raw, _ := json.Marshal(c.rec)
			err = errors.Join(err, os.RemoveAll(filepath.Join(c.dir, "project")), os.RemoveAll(filepath.Join(c.dir, "archive")),
				publishWith(filepath.Join(c.dir, recordFile), func(tmp string) error { return os.WriteFile(tmp, raw, 0600) }, os.Rename))
		}
		v := c.rec.View
		kind := v.Site + map[bool]string{true: "/ready", false: "/other"}[v.State == "ready"] + map[bool]string{true: "/ci"}[c.rec.ci()]
		if !c.old() {
			kept[kind]++
		}
		if c.old() || kept[kind] > inventory.PreparedPerSite || v.State == "ready" && v.Site != "" && !rows[v.ID] {
			gone = append(gone, c)
			continue
		}
		delete(rows, v.ID)
	}
	// What is left has no record of a check beside it any more.
	for id := range rows {
		drop = append(drop, id)
	}
	if len(drop) > 0 {
		short, cancel := context.WithTimeout(ctx, 2*time.Second)
		e = m.inventoryContext(short, true, func(db *inventory.Store, _ inventory.Server) error { return db.DropPrepared(drop...) })
		cancel()
		if e != nil {
			// Somebody changes the server. The next clean-up removes them.
			return errors.Join(err, ctx.Err())
		}
	}
	if e = m.cleanTrees(ctx, gone); e != nil {
		return errors.Join(err, e)
	}
	for _, c := range gone {
		err = errors.Join(err, os.RemoveAll(c.dir))
	}
	return err
}

func (m SiteManager) preparedRows(ctx context.Context) (ready []inventory.Prepared, named []string, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (e error) {
		if ok, e := db.FilesReady(); e != nil || !ok {
			return e
		}
		if ready, e = db.PreparedFiles(ctx, ""); e == nil {
			named, e = db.NamedTrees(ctx)
		}
		return
	})
	return
}

// namedTrees are the files that a version or a check still needs. The caller
// holds the lock of the files, so no check can use some again meanwhile.
func (m SiteManager) namedTrees(ctx context.Context, gone []checkFile) ([]string, error) {
	_, named, err := m.preparedRows(ctx)
	if err != nil {
		return nil, err
	}
	checks, err := m.host.checks()
	for _, c := range checks {
		if c.rec.Files != "" && !slices.ContainsFunc(gone, func(g checkFile) bool { return g.dir == c.dir }) {
			named = append(named, c.rec.Files)
		}
	}
	return named, err
}

// cleanTrees removes the files of these checks unless something else names
// them, and what a stopped process left without a name. A draft that somebody
// works on stays: the package tree knows it.
func (m SiteManager) cleanTrees(ctx context.Context, gone []checkFile) error {
	l := m.host
	root := l.treeRoot()
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	// A check that publishes its files holds this lock, for a few seconds.
	short, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	done, err := l.lockTrees(short)
	if err != nil {
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return nil
		}
		return err
	}
	defer done()
	named, err := m.namedTrees(ctx, gone)
	if err != nil {
		return err
	}
	trees, _, err := tree.Trees(root)
	if err != nil {
		return err
	}
	trees = slices.DeleteFunc(trees, func(name string) bool { return slices.Contains(named, name) })
	if len(trees) == 0 {
		return tree.Sweep(root)
	}
	// Of a site that is gone, somebody's container can still have the files.
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	var n needed
	if n.used, err = d.UsedFolders(ctx); err != nil {
		return err
	}
	for _, name := range trees {
		if n.has(filepath.Join(root, name)) {
			continue
		}
		used := slices.ContainsFunc(gone, func(c checkFile) bool { return c.rec.Files == name })
		if !used {
			st, e := os.Lstat(filepath.Join(root, name))
			used = e == nil && time.Since(st.ModTime()) >= waitingTime
		}
		if used {
			// A backup or a restore can hold it. Then the next clean-up does it.
			_, e := tree.TakeAway(root, name) // cleanVersions removes it.
			err = errors.Join(err, e)
		}
	}
	return errors.Join(err, tree.Sweep(root))
}

// serveFiles cleans up every hour and after each deployment, and stops all checks with the agent.
func (m SiteManager) serveFiles(ctx context.Context, tick <-chan time.Time) {
	w := m.work()
	base := func(ctx context.Context) { w.mu.Lock(); defer w.mu.Unlock(); w.base = ctx }
	base(ctx)
	defer base(nil)
	for {
		_ = m.cleanFiles(ctx)
		_ = m.cleanVersions(ctx)
		m.watchSpace(ctx)
		select {
		case <-w.clean:
		case <-ctx.Done():
			w.pending.Wait()
			return
		case <-tick:
		}
	}
}

// PrepareFiles is the one way in for files: a stream of this size and SHA-256
// for this site. A ZIP from a terminal uses it, and v0.4.6 calls it for files
// that CI sends.
//
// It reads body to its end or to the first error, and never more than Size
// bytes and one. It does not hold the lock of the server while it reads, so
// other sites can be changed meanwhile. It changes nothing that is online: the
// caller deploys the result as a version of its own. Cancelling ctx stops it
// and removes what it wrote. The same files with the same PHP image are not
// prepared twice.
func (m SiteManager) PrepareFiles(ctx context.Context, domain string, from FileSource, body io.Reader) (PreparedFiles, error) {
	check, err := m.PrepareArchive(ctx, domain, from, body, management.CheckInput{}, "", nil)
	if err != nil {
		return PreparedFiles{}, err
	}
	c, err := readCheck(filepath.Join(m.host.incoming(), checkPrefix+check.ID))
	return PreparedFiles{check.ID, c.rec.Files}, err
}

// PrepareArchive does the same, with the choices and the report of a check.
func (m SiteManager) PrepareArchive(ctx context.Context, domain string, from FileSource, body io.Reader, in management.CheckInput, name string, report func(management.FileCheck)) (out management.FileCheck, err error) {
	if _, err = site.Domain(domain); err != nil {
		return out, err
	}
	if err = from.validate(); err != nil {
		return out, err
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	o, err := m.order(ctx, withDomain(domain), in)
	if err != nil {
		return out, err
	}
	if err = o.choose(in.Writable); err != nil {
		return out, err
	}
	o.rec.View.Source, o.rec.View.File = "files", name
	o.rec.Origin, o.rec.Revision, o.rec.Size, o.rec.SHA256 = from.Origin, from.Revision, from.Size, from.SHA256
	o.body, o.report = body, report
	if from.Origin == "ci" {
		o.rec.View.Reported = from.Revision
	}
	r, err := m.openCheck(ctx, o)
	if err != nil {
		return out, checkRefusal(err)
	}
	err = r.run(ctx)
	return r.rec.View, err
}
