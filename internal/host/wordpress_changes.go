// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// Changes of a WordPress whose files come from Keelstead. A check gets every
// package and compares it with its checksums, as for a new site. Then there are
// two ways to use what it made:
//
//   - A new version, for WordPress itself, for another mode, and for everything
//     while the site is managed. It has all files, and goes online like any other.
//   - The folders of the site, for plugins and themes in the mode standard. The
//     tree of the check then has only the new parts, see wordpress_live.go.
//
// Nothing here runs any code of the site.

const (
	// wordpressMoved says that the site is not what the changes were chosen for.
	wordpressMoved = agent.Refusal("wordpress_moved")
	// wordpressPresent is for a plugin that is there already.
	wordpressPresent = agent.Refusal("wordpress_present")
	wordpressNoPart  = agent.Refusal("wordpress_no_part")

	// partsRecord makes a tree of parts one of its own, also without any file.
	partsRecord = "keelstead.json"
	// maxListed is how many entries a folder with plugins or themes can have.
	maxListed = 5000
)

// partFolder is where the parts of a kind are.
func partFolder(kind string) string {
	return map[string]string{wordpress.Plugin: wordpress.PluginFolder, wordpress.Theme: wordpress.ThemeFolder}[kind]
}

func partPath(kind, id string) string { return path.Join(partFolder(kind), id) }

// openFiles reads files that a site can write. It waits for no pipe and reads
// only a sensible number of names.
type openFiles struct{ root *os.Root }

func (o openFiles) Open(name string) (fs.File, error) {
	return o.root.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK, 0)
}

func (o openFiles) ReadDir(name string) ([]fs.DirEntry, error) {
	f, err := o.root.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	list, err := f.ReadDir(maxListed + 1)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(list) > maxListed {
		return nil, fmt.Errorf("%s has more than %d entries", name, maxListed)
	}
	slices.SortFunc(list, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return list, nil
}

// siteView shows the files of a version with the kept folders of its site in
// their places, as WordPress sees them.
type siteView struct {
	app  openFiles
	kept map[string]openFiles
}

func (v siteView) at(name string) (openFiles, string) {
	for folder, files := range v.kept {
		if name == folder {
			return files, "."
		} else if rest, below := strings.CutPrefix(name, folder+"/"); below {
			return files, rest
		}
	}
	return v.app, name
}

func (v siteView) Open(name string) (fs.File, error) {
	files, name := v.at(name)
	return files.Open(name)
}

func (v siteView) ReadDir(name string) ([]fs.DirEntry, error) {
	files, name := v.at(name)
	return files.ReadDir(name)
}

// siteView opens it for the version that is online. The caller runs done.
func (m SiteManager) siteView(s site.Site) (v siteView, done func(), err error) {
	var open []*os.Root
	done = func() {
		for _, r := range open {
			r.Close()
		}
	}
	add := func(dir string) (openFiles, error) {
		r, err := os.OpenRoot(dir)
		if err == nil {
			open = append(open, r)
		}
		return openFiles{r}, err
	}
	app, err := tree.Dir(m.host.treeRoot(), s.Active.Tree.Files)
	if err == nil {
		v.app, err = add(app)
	}
	folders, e := s.Active.WritableFolders()
	if err = errors.Join(err, e); err != nil {
		done()
		return v, func() {}, err
	}
	v.kept = map[string]openFiles{}
	for _, f := range folders {
		if !f.Kept || !slices.Contains(partFolders, f.Path) {
			continue
		}
		if v.kept[f.Path], err = add(m.keptPath(s, f)); err != nil {
			done()
			return v, func() {}, err
		}
	}
	return v, done, nil
}

// partFolders belong to the site in the mode standard, and to a version in
// managed.
var partFolders = []string{wordpress.PluginFolder, wordpress.ThemeFolder, wordpress.LanguageFolder}

// presentWordPress is what the site has now, with the plugins and themes of its
// folders also in the mode standard.
func (m SiteManager) presentWordPress(s site.Site) (c wordpress.Contents, err error) {
	if c, err = wordpress.ReadContents(s.Active.Tree.WordPress); err != nil || c.Mode != wordpress.Standard {
		return c, err
	}
	v, done, err := m.siteView(s)
	if err != nil {
		return c, err
	}
	defer done()
	c.Parts, err = wordpress.Parts(v)
	return c, err
}

func part(c wordpress.Contents, kind, id string) (wordpress.Part, bool) {
	at := slices.IndexFunc(c.Parts, func(p wordpress.Part) bool { return p.Kind == kind && p.ID == id })
	if at < 0 {
		return wordpress.Part{}, false
	}
	return c.Parts[at], true
}

// useWordPress is an order for changes of a site that exists.
func (m SiteManager) useWordPress(o checkOrder, in management.CheckInput) (checkOrder, error) {
	mode := o.site.WordPress.Mode
	if mode != wordpress.Standard && mode != wordpress.Managed || in.Mode == mode {
		return o, agent.Refusal("invalid")
	}
	if !m.hasFiles(o.site.Active.Tree) || o.site.Active.Tree.Files == "" {
		return o, folderRefusal(site.FilesMissing)
	}
	core := slices.ContainsFunc(in.Changes, func(c management.WordPressChange) bool { return c.Kind == wordpress.Core })
	r := &o.rec
	r.Origin, r.Fetched, r.Base, r.Mode = "zip", true, o.site.Active.Tree.Files, cmp.Or(in.Mode, mode)
	r.View.WordPress = &management.WordPressReview{Changes: append([]management.WordPressChange{}, in.Changes...), Mode: in.Mode, Direct: mode == wordpress.Standard && in.Mode == "" && !core}
	r.Uploads = map[string]string{}
	for _, c := range in.Changes {
		if c.Upload == "" {
			continue
		}
		u, err := m.host.readUpload(c.Upload)
		if err != nil {
			return o, err
		}
		if u.SHA256 == "" {
			return o, agent.Refusal("not_ready")
		}
		r.Uploads[u.ID] = filepath.Join(u.dir, sentFile)
	}
	return o, nil
}

// changeWordPress makes the files for these changes.
func (r *checkRun) changeWordPress(ctx context.Context) error {
	now, err := r.m.presentWordPress(r.site)
	if err != nil {
		return err
	}
	list, err := r.plannedParts(now)
	if err != nil {
		return err
	}
	limit, cancel := context.WithTimeout(ctx, getTime)
	defer cancel()
	if err = r.fetchParts(limit, now, list); err != nil {
		return timed(limit, ctx, wordpressRefusal(err), getTime)
	}
	if err = r.step("unpack"); err != nil {
		return err
	}
	draft, err := tree.Begin(r.m.host.treeRoot())
	if err != nil {
		return err
	}
	defer func() { _ = draft.Discard() }()
	work, cancel := context.WithTimeout(ctx, unpackTime)
	defer cancel()
	if err = r.buildWordPress(work, draft, now, list); err != nil {
		return timed(work, ctx, wordpressRefusal(err), unpackTime)
	}
	if err = r.foundChanges(draft); err != nil {
		return err
	}
	r.skip("packages")
	return r.publish(ctx, draft)
}

// plannedPart is a change with the package for it.
type plannedPart struct {
	*management.WordPressChange
	placed
}

// plannedParts compares the changes with what is there.
func (r *checkRun) plannedParts(now wordpress.Contents) (list []plannedPart, err error) {
	changes := r.rec.View.WordPress.Changes
	for i := range changes {
		c := &changes[i]
		if c.Kind == wordpress.Core {
			c.Title, c.From = "WordPress", now.Version
		} else if c.Upload == "" {
			have, there := part(now, c.Kind, c.ID)
			switch {
			case there && c.Action == management.AddPart:
				return nil, &management.CheckRefusal{Code: string(wordpressPresent), Entry: c.ID}
			case !there && c.Action != management.AddPart:
				return nil, &management.CheckRefusal{Code: string(wordpressMoved), Entry: c.ID}
			}
			c.Title, c.From = have.Title, have.Version
		}
		list = append(list, plannedPart{WordPressChange: c, placed: placed{Package: wordpress.Package{Kind: c.Kind, Name: c.ID}, at: partPath(c.Kind, c.ID)}})
	}
	return list, nil
}

// fetchParts brings the newest version of each to the disk.
func (r *checkRun) fetchParts(ctx context.Context, now wordpress.Contents, list []plannedPart) error {
	c, core := r.m.wordpress(), now.Version
	if err := os.Mkdir(r.project(), 0700); err != nil {
		return err
	}
	for i := range list {
		if p := &list[i]; p.WordPressChange.Kind == wordpress.Core {
			offers, err := c.Offers(ctx)
			if err != nil {
				return err
			}
			if core, p.at = r.offered(offers, now.Version), ""; core == "" {
				return agent.Refusal("wordpress_php")
			}
			p.placed.Version = core
			if err = r.fetch(ctx, c, &p.placed, i); err != nil {
				return err
			}
			p.WordPressChange.Version = core
		}
	}
	if core != now.Version {
		if err := r.fetchTranslations(ctx, c, core, len(list)); err != nil {
			return err
		}
	}
	for i := range list {
		p := &list[i]
		if p.WordPressChange.Kind == wordpress.Core || !p.Brings() {
			continue
		}
		if p.Upload != "" {
			file := r.rec.Uploads[p.Upload]
			i, err := os.Stat(file)
			if err != nil {
				return errors.Join(agent.Refusal("not_ready"), err)
			}
			p.file, p.size = file, i.Size()
			continue
		}
		info, err := c.Newest(ctx, p.WordPressChange.Kind, p.ID)
		if err == nil && p.Action == management.UpdatePart {
			have, _ := part(now, p.WordPressChange.Kind, p.ID)
			var same bool
			if same, err = r.fromDirectory(ctx, c, have, info); err == nil && (!same || older(info.Version, have.Version)) {
				return &management.CheckRefusal{Code: "wordpress_own", Entry: cmp.Or(p.Title, p.ID)}
			}
		}
		if err != nil {
			return aboutPart(err, p.ID)
		}
		if older(core, info.Needs) || older(r.image.PHP, info.PHP) {
			refused := &management.CheckRefusal{Code: "wordpress_php", Entry: cmp.Or(p.Title, info.Title), PHP: r.image.PHP, Needs: info.PHP}
			if !older(r.image.PHP, info.PHP) {
				refused.Code, refused.Version, refused.Needs = "wordpress_older", core, info.Needs
			}
			return refused
		}
		p.Title, p.placed.Version = cmp.Or(p.Title, info.Title), info.Version
		if err = r.fetch(ctx, c, &p.placed, i); err != nil {
			return aboutPart(err, p.ID)
		}
		p.WordPressChange.Version = info.Version
	}
	return nil
}

// fetchTranslations brings those of the new WordPress for the languages that the
// version has. In the mode standard WordPress does it by itself.
func (r *checkRun) fetchTranslations(ctx context.Context, c wordpress.Client, core string, number int) error {
	if r.site.WordPress.Mode != wordpress.Managed {
		return nil
	}
	base, err := tree.Read(r.m.host.treeRoot(), r.rec.Base)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, e := range base.Entries {
		if name, ok := strings.CutSuffix(e.Path, ".mo"); ok && path.Dir(name) == wordpress.LanguageFolder && wordpress.ValidLanguage(path.Base(name)) {
			have[path.Base(name)] = true
		}
	}
	if len(have) == 0 {
		return nil
	}
	all, err := c.Languages(ctx, core)
	if err != nil {
		return err
	}
	for _, t := range all {
		if !have[t.Package.Name] {
			continue
		}
		p := placed{Package: t.Package, at: wordpress.LanguageFolder}
		if err = r.fetch(ctx, c, &p, number+len(r.languages)); err != nil {
			return err
		}
		r.languages = append(r.languages, p)
	}
	return nil
}

// offered finds the version of WordPress for this check: the newest one that runs
// here, or for a security release the newest one of the same line.
func (r *checkRun) offered(offers []wordpress.Offer, now string) (version string) {
	for _, o := range offers {
		if !older(r.image.PHP, o.PHP) && !older(o.Version, now) && !older(o.Version, version) && (!r.rec.Security || wordpress.Line(o.Version) == wordpress.Line(now)) {
			version = o.Version
		}
	}
	return version
}

// fromDirectory opens the files of the site for the question below.
func (r *checkRun) fromDirectory(ctx context.Context, c wordpress.Client, have wordpress.Part, info wordpress.Info) (bool, error) {
	v, done, err := r.m.siteView(r.site)
	if err != nil {
		return false, err
	}
	defer done()
	sums, known, err := sumsOf(ctx, c, have)
	if err != nil {
		return false, err
	}
	return inDirectory(v, have, info, sums, known), nil
}

// sumsOf are the checksums for the installed version of a plugin.
func sumsOf(ctx context.Context, c wordpress.Client, have wordpress.Part) (wordpress.Sums, bool, error) {
	if have.Kind != wordpress.Plugin || !wordpress.ValidSlug(have.ID) || have.Version == "" {
		return nil, false, nil
	}
	sums, known, err := c.Sums(ctx, wordpress.Package{Kind: have.Kind, Name: have.ID, Version: have.Version})
	if err == wordpress.NotFound {
		err = nil
	}
	return sums, known, err
}

// inDirectory says whether a plugin or theme is the one that wordpress.org has under
// this name. Somebody's own one can have the same folder, and an update must not
// replace it with that of a stranger. The directory knows every version of its
// plugins. A theme has only its title.
func inDirectory(files fs.FS, have wordpress.Part, info wordpress.Info, sums wordpress.Sums, known bool) bool {
	main, updates, err := wordpress.Main(files, have)
	if err != nil || updates != "" && !strings.Contains(updates, "wordpress.org/") && !strings.Contains(updates, "w.org/") {
		return false
	}
	alike := strings.HasPrefix(strings.ToLower(info.Title), strings.ToLower(have.Title))
	if have.Kind == wordpress.Theme {
		return alike
	}
	sum, there := sums[main]
	if !known || !there {
		return false
	}
	return alike || sameFile(files, path.Join(partPath(have.Kind, have.ID), main), sum)
}

// sameFile compares a file of the site with its checksums.
func sameFile(files fs.FS, name string, sum wordpress.Sum) bool {
	f, err := files.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil || !i.Mode().IsRegular() || i.Size() > 64<<20 {
		return false
	}
	old, long := md5.New(), sha256.New()
	if _, err = io.Copy(io.MultiWriter(old, long), io.LimitReader(f, i.Size()+1)); err != nil {
		return false
	}
	if len(sum.SHA256) > 0 {
		return slices.Contains(sum.SHA256, hex.EncodeToString(long.Sum(nil)))
	}
	return slices.Contains(sum.MD5, hex.EncodeToString(old.Sum(nil)))
}

// aboutPart adds which one of several was refused.
func aboutPart(err error, id string) error {
	var code wordpress.Error
	if errors.As(err, &code) && code != wordpress.Unreachable {
		return &management.CheckRefusal{Code: string(code), Entry: id, Text: code.Error()}
	}
	return err
}

// buildWordPress writes the files of the next version, or of the new parts.
func (r *checkRun) buildWordPress(ctx context.Context, draft *tree.Draft, now wordpress.Contents, list []plannedPart) error {
	review := r.rec.View.WordPress
	for i := range list {
		p := &list[i]
		if !p.Brings() || p.WordPressChange.Kind == wordpress.Core {
			continue
		}
		if err := r.placePart(ctx, draft, now, p); err != nil {
			return err
		}
	}
	if !review.Direct {
		return r.copyVersion(ctx, draft, now, list)
	}
	for _, name := range []string{wordpress.PluginFolder, wordpress.ThemeFolder} {
		if err := draft.Folder(name); err != nil {
			return err
		}
	}
	text, err := json.Marshal(review)
	if err != nil {
		return err
	}
	return draft.File(partsRecord, false, int64(len(text)), strings.NewReader(string(text)))
}

// copyVersion takes over what stays from the version that is online, or for the
// change to managed from the folders of the site.
func (r *checkRun) copyVersion(ctx context.Context, draft *tree.Draft, now wordpress.Contents, list []plannedPart) error {
	root := r.m.host.treeRoot()
	done, err := tree.Hold(ctx, root, r.rec.Base)
	if err != nil {
		return errors.Join(folderRefusal(site.FilesMissing), err)
	}
	defer done()
	base, err := tree.Verify(ctx, root, r.rec.Base)
	if err != nil {
		return errors.Join(folderRefusal(site.FilesMissing), err)
	}
	if err = roomFor(ctx, filepath.Dir(r.dir), base.Bytes+int64(len(base.Entries))*fileCost); err != nil {
		return err
	}
	if err = r.room(ctx, base.Bytes); err != nil {
		return err
	}
	collect := now.Mode == wordpress.Standard && r.rec.Mode == wordpress.Managed
	core, gone := false, []string{}
	for i := range list {
		switch p := &list[i]; {
		case p.WordPressChange.Kind == wordpress.Core:
			core = true
			p.skip = append(slices.Clone(partFolders), wordpress.ConfigPath)
			for _, one := range append([]placed{p.placed}, r.languages...) {
				if err = r.place(ctx, draft, one); err != nil {
					return err
				}
			}
		case p.Brings() || p.Action == management.RemovePart:
			gone = append(gone, partPath(p.WordPressChange.Kind, p.ID))
		}
	}
	if collect {
		gone = append(gone, partFolders...)
	}
	if err = addOwnFiles(draft); err != nil {
		return err
	}
	own := append(slices.Clone(partFolders), wordpressEmpty...)
	there := map[string]bool{}
	for _, e := range draft.List().Entries {
		there[e.Path] = true
	}
	err = copyEntries(ctx, root, r.rec.Base, base, func(name string) bool {
		return there[name] || inFolders(name, gone) || core && !inFolders(name, own)
	}, draft)
	if err != nil || !collect {
		return err
	}
	r.rec.Kept, err = r.m.collectParts(ctx, r.site, draft)
	return err
}

// inFolders reports one of these names or something below it.
func inFolders(name string, folders []string) bool {
	return slices.ContainsFunc(folders, func(f string) bool { return name == f || strings.HasPrefix(name, f+"/") })
}

// collectParts reads the plugins, themes and translations of the site, and with a
// draft copies them. It returns a digest of all of it. The site can write there at
// any time, so whoever uses the copy later compares that digest.
func (m SiteManager) collectParts(ctx context.Context, s site.Site, draft *tree.Draft) (string, error) {
	all := sha256.New()
	for _, name := range partFolders {
		dir, err := m.host.siteHandle(s, keptFolders, site.Folder{Path: name}.Name())
		if err != nil {
			return "", err
		}
		if draft != nil {
			err = draft.Folder(name)
		}
		if err == nil {
			err = walkTree(ctx, dir, name, func(e tree.Entry, f *os.File) error {
				if e.Kind == tree.Link {
					return &management.CheckRefusal{Code: "wordpress_link", Entry: archive.Shown(e.Path), Text: "a plugin or theme has a link, which a version cannot have"}
				}
				fmt.Fprintf(all, "%q %q %d ", e.Path, e.Kind, e.Bytes)
				if e.Kind == tree.Folder {
					if draft == nil {
						return nil
					}
					return draft.Folder(e.Path)
				}
				sum := sha256.New()
				if draft == nil {
					if n, err := io.Copy(sum, io.LimitReader(f, e.Bytes+1)); err != nil || n != e.Bytes {
						return errors.Join(filesChanging, err)
					}
				} else if err := draft.File(e.Path, false, e.Bytes, io.TeeReader(f, sum)); err != nil {
					return err
				}
				fmt.Fprintf(all, "%x\n", sum.Sum(nil))
				return nil
			})
		}
		dir.Close()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				err = errors.Join(filesChanging, err)
			}
			return "", err
		}
	}
	return hex.EncodeToString(all.Sum(nil)), nil
}

const filesChanging = agent.Refusal("files_changing")

// placePart unpacks one plugin or theme and looks whether it is one.
func (r *checkRun) placePart(ctx context.Context, draft *tree.Draft, now wordpress.Contents, p *plannedPart) error {
	if p.Upload != "" {
		p.at = "" // Its folder is known when the ZIP has been read.
	}
	folder, err := r.placeIn(ctx, draft, p.placed, p.Upload != "")
	if err != nil {
		return err
	}
	c := p.WordPressChange
	if p.Upload != "" {
		c.ID = folder
		have, _ := part(now, c.Kind, c.ID)
		c.From = have.Version
	}
	root, err := draft.Open()
	if err != nil {
		return err
	}
	defer root.Close()
	parts, err := wordpress.Parts(root.FS())
	if err != nil {
		return err
	}
	found, ok := part(wordpress.Contents{Parts: parts}, c.Kind, c.ID)
	if !ok {
		return &management.CheckRefusal{Code: string(wordpressNoPart), Entry: archive.Shown(cmp.Or(c.ID, folder)), Text: "this ZIP has no plugin or theme"}
	}
	c.Title, c.Version = found.Title, cmp.Or(found.Version, c.Version)
	return nil
}

// foundChanges describes the files for the review and the version.
func (r *checkRun) foundChanges(draft *tree.Draft) error {
	v, list := &r.rec.View, draft.List()
	v.Bytes, v.Files, v.Packages = list.Bytes, 0, &management.Packages{State: "none"}
	for _, e := range list.Entries {
		if e.Kind == "" {
			v.Files++
		}
	}
	v.File = changesName(*v.WordPress)
	if v.WordPress.Direct {
		r.rec.WordPress = "parts" // Never a version, see wordpressIn.
		return r.save()
	}
	root, err := draft.Open()
	if err != nil {
		return err
	}
	defer root.Close()
	c, ok, err := wordpress.Look(root.FS())
	if err != nil {
		return err
	}
	if !ok {
		return wordpress.WrongFile
	}
	r.rec.WordPress = c.In(wordpress.Managed).Encode()
	return r.save()
}

// changesName is what the history shows for these changes.
func changesName(w management.WordPressReview) string {
	if w.Mode != "" {
		return map[string]string{wordpress.Managed: "Change to Managed", wordpress.Standard: "Change to Standard"}[w.Mode]
	}
	var names []string
	for _, c := range w.Changes {
		name := strings.TrimSpace(c.Title + " " + cmp.Or(c.Version, c.From))
		if c.Action == management.RemovePart {
			name = "without " + c.Title
		}
		names = append(names, name)
	}
	name, more := names[0], names[1:]
	for i, n := range more {
		if len(name)+len(n) > 150 {
			return fmt.Sprintf("%s and %d more", name, len(more)-i)
		}
		name += ", " + n
	}
	return name
}
