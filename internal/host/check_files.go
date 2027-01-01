// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wheel"
)

// fileCost is about what an entry needs on the disk beside its bytes.
const fileCost = 4 << 10

// maxStarts is how many folders with an index.php an answer names.
const maxStarts = 200

// maxFolders is how many folders of the project an answer names.
const maxFolders = 500

// noticeItems is how many names a notice shows. Total has their number.
const noticeItems = 100

func (r *checkRun) unpack(ctx context.Context) error {
	if err := r.step("unpack"); err != nil {
		return err
	}
	src, err := os.Open(r.spool())
	if err != nil {
		return err
	}
	defer src.Close()
	open := r.m.tools.archives
	if open == nil {
		open = archive.Connect
	}
	conn, err := open(ctx)
	if err != nil {
		return err
	}
	var draft *tree.Draft
	defer func() {
		if draft != nil {
			_ = draft.Discard()
		}
	}()
	packages := false
	o := archive.Options{Format: archive.ZIP, Size: r.rec.Size, Folder: r.rec.From.Folder, Read: []string{".env.example", "package.json", "composer.json"}, Environments: r.python()}
	if r.rec.Origin == "github" {
		o.Format, o.Commit = archive.TarGz, r.rec.Revision
	}
	o.Writable, o.Modules = r.folders(), r.node()
	o.Begin = func(p archive.Plan) (archive.Sink, error) {
		sent := slices.ContainsFunc(p.Files, func(f archive.Item) bool { return strings.HasPrefix(f.Name, "vendor/") })
		if r.python() {
			if packages, err = r.wantsPackages(p); err != nil {
				return nil, err
			}
		}
		if r.site.Type != "php" {
			sent = true // Composer is not for them, whatever else the build has.
		} else if r.rec.Origin == "ci" && p.Has("composer.json") && !(p.Has("vendor/autoload.php") && p.Has("vendor/composer/installed.php")) {
			return nil, errors.Join(agent.Refusal("vendor_missing"), errors.New("files from CI need the complete vendor folder"))
		}
		composer := p.Has("composer.json") && !sent
		packages = packages || composer
		if composer && !p.Has("composer.lock") {
			return nil, errors.Join(agent.Refusal("lock_missing"), errors.New("composer.lock is missing; add it to the project, or send the vendor folder"))
		}
		need, copies := p.Bytes+int64(p.Entries())*fileCost, int64(1)
		if packages {
			copies = 2
		}
		if err := roomFor(ctx, filepath.Dir(r.dir), need*copies); err != nil {
			return nil, err
		}
		if err := r.room(ctx, p.Bytes); err != nil {
			return nil, err
		}
		if draft, err = tree.Begin(r.m.host.treeRoot()); err != nil {
			return nil, err
		}
		if r.golang() {
			return runnable{draft}, nil
		}
		if !packages {
			return draft, nil
		}
		return newProject(draft, r.project())
	}
	limit, cancel := context.WithTimeout(ctx, unpackTime)
	defer cancel()
	res, err := archive.Unpack(limit, conn, src, o)
	if err != nil {
		return timed(limit, ctx, err, unpackTime)
	}
	if r.site.Type != "php" {
		r.foundBuild(res)
		if r.python() {
			if err = r.bringPackages(ctx, res, draft, packages); err != nil {
				return err
			}
		}
		return r.publish(ctx, draft)
	}
	preset := r.found(res)
	if d := r.rec.View.Detected; r.writable == nil {
		// The form gets these folders filled in, so they have to be there.
		for _, w := range d.Writable {
			if !res.HasFolder(w.Path) && !res.Has(w.Path) {
				if err = draft.Folder(w.Path); err != nil {
					return err
				}
			}
		}
	}
	// They are part of the files, so what somebody reviews is what goes online.
	if err = preset.AddLinks(func(name string) bool { return res.HasFolder(name) || res.Has(name) }, draft.Link); err != nil {
		return err
	}
	if packages {
		if err = r.install(ctx, draft); err != nil {
			return err
		}
	} else {
		r.skip("packages")
	}
	return r.publish(ctx, draft)
}

func (r *checkRun) publish(ctx context.Context, draft *tree.Draft) error {
	if err := r.lookWordPress(draft); err != nil {
		return err
	}
	if look := r.look(); look != nil {
		root, err := draft.Open()
		if err != nil {
			return err
		}
		defer root.Close()
		list := draft.List()
		if err = look(ctx, root.FS(), list); err != nil {
			return err
		}
		if d := r.rec.View.Detected; r.python() && r.writable == nil {
			// The form gets these folders filled in, so they have to be there.
			for _, w := range d.Writable {
				if !list.HasFolder(w.Path) {
					if err = draft.Folder(w.Path); err != nil {
						return err
					}
				}
			}
		}
	}
	return r.keep(ctx, func(ctx context.Context) (string, error) {
		name, err := draft.Publish(ctx)
		if err != nil {
			return "", err
		}
		list, err := tree.Read(r.m.host.treeRoot(), name)
		r.compare(list)
		return name, err
	})
}

// reuse makes a new version of the files that are online. They stay as they are
// unless Keelstead installed their packages, because these are for one version of
// PHP or Python, or the site now needs a folder that they do not have. Packages
// that still fit are never installed again: a list without exact versions could
// bring others although only the start command changed.
func (r *checkRun) reuse(ctx context.Context) error {
	root := r.m.host.treeRoot()
	limit, cancel := context.WithTimeout(ctx, unpackTime)
	defer cancel()
	done, err := tree.Hold(limit, root, r.rec.Again)
	if err != nil {
		return timed(limit, ctx, errors.Join(folderRefusal(site.FilesMissing), err), unpackTime)
	}
	defer done()
	list, err := tree.Verify(limit, root, r.rec.Again)
	if err != nil {
		return timed(limit, ctx, errors.Join(folderRefusal(site.FilesMissing), err), unpackTime)
	}
	v := &r.rec.View
	var names []string
	for _, e := range list.Entries {
		if e.Kind == "" {
			names = append(names, e.Path)
		}
	}
	v.Files, v.Bytes, v.Packages = len(names), list.Bytes, &management.Packages{State: "none"}
	keep := !list.Installed || r.python() && r.rec.Image == r.site.Active.Image && slices.Equal(r.rec.Groups, r.groups)
	if keep {
		if list.Installed {
			v.Packages.State, v.Packages.Count = "installed", len(pythonPackages(list))
			v.Packages.List, _ = wheel.List(func(name string) bool { return slices.Contains(names, name) })
		} else if r.python() && list.HasFolder(site.PackagesFolder) {
			v.Packages.State, v.Packages.Count = "sent", len(pythonPackages(list))
		} else if slices.ContainsFunc(names, inVendor) {
			v.Packages.State, v.Packages.Count = "sent", packagesIn(names)
		}
		if r.fits(list) {
			r.skip("unpack")
			r.skip("packages")
			if err = r.inspectTree(ctx, r.rec.Again, list); err != nil {
				return err
			}
			r.compare(list)
			return r.keep(ctx, func(context.Context) (string, error) {
				_, err := tree.Read(root, r.rec.Again)
				return r.rec.Again, err
			})
		}
	}
	if err = r.step("unpack"); err != nil {
		return err
	}
	if err = roomFor(ctx, filepath.Dir(r.dir), 2*(list.Bytes+int64(len(list.Entries))*fileCost)); err != nil {
		return err
	}
	if err = r.room(ctx, list.Bytes); err != nil {
		return err
	}
	draft, err := tree.Begin(root)
	if err != nil {
		return err
	}
	defer func() { _ = draft.Discard() }()
	project, err := newProject(draft, r.project())
	if err != nil {
		return err
	}
	defer project.root.Close()
	if err = copyProject(limit, root, r.rec.Again, list, r.python(), keep, project); err != nil {
		return timed(limit, ctx, err, unpackTime)
	}
	for _, name := range r.folders() {
		if i := slices.IndexFunc(list.Entries, func(e tree.Entry) bool { return e.Kind != tree.Folder && strings.HasPrefix(name+"/", e.Path+"/") }); i >= 0 {
			return &management.CheckRefusal{Code: string(site.FoldersFile), Entry: list.Entries[i].Path, Text: "a file or a link is where a writable folder must be"}
		}
		if err = project.Folder(name); err != nil {
			return err
		}
	}
	if !keep {
		err = r.install(ctx, draft)
	} else if r.skip("packages"); list.Installed {
		draft.Installed()
	}
	if err != nil {
		return err
	}
	return r.publish(ctx, draft)
}

func inModules(name string) bool { return strings.Contains("/"+name+"/", "/node_modules/") }

func inVendor(name string) bool { return name == "vendor" || strings.HasPrefix(name, "vendor/") }

func inPackages(name string) bool {
	return name == site.PackagesFolder || strings.HasPrefix(name, site.PackagesFolder+"/")
}

// copyProject copies a verified tree. The packages that Keelstead installed are
// only in it if they stay.
func copyProject(ctx context.Context, root, name string, list tree.List, python, keep bool, to *projectCopy) error {
	return copyEntries(ctx, root, name, list, func(name string) bool { return !keep && (python && inPackages(name) || !python && inVendor(name)) }, to)
}

// copyEntries copies a version without what is skipped.
func copyEntries(ctx context.Context, root, name string, list tree.List, skip func(string) bool, to archive.Sink) error {
	app, err := tree.Dir(root, name)
	if err != nil {
		return err
	}
	from, err := os.OpenRoot(app)
	if err != nil {
		return err
	}
	defer from.Close()
	for _, e := range list.Entries {
		if err = ctx.Err(); err != nil {
			return err
		}
		switch {
		case skip(e.Path):
		case e.Kind == tree.Folder:
			err = to.Folder(e.Path)
		case e.Kind == tree.Link:
			err = to.Link(e.Path, e.Target)
		default:
			var f *os.File
			if f, err = from.Open(e.Path); err == nil {
				err = errors.Join(to.File(e.Path, e.Executable, e.Bytes, f), f.Close())
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *checkRun) skip(step string) {
	for i := range r.rec.View.Steps {
		if s := &r.rec.View.Steps[i]; s.ID == step {
			s.State = "skipped"
		} else if s.State == "running" {
			s.State = "done"
		}
	}
}

func (r *checkRun) install(ctx context.Context, draft *tree.Draft) error {
	if err := r.step("packages"); err != nil {
		return err
	}
	var secrets [][]byte
	defer func() {
		for _, s := range secrets {
			clear(s)
		}
	}()
	// The installer needs to know which site this is. The rest of it, variables too,
	// is nobody's business there.
	s := site.Site{ID: r.site.ID, ApplicationID: r.site.ApplicationID, EnvironmentName: r.site.EnvironmentName, ServerID: r.site.ServerID}
	in := packageRequest{Site: s, Origin: r.rec.Origin, Project: r.project(), Image: r.image, Groups: r.rec.Groups, Job: r.rec.View.ID,
		Hosts: func(ctx context.Context, host string) (packageAccess, bool, error) {
			a, user, token, err := r.m.savedAccess(ctx, inventory.AccessComposer, host)
			if err != nil || a.ID == "" {
				return packageAccess{}, false, err
			}
			if !slices.Contains(r.rec.Access, a.ID) {
				r.rec.Access = append(r.rec.Access, a.ID)
			}
			secrets = append(secrets, token)
			return packageAccess{User: user, Secret: token}, true, nil
		}}
	got, err := r.m.installPackages(ctx, draft, in, func(string) { r.tell() })
	if err != nil {
		return err
	}
	draft.Installed()
	r.rec.View.Packages = &management.Packages{State: "installed", Count: got.Count, List: got.List}
	if got.Unpinned {
		r.notice("unpinned", []string{got.List})
	}
	r.notice("plugins_skipped", append(slices.Clone(got.Plugins), got.Scripts...))
	for _, code := range got.Notices {
		r.rec.View.Notices = append(r.rec.View.Notices, management.CheckNotice{Code: code, Items: []string{}})
	}
	return nil
}

func (r *checkRun) notice(code string, items []string) {
	if len(items) == 0 {
		return
	}
	n := management.CheckNotice{Code: code, Total: len(items)}
	for _, v := range items[:min(len(items), noticeItems)] {
		n.Items = append(n.Items, archive.Shown(v))
	}
	r.rec.View.Notices = append(r.rec.View.Notices, n)
}

var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// exampleNames reads the names of a .env file and never its values.
func exampleNames(data []byte) (names []string) {
	lines := bufio.NewScanner(bytes.NewReader(data))
	lines.Buffer(nil, 128<<10)
	for lines.Scan() {
		name, _, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(lines.Text()), "export "), "=")
		if name = strings.TrimSpace(name); ok && variableName.MatchString(name) && !slices.Contains(names, name) && len(names) < 500 {
			names = append(names, name)
		}
	}
	return names
}

// found describes the project before anything is added to it. It returns the
// preset whose values it suggests.
func (r *checkRun) found(res archive.Result) (preset site.Preset) {
	v := &r.rec.View
	v.Files, v.Bytes = len(res.Files), res.Bytes
	v.Packages = &management.Packages{State: "none"}
	if slices.ContainsFunc(res.Files, func(f archive.Item) bool { return strings.HasPrefix(f.Name, "vendor/") }) {
		v.Packages.State, v.Packages.Count = "sent", sentPackages(res)
	}
	r.notice("left_out", res.LeftOut)
	var scripts struct {
		Scripts map[string]any `json:"scripts"`
	}
	if json.Unmarshal(res.Texts["package.json"], &scripts) == nil && scripts.Scripts["build"] != nil && !built(res) {
		r.notice("assets_missing", []string{"package.json"})
	}
	if res.Has(".gitmodules") {
		r.notice("submodules", []string{".gitmodules"})
	}
	if res.Pointers {
		r.notice("lfs", []string{".gitattributes"})
	}
	r.rec.Example = exampleNames(res.Texts[".env.example"])
	d := &management.Detected{Preset: "other", Root: ".", Writable: []management.WritableFolder{}, Commands: []management.CommandLine{}, Health: "/"}
	if res.Has("public/index.php") {
		d.Root = "public"
	}
	var composer struct {
		Require map[string]any `json:"require"`
	}
	if json.Unmarshal(res.Texts["composer.json"], &composer) == nil && composer.Require["laravel/framework"] != nil && res.Has("artisan") {
		preset = site.LaravelPreset()
		d.Preset, d.Root, d.Health = management.Laravel, preset.Root, preset.Health
		for _, f := range preset.Folders {
			d.Writable = append(d.Writable, management.NewFolder(f.Folder, f.LeaveOut))
		}
		for _, c := range preset.Files {
			d.Commands = append(d.Commands, suggested(c))
		}
		line := suggested(*preset.Migration)
		d.Migration = &line
	}
	v.Detected = d
	return preset
}

func suggested(c site.Command) management.CommandLine {
	words, _ := site.CommandWords(c.Text) // A test checks every preset.
	return management.CommandLine{Text: c.Text, Words: words, Limit: c.Limit}
}

// built finds what the usual front-end tools write.
func built(res archive.Result) bool {
	return slices.ContainsFunc(res.Files, func(f archive.Item) bool {
		for _, dir := range []string{"public/build/", "public/dist/", "public/assets/", "public/js/", "public/css/", "dist/", "build/"} {
			if strings.HasPrefix(f.Name, dir) {
				return true
			}
		}
		return f.Name == "public/mix-manifest.json"
	})
}

// sentPackages counts the folders vendor/<owner>/<name>.
func sentPackages(res archive.Result) int {
	names := make([]string, 0, len(res.Files))
	for _, f := range res.Files {
		names = append(names, f.Name)
	}
	return packagesIn(names)
}

func packagesIn(names []string) int {
	seen := map[string]bool{}
	for _, name := range names {
		if parts := strings.SplitN(name, "/", 4); len(parts) == 4 && parts[0] == "vendor" && parts[1] != "bin" && parts[1] != "composer" {
			seen[parts[1]+"/"+parts[2]] = true
		}
	}
	return len(seen)
}

// migration reports a file such as database/migrations/2026_create_users.php.
// Python has it in shop/migrations/0002_price.py.
func migration(name string, python bool) bool {
	ext := path.Ext(name)
	if strings.HasPrefix(name, "vendor/") || inModules(name) || python && (inPackages(name) || path.Base(name) == "__init__.py") ||
		ext != ".sql" && !(ext == ".php" && !python) && !(ext == ".py" && python) {
		return false
	}
	return slices.ContainsFunc(strings.Split(path.Dir(name), "/"), func(part string) bool { return strings.EqualFold(part, "migrations") })
}

// startFolders names the folders that a site could serve and that have an
// index.php. If there are too many it leaves out the deepest ones, always all
// of one level.
func startFolders(list tree.List) *management.StartFolders {
	return shortest(slices.DeleteFunc(list.StartFolders(), func(name string) bool { return site.ValidFolder(name) != nil }), maxStarts)
}

// projectFolders names the folders in which a site could write.
func projectFolders(list tree.List, start bool) *management.StartFolders {
	all := []string{}
	for _, e := range list.Entries {
		if e.Kind == tree.Folder && e.Path != "vendor" && !strings.HasPrefix(e.Path, "vendor/") && !inModules(e.Path) && !(start && inPackages(e.Path)) {
			all = append(all, e.Path)
		}
	}
	all = slices.DeleteFunc(all, func(name string) bool {
		return site.ValidFolder(name) != nil && (!start || site.FoldersFit([]site.Folder{{Path: name}}, "") != nil)
	})
	slices.SortStableFunc(all, func(a, b string) int { return cmp.Compare(tree.FolderLevels(a), tree.FolderLevels(b)) })
	return shortest(all, maxFolders)
}

func shortest(all []string, limit int) *management.StartFolders {
	out := management.StartFolders{Folders: all, Levels: site.FolderDepth}
	if len(all) > limit {
		out.Levels = tree.FolderLevels(all[limit]) - 1
		out.Folders = slices.DeleteFunc(all, func(name string) bool { return tree.FolderLevels(name) > out.Levels })
	}
	return &out
}

// compare names what is new for the site: migrations that the version that is
// online does not have, and variables that nobody has set.
func (r *checkRun) compare(list tree.List) {
	if r.static() {
		return // It has neither.
	}
	online := map[string]bool{}
	known := r.site.ID == "" || r.site.Active.ID == ""
	v := &r.rec.View
	if r.site.Active.FromFiles() {
		if old, err := tree.Read(r.m.host.treeRoot(), r.site.Active.Tree.Files); err == nil {
			known = true
			for _, e := range old.Entries {
				online[e.Path] = true
			}
			if r.python() && v.Packages != nil {
				n := changedPackages(pythonPackages(old), pythonPackages(list))
				v.Packages.Changed = &n
			}
		}
	}
	v.Migrations = []string{}
	if known {
		for _, e := range list.Entries {
			if e.Kind == "" && migration(e.Path, r.python()) && !online[e.Path] && len(v.Migrations) < noticeItems {
				v.Migrations = append(v.Migrations, archive.Shown(e.Path))
			}
		}
	}
	if r.site.ID == "" {
		if v.Folders = projectFolders(list, r.site.OwnStart()); !r.site.OwnStart() {
			v.Start = startFolders(list)
		}
	}
	var missing []string
	for _, name := range r.rec.Example {
		if !slices.Contains(r.names, name) {
			missing = append(missing, name)
		}
	}
	r.notice("variables_missing", missing)
}

// projectCopy writes the project twice: into the draft, and into the folder
// that Composer gets. Composer can change that one as it likes.
type projectCopy struct {
	*tree.Draft
	root *os.Root
}

func newProject(d *tree.Draft, dir string) (*projectCopy, error) {
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	return &projectCopy{d, root}, err
}

func (p *projectCopy) Folder(name string) error {
	if err := p.Draft.Folder(name); err != nil {
		return err
	}
	return p.root.MkdirAll(name, 0755)
}

func (p *projectCopy) File(name string, executable bool, size int64, src io.Reader) error {
	mode := os.FileMode(0644)
	if executable {
		mode = 0755
	}
	if dir := path.Dir(name); dir != "." {
		if err := p.root.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}
	f, err := p.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	return errors.Join(p.Draft.File(name, executable, size, io.TeeReader(src, f)), f.Close())
}

func (p *projectCopy) Link(name, target string) error {
	if err := p.Draft.Link(name, target); err != nil {
		return err
	}
	return p.root.Symlink(target, name)
}

// changed says why a finished check cannot be deployed any more. Online is the
// version that is online.
func (r checkRecord) changed(now site.Source, online site.Candidate, images []string) string {
	if r.Working && r.Online != online.Digest {
		return "prepared_changed"
	}
	if r.Base != "" && r.Base != online.Tree.Files {
		return "prepared_changed"
	}
	if r.Again != "" {
		// These files, and not where the next ones come from.
		if r.Again != online.Tree.Files || !slices.Contains(images, r.Image) {
			return "prepared_changed"
		}
		return ""
	}
	from := r.From
	if r.Origin != "github" {
		from.Repository, from.Branch, now.Repository, now.Branch = "", "", "", ""
	}
	// Files of a static site need no image.
	if from != now || r.Image != "" && !slices.Contains(images, r.Image) {
		return "prepared_changed"
	}
	return ""
}
