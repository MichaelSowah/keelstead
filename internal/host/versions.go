// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// A version from files needs more than its image. This file gets it ready
// before the first container is made:
//
//	<parent of sites>/files/<digest>/app   its code, for all sites (package tree)
//	<site>/kept/<folder>                   a kept folder, of the site
//	<site>/made/<key>/<folder>             a folder per version
//	<site>/added/<digest>/<name>           a read-only file that is added
//	<site>/temporary/<version>             a temporary folder on the disk
//
// Only root can enter the folders above them. The site is another user, and gets
// each of them alone, at the places of the list saved with the version.
const (
	keptFolders = "kept"
	madeFolders = "made"
	addedFiles  = "added"
	temporaries = "temporary"
	// madeReady is written into made/<key> when everything in it is complete.
	// Beside it are the folders of the version, whose names have no such sign
	// at their start, and none starts with a dot.
	madeReady = "+ready"
	unmade    = ".new-"
	// noVisitorFiles is the default of the server in our images.
	noVisitorFiles = "/.keelstead-none"
)

// They own what a site can write. Only tests change them.
var siteUser, siteGroup = 65532, 65532

// Only tests change it.
var flushFolder = tree.Flush

func (l layout) treeRoot() string { return filepath.Join(filepath.Dir(l.sites), "files") }

// siteStore returns a closed folder of the site, and makes what is missing.
func (l layout) siteStore(s site.Site, parts ...string) (string, error) {
	if s.EnvironmentName == "staging" && s.ApplicationID == s.ID {
		return "", errors.New("staging storage requires a separate environment")
	}
	if uuid.Validate(s.ApplicationID) != nil || uuid.Validate(s.ID) != nil {
		return "", errors.New("invalid storage identity")
	}
	dir := l.sites
	for _, part := range append([]string{s.ApplicationID, s.ID}, parts...) {
		dir = filepath.Join(dir, part)
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		if err := private(dir, true); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// openVersion checks the files of the version in s.Candidate, gets its folders
// ready and saves what its containers get. Every start of a version goes
// through here. It does nothing for a finished image.
func (m SiteManager) openVersion(ctx context.Context, db *inventory.Store, s *site.Site, env site.Environment) error {
	c := &s.Candidate
	if !c.FromFiles() {
		return nil
	}
	app, err := tree.Dir(m.host.treeRoot(), c.Tree.Files)
	if err != nil {
		return err
	}
	list, err := tree.Verify(ctx, m.host.treeRoot(), c.Tree.Files)
	if errors.Is(err, os.ErrNotExist) {
		return errors.Join(site.FilesMissing, err)
	}
	if err != nil {
		return err
	}
	folders, err := c.WritableFolders()
	if err != nil {
		return err
	}
	if !list.HasFolder(c.Folder) {
		return site.FolderMissing
	}
	var writable []string
	for _, f := range folders {
		if !list.HasFolder(f.Path) {
			return fmt.Errorf("%w: %s", site.FoldersMissing, f.Path)
		}
		writable = append(writable, f.Path)
	}
	addresses, err := list.Visitors(c.Folder, writable)
	if err != nil {
		return fmt.Errorf("%w: %w", site.FoldersAddress, err)
	}
	contents := site.Contents{Mounts: []site.Mount{{Source: app, Target: site.ProjectFolder}}, Values: []string{visitorFiles(addresses)}}
	for folder, wanted := range map[string]bool{site.Socket: env.Postgres, site.MySQLSocket: env.MySQL} {
		if wanted {
			contents.Mounts = append(contents.Mounts, site.Mount{Source: folder, Target: folder})
		}
	}
	if env.UploadDir != "" {
		contents.Mounts = append(contents.Mounts, site.Mount{Source: env.UploadDir, Target: "/uploads", Writable: true})
	}
	if err = m.addToVersion(*s, *c, &contents); err != nil {
		return err
	}
	for _, v := range env.Values {
		if name, _, _ := strings.Cut(v, "="); contents.Sets(name) {
			return fmt.Errorf("%w: %s", site.FolderSetting, name)
		}
	}
	x := folderMaker{m.host, *s, app, list}
	key, err := m.madeKey(*c, append(slices.Clone(env.Values), contents.Values...))
	if err != nil {
		return err
	}
	again, err := x.madeBefore(key, folders)
	if err == nil && again && c.Tree.Commands != "" {
		// Kept folders that are filled anew lack what the commands wrote there.
		again, err = db.OwnsFolders(s.ID)
	}
	if err != nil {
		return err
	}
	if !again {
		if err = x.make(ctx, key, folders); err != nil {
			return err
		}
	}
	for _, f := range folders {
		var dir string
		if f.Kept {
			dir, err = x.keep(ctx, db, f)
		} else if dir, err = m.host.siteStore(*s, madeFolders, key); err == nil {
			dir = filepath.Join(dir, f.Name())
		}
		if err != nil {
			return err
		}
		contents.Mounts = append(contents.Mounts, site.Mount{Source: dir, Target: f.Target(), Writable: true})
	}
	saved := contents.Encode()
	if c.Step == "creating" {
		// Before the first container, so that a later agent can check each one.
		err = db.SaveContents(c, key, saved)
	} else {
		c.Tree.Key, c.Tree.Contents = key, saved
	}
	if err != nil || again {
		return err
	}
	if err = m.createFiles(ctx, db, *s, env); err != nil {
		return err
	}
	return x.ready(key)
}

// openCommands does the same for commands that run before their version exists,
// as in a promotion. A folder per version that they make is used again by the
// version. The caller runs done after the commands.
func (m SiteManager) openCommands(ctx context.Context, db *inventory.Store, d candidateEngine, s *site.Site) (done func(), err error) {
	done = func() {}
	c := s.Candidate
	if !c.FromFiles() {
		return done, nil
	}
	if _, err = d.CheckFolder(ctx, *s); err != nil {
		return done, err
	}
	env, err := m.environment(db, *s, c)
	if err != nil {
		return done, err
	}
	next := *s
	next.Candidate.ID = uuid.NewString()
	err = m.openVersion(ctx, db, &next, env)
	s.Candidate.Tree = next.Candidate.Tree
	return func() { m.host.dropTemporary(*s, next.Candidate.ID) }, err
}

// dropTemporary removes the temporary folder of a version whose containers are
// gone. What it cannot remove, sweepTemporaries tries again.
//
// The folders in made/ and added/ stay. A later version or a rollback can use
// them again, and finding those that none can use is part of the clean-up in
// Step E of v0.4.5.
func (l layout) dropTemporary(s site.Site, version string) {
	if uuid.Validate(version) == nil {
		_ = os.RemoveAll(filepath.Join(l.sites, s.ApplicationID, s.ID, temporaries, version))
	}
}

// emptyTemporary removes what uploads left in the folder of a version whose
// container is about to start again. The folder stays, because the container
// has it.
func (l layout) emptyTemporary(s site.Site) error {
	dir := filepath.Join(l.sites, s.ApplicationID, s.ID, temporaries, s.Candidate.ID)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	for _, e := range entries {
		err = errors.Join(err, os.RemoveAll(filepath.Join(dir, e.Name())))
	}
	return err
}

// sweepVersions removes what a program left that stopped while it got a version
// ready: temporary folders that no container has, and drafts of the store. The
// caller has the writer lock, and has ended the commands that nobody waits for.
func (m SiteManager) sweepVersions(db *inventory.Store, h inventory.Server, busy ticketScope) error {
	if ready, err := db.FilesReady(); err != nil || !ready {
		return err
	}
	return errors.Join(tree.Sweep(m.host.treeRoot()), m.sweepTemporaries(db, h, busy))
}

// sweepTemporaries does it only for the folders of versions.
func (m SiteManager) sweepTemporaries(db *inventory.Store, h inventory.Server, busy ticketScope) error {
	items, err := db.Sites()
	if err != nil {
		return err
	}
	for _, s := range items {
		if s.ServerID == h.ID && s.Container() && !busy.has(s.Domain) {
			err = errors.Join(err, m.sweepTemporary(db, s))
		}
	}
	return err
}

func (m SiteManager) sweepTemporary(db *inventory.Store, s site.Site) error {
	entries, err := os.ReadDir(filepath.Join(m.host.sites, s.ApplicationID, s.ID, temporaries))
	if len(entries) == 0 {
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return err
	}
	// A command, a cron run or a worker that still drains can have the folder
	// of an older version. Then all wait for the next time.
	if open, err := db.HasOpenWork(s.ID); err != nil || open {
		return err
	}
	runs, err := m.recordedRuns()
	if err != nil || slices.ContainsFunc(runs, func(r activity.Run) bool { return r.Site == s.ID }) {
		return err
	}
	processes, err := db.Processes(s)
	if err != nil || slices.ContainsFunc(processes, func(p site.Process) bool { return p.Draining }) {
		return err
	}
	used := []string{s.Active.ID, s.Candidate.ID}
	for _, p := range processes {
		used = append(used, p.DeploymentID)
	}
	for _, e := range entries {
		if !slices.Contains(used, e.Name()) {
			m.host.dropTemporary(s, e.Name())
		}
	}
	return nil
}

// sweepAtStart does it for the agent before it takes any work. If Docker or the
// lock is not there, site reconcile and the next start do it.
func (m SiteManager) sweepAtStart(ctx context.Context) {
	if _, err := os.Lstat(m.host.treeRoot()); err != nil {
		return // This server has no files.
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_ = m.inventoryContext(ctx, true, func(db *inventory.Store, h inventory.Server) error {
		return m.sweepLeft(ctx, db, h, ticketScope{})
	})
}

func (m SiteManager) sweepLeft(ctx context.Context, db *inventory.Store, h inventory.Server, busy ticketScope) error {
	if err := m.sweepFolderChecks(ctx, db, h, busy); err != nil {
		return err
	}
	if err := m.sweepVersions(db, h, busy); err != nil {
		return err
	}
	list, err := withUploads(db, h)
	if err != nil {
		return err
	}
	// A leftover, or a container that somebody changed, must not stop a repair.
	walks := sweepWalks{}
	defer walks.keep(nil)
	_ = m.sweepUsed(ctx, list, time.Now(), walks)
	return nil
}

func visitorFiles(addresses []string) string {
	value := noVisitorFiles
	if len(addresses) > 0 {
		var all []string
		for _, a := range addresses {
			all = append(all, a, a+"/*")
		}
		value = strings.Join(all, " ")
	}
	return site.VisitorVariable + "=" + value
}

// madeKey names the folders per version. They belong to the files, the image
// and the variables that the container really gets, because a cache can hold
// any of them, and to its PHP settings, which can change what a command writes.
// The key of the server hides the values.
func (m SiteManager) madeKey(c site.Candidate, env []string) (string, error) {
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return "", err
	}
	slices.Sort(env)
	parts := []any{c.Tree.Files, c.Image, c.Folder, c.Tree.Folders, c.Tree.Commands, env}
	if c.Tree.PHP != "" { // Other versions keep the key they had.
		parts = append(parts, c.Tree.PHP)
	}
	data, err := json.Marshal(parts)
	if err != nil {
		return "", err
	}
	h := hmac.New(sha256.New, key)
	h.Write([]byte("folders-per-version/v1\n"))
	h.Write(data)
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// fileRun is one run of the commands that create files. The folders of the
// version in site.Candidate exist and are on its saved list, and nothing of it
// has started.
type fileRun struct {
	site site.Site
	env  site.Environment
	// job is open in the journal for as long as the commands run: the start of
	// the version, or a job of its own if that start is not a job. Step D records
	// each command with its number, its output and its end for this job, and ends
	// a container without such a record.
	job string
	// commands have their words and their limits. The context ends after all
	// limits together.
	commands []site.NumberedCommand
}

// createFiles is where the commands that create files run. An error stops the
// start, and the folders are made anew next time. Running them is Step D of
// v0.4.5. Until then a version that has such commands is refused.
func (m SiteManager) createFiles(ctx context.Context, db *inventory.Store, s site.Site, env site.Environment) (err error) {
	run := fileRun{site: s, env: env, job: s.Candidate.ID}
	if run.commands, err = s.Candidate.Tree.FileCommands(); err != nil || len(run.commands) == 0 {
		return err
	}
	if m.tools.fileCommands == nil {
		return site.FilesBuild
	}
	starts := s.Candidate.Step == "creating"
	if !starts {
		if run.job, err = db.BeginFiles(s); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, s.Candidate.Tree.CommandTime())
	defer cancel()
	err = m.tools.fileCommands(ctx, db, run)
	if !starts {
		err = errors.Join(err, db.EndFiles(run.job, err == nil))
	}
	return err
}

// addToVersion is the one place where a version gets more than its code and its
// writable folders: a read-only file, variables and a temporary folder. These
// are its PHP settings.
func (m SiteManager) addToVersion(s site.Site, c site.Candidate, out *site.Contents) error {
	add := phpAddition
	if m.tools.additions != nil {
		add = m.tools.additions
	}
	a, err := add(s, c)
	if err == nil {
		err = a.Validate()
	}
	if err != nil {
		return err
	}
	if a.Name != "" {
		dir, err := m.host.addedFile(s, a)
		if err != nil {
			return err
		}
		out.Mounts = append(out.Mounts, site.Mount{Source: dir, Target: a.Folder})
	}
	if a.Temporary != "" {
		if uuid.Validate(c.ID) != nil {
			return errors.New("invalid version")
		}
		parent, err := m.host.siteStore(s, temporaries)
		if err != nil {
			return err
		}
		dir := filepath.Join(parent, c.ID)
		if err = errors.Join(os.RemoveAll(dir), os.Mkdir(dir, 0700), os.Lchown(dir, siteUser, -1)); err != nil {
			return err
		}
		out.Mounts = append(out.Mounts, site.Mount{Source: dir, Target: a.Temporary, Writable: true})
	}
	out.Values = append(out.Values, a.Values...)
	return nil
}

// addedFile writes the file once. Its folder is named by its name and text, so
// it never changes under a container that runs.
func (l layout) addedFile(s site.Site, a site.Addition) (string, error) {
	parent, err := l.siteStore(s, addedFiles)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(parent, fmt.Sprintf("%x", sha256.Sum256(append([]byte(a.Name+"\n"), a.Text...))))
	file := filepath.Join(dir, a.Name)
	if _, err = os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		draft := filepath.Join(parent, unmade+uuid.NewString())
		err = errors.Join(os.Mkdir(draft, 0755), os.Chmod(draft, 0755), os.WriteFile(filepath.Join(draft, a.Name), a.Text, 0444), os.Chmod(filepath.Join(draft, a.Name), 0444))
		if err == nil {
			err = errors.Join(syncFile(filepath.Join(draft, a.Name)), syncFile(draft))
		}
		if err == nil {
			err = os.Rename(draft, dir)
		}
		if err == nil {
			err = syncFile(parent)
		}
		if err != nil {
			return "", errors.Join(err, os.RemoveAll(draft))
		}
	} else if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(file)
	if err != nil {
		return "", err
	}
	text, err := os.ReadFile(file)
	if err != nil || len(entries) != 1 || info.Mode() != 0444 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() || string(text) != string(a.Text) {
		return "", errors.Join(errors.New("the added file of this version was changed"), err)
	}
	return dir, nil
}

func syncFile(name string) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// folderMaker makes the writable folders of one version.
type folderMaker struct {
	host layout
	site site.Site
	app  string
	list tree.List
}

// writableFolder reports a folder that the site can use. Its parent is closed,
// so the site can neither move it nor put a link in its place.
func writableFolder(dir string) (bool, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err == nil && (!info.IsDir() || int(info.Sys().(*syscall.Stat_t).Uid) != siteUser) {
		err = fmt.Errorf("unexpected owner or type of %s", dir)
	}
	return err == nil, err
}

// madeBefore decides whether the folders per version are used again or made.
// Used again are only complete ones, with everything in them, for the same
// files, image and variables. Without the mark the commands that create files
// did not all end well.
func (x folderMaker) madeBefore(key string, folders []site.Folder) (bool, error) {
	parent, err := x.host.siteStore(x.site, madeFolders)
	if err != nil {
		return false, err
	}
	dir := filepath.Join(parent, key)
	if err = private(dir, true); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if err = private(filepath.Join(dir, madeReady), false); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	for _, f := range folders {
		if f.Kept {
			continue
		}
		if there, err := writableFolder(filepath.Join(dir, f.Name())); err != nil || !there {
			return false, err
		}
	}
	return true, nil
}

// make writes the folders per version anew, with the files that were sent.
func (x folderMaker) make(ctx context.Context, key string, folders []site.Folder) error {
	parent, err := x.host.siteStore(x.site, madeFolders)
	if err != nil {
		return err
	}
	if err = sweepDrafts(parent); err != nil {
		return err
	}
	draft := filepath.Join(parent, unmade+uuid.NewString())
	if err = os.Mkdir(draft, 0700); err != nil {
		return err
	}
	err = written(draft, func() error {
		for _, f := range folders {
			if f.Kept {
				continue
			}
			if err := x.fill(ctx, filepath.Join(draft, f.Name()), f); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return errors.Join(err, os.RemoveAll(draft))
	}
	// Nothing runs with an incomplete one, so nobody uses what goes away.
	dir := filepath.Join(parent, key)
	if err = os.RemoveAll(dir); err != nil {
		return err
	}
	if err = os.Rename(draft, dir); err != nil {
		return err
	}
	return syncFile(parent)
}

// ready marks the folders of a key as complete.
func (x folderMaker) ready(key string) error {
	dir, err := x.host.siteStore(x.site, madeFolders, key)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, madeReady), os.O_CREATE|os.O_EXCL|os.O_WRONLY|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close(), syncFile(dir))
}

// sweepDrafts removes what a stopped program left. The caller is the only
// writer of the site.
func sweepDrafts(parent string) error {
	entries, err := os.ReadDir(parent)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), unmade) {
			err = errors.Join(err, os.RemoveAll(filepath.Join(parent, e.Name())))
		}
	}
	return err
}

// keep returns a kept folder of the site. Each version that starts fills it
// anew until the site owns it, see inventory.OwnsFolders. After that only
// missing folders are added, and nothing in it is ever removed.
func (x folderMaker) keep(ctx context.Context, db *inventory.Store, f site.Folder) (string, error) {
	parent, err := x.host.siteStore(x.site, keptFolders)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(parent, f.Name())
	there, err := writableFolder(dir)
	if err != nil {
		return "", err
	}
	made, err := db.KeptFolder(x.site.ID, f.Path)
	if err != nil {
		return "", err
	}
	owned := made
	if !owned {
		if owned, err = db.OwnsFolders(x.site.ID); err != nil {
			return "", err
		}
	}
	switch {
	case there && owned:
		err = x.addFolders(dir, f)
	case made:
		// Never start with an empty folder where the data of the site was.
		return "", fmt.Errorf("the kept folder %s is missing at %s; restore it first", f.Path, dir)
	default:
		err = x.fillKept(ctx, parent, dir, f, there)
	}
	if err != nil || !owned {
		return dir, err // The first switch records it.
	}
	return dir, db.RecordKeptFolder(x.site.ID, f.Path)
}

// fillKept puts the files that were sent in place of what an earlier version
// brought. That version is gone, so nothing has the old folder open. Killed
// between the two moves, the next start fills the folder again.
func (x folderMaker) fillKept(ctx context.Context, parent, dir string, f site.Folder, there bool) error {
	if err := sweepDrafts(parent); err != nil {
		return err
	}
	draft, old := filepath.Join(parent, unmade+uuid.NewString()), filepath.Join(parent, unmade+uuid.NewString())
	if err := written(parent, func() error { return x.fill(ctx, draft, f) }); err != nil {
		return errors.Join(err, os.RemoveAll(draft))
	}
	if there {
		if err := os.Rename(dir, old); err != nil {
			return errors.Join(err, os.RemoveAll(draft))
		}
	}
	return errors.Join(os.Rename(draft, dir), syncFile(parent), os.RemoveAll(old))
}

// below calls fn for each entry of the version inside a folder, parents first.
func (x folderMaker) below(folder string, fn func(e tree.Entry, rel string) error) error {
	for _, e := range x.list.Entries {
		if rel, ok := strings.CutPrefix(e.Path, folder+"/"); ok {
			if err := fn(e, rel); err != nil {
				return err
			}
		}
	}
	return nil
}

// written calls write and returns when all it wrote is on the disk of dir.
func written(dir string, write func() error) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = write(); err != nil {
		return err
	}
	return flushFolder(f)
}

// fill copies a folder of the version to a new place that only root can reach.
// The version is verified and read-only, so its paths can be trusted. The
// caller writes it to the disk, see written.
func (x folderMaker) fill(ctx context.Context, dir string, f site.Folder) error {
	var size uint64
	_ = x.below(f.Path, func(e tree.Entry, _ string) error { size += uint64(e.Bytes) + 4096; return nil })
	if err := backup.CheckSpace(ctx, backup.SpaceNeed{Path: filepath.Dir(dir), Bytes: size}); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	folders := []string{dir}
	err := x.below(f.Path, func(e tree.Entry, rel string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		to := filepath.Join(dir, filepath.FromSlash(rel))
		switch e.Kind {
		case tree.Folder:
			folders = append(folders, to)
			return errors.Join(os.Mkdir(to, 0755), os.Chmod(to, 0755))
		case tree.Link:
			return errors.Join(os.Symlink(e.Target, to), os.Lchown(to, siteUser, siteGroup))
		}
		mode := os.FileMode(0644)
		if e.Executable {
			mode = 0755
		}
		return copyInto(filepath.Join(x.app, filepath.FromSlash(e.Path)), to, mode)
	})
	// The site owns a folder only when everything in it is complete.
	for _, name := range slices.Backward(folders) {
		err = errors.Join(err, os.Lchown(name, siteUser, siteGroup))
	}
	return err
}

func copyInto(from, to string, mode os.FileMode) error {
	src, err := os.OpenFile(from, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer dst.Close()
	if _, err = dst.ReadFrom(src); err != nil {
		return err
	}
	return errors.Join(dst.Chmod(mode), dst.Chown(siteUser, siteGroup))
}

// addFolders adds folders that a kept folder lacks. The site can change it at
// the same time, so every step is taken from an open folder and follows no
// link. Where the site has a file or a link, its choice stays.
func (x folderMaker) addFolders(dir string, f site.Folder) error {
	root, err := inspect.Open(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return x.below(f.Path, func(e tree.Entry, rel string) error {
		if e.Kind != tree.Folder {
			return nil
		}
		return addFolder(root, strings.Split(rel, "/"))
	})
}

func addFolder(root *os.File, parts []string) error {
	at := root
	defer func() {
		if at != root {
			at.Close()
		}
	}()
	for _, part := range parts {
		err := unix.Mkdirat(int(at.Fd()), part, 0755)
		made := err == nil
		if err != nil && !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("add the folder %s: %w", path.Join(parts...), err)
		}
		next, err := inspect.Child(at, part)
		if err != nil {
			return nil // A link, or the site moved it in this moment.
		}
		var st unix.Stat_t
		if err = unix.Fstat(int(next.Fd()), &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
			next.Close()
			return err
		}
		if made && int(st.Uid) == os.Geteuid() {
			if err = errors.Join(next.Chmod(0755), next.Chown(siteUser, siteGroup)); err != nil {
				next.Close()
				return err
			}
		}
		if at != root {
			at.Close()
		}
		at = next
	}
	return nil
}
