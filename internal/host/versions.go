// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	// madeEmpty is there instead after WithEmptyFolders.
	madeEmpty = "+empty"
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
		return errors.Join(c.Tree.Missing(), err)
	}
	if err != nil {
		return err
	}
	folders, err := c.WritableFolders()
	if err != nil {
		return err
	}
	// Without a folder of its own, a Node.js site starts in the project folder.
	if !list.HasFolder(cmp.Or(c.Folder, ".")) {
		return site.FolderMissing
	}
	var writable []string
	for _, f := range folders {
		if !list.HasFolder(f.Path) {
			return fmt.Errorf("%w: %s", site.FoldersMissing, f.Path)
		}
		writable = append(writable, f.Path)
	}
	added, err := m.addition(*s, *c)
	if err != nil {
		return err
	}
	if err = s.TakesVariables(*c, env.Values); err == nil {
		err = m.variablesFit(s.Spec, *c, env.Values, writable)
	}
	if err != nil {
		return err
	}
	contents := site.Contents{Mounts: []site.Mount{{Source: app, Target: site.ProjectFolder}}}
	if contents.Values, err = versionValues(list, *c, writable, added); err != nil {
		return err
	}
	for folder, wanted := range map[string]bool{site.Socket: env.Postgres, site.MySQLSocket: env.MySQL} {
		if wanted {
			contents.Mounts = append(contents.Mounts, site.Mount{Source: folder, Target: folder})
		}
	}
	if env.UploadDir != "" {
		contents.Mounts = append(contents.Mounts, site.Mount{Source: env.UploadDir, Target: "/uploads", Writable: true})
	}
	if err = m.addToVersion(*s, *c, added, &contents); err != nil {
		return err
	}
	for _, v := range env.Values {
		if name, _, _ := strings.Cut(v, "="); contents.Sets(name) {
			return site.SettingTaken(name)
		}
	}
	x := folderMaker{m.host, *s, app, list}
	key, err := m.madeKey(*c, append(slices.Clone(env.Values), contents.Values...))
	if err != nil {
		return err
	}
	empty := false
	if c.Tree.Commands != "" && ctx.Value(emptyFoldersKey{}) != nil {
		// Only for the very folders whose commands failed.
		failed, err := db.FailedFolders(s.ID, *c)
		if err != nil {
			return err
		}
		empty = failed == key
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
		// One that nobody waits for may still write into the old folders.
		if err = m.endFileCommands(ctx, *s); err != nil {
			return err
		}
		if err = x.make(ctx, key, folders); err != nil {
			return err
		}
	}
	if err = x.dropUnowned(ctx, db, folders); err != nil {
		return err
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
	if empty {
		return x.ready(key, madeEmpty)
	}
	if c.Tree.Commands != "" {
		dir, err := m.host.siteStore(*s, madeFolders, key)
		if err != nil {
			return err
		}
		// The mark must not reach the disk before what the commands wrote.
		if err = written(dir, func() error { return m.createFiles(ctx, db, *s, env) }); err != nil {
			return err
		}
	}
	return x.ready(key, madeReady)
}

// versionValues are the variables that a version gets beside those of the site.
func versionValues(list tree.List, c site.Candidate, writable []string, added site.Addition) ([]string, error) {
	if c.Tree.Start != "" {
		return added.Values, nil // It serves its files itself.
	}
	addresses, err := list.Visitors(c.Folder, writable)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", site.FoldersAddress, err)
	}
	return append([]string{visitorFiles(addresses)}, added.Values...), nil
}

// canStartEmpty reports whether a rollback to an earlier version would start
// without its commands, see WithEmptyFolders. It would only do so for the very
// folders whose commands failed, and other variables need other folders.
func (m SiteManager) canStartEmpty(db *inventory.Store, s site.Site, c site.Candidate) (bool, error) {
	if c.Tree.Commands == "" {
		return false, nil
	}
	failed, err := db.FailedFolders(s.ID, c)
	if err != nil || failed == "" {
		return false, err
	}
	names, err := db.UsesNames(s)
	if err != nil {
		return false, err
	}
	// As in switchSite: earlier files with the variables that are online.
	c.ID, c.Config, c.Names = "", s.Active.Config, s.Active.Names || names
	s.Config, s.Candidate = s.Active.Config, c
	folders, err := c.WritableFolders()
	if err != nil {
		return false, err
	}
	var writable []string
	for _, f := range folders {
		writable = append(writable, f.Path)
	}
	list, err := tree.Read(m.host.treeRoot(), c.Tree.Files)
	if err != nil {
		return false, err
	}
	added, err := m.addition(s, c)
	if err != nil {
		return false, err
	}
	values, err := versionValues(list, c, writable, added)
	if err != nil {
		return false, err
	}
	env, err := m.environment(db, s, c)
	if err != nil {
		return false, err
	}
	key, err := m.madeKey(c, append(env.Values, values...))
	return key == failed, err
}

type emptyFoldersKey struct{}

// WithEmptyFolders is for a rollback, or a start after a restore, that failed at
// a command that creates files. The version then starts with the files that were sent, without that command.
func WithEmptyFolders(ctx context.Context) context.Context {
	return context.WithValue(ctx, emptyFoldersKey{}, true)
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

// dropTemporary puts the temporary folder of a version away whose containers are
// gone. If that fails, sweepVersions tries again.
//
// The folders in made/ and added/ stay. A later version or a rollback can use
// them again, and finding those that none can use is part of the clean-up in
// Step E of v0.4.5.
func (l layout) dropTemporary(s site.Site, version string) {
	if uuid.Validate(version) == nil {
		_ = putAway(filepath.Join(l.sites, s.ApplicationID, s.ID, temporaries, version))
	}
}

// emptyTemporary removes what uploads left in the folder of a version whose
// container is about to start again. The folder stays, because the container
// has it. What it does not remove in time, keepUploadsShort does.
func (l layout) emptyTemporary(ctx context.Context, s site.Site) error {
	dir, err := inspect.Open(filepath.Join(l.sites, s.ApplicationID, s.ID, temporaries, s.Candidate.ID))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	short, cancel := context.WithTimeout(ctx, removeBudget)
	defer cancel()
	return later(ctx, emptyTree(short, dir))
}

// sweepVersions puts away what a program left that stopped while it got a version
// ready: temporary folders that no container has, and drafts. The caller has the
// writer lock, and has ended the commands that nobody waits for. What a site
// could write is removed later, see removeAway.
func (m SiteManager) sweepVersions(ctx context.Context, db *inventory.Store, h inventory.Server, busy ticketScope) error {
	if ready, err := db.FilesReady(); err != nil || !ready {
		return err
	}
	err := errors.Join(tree.Sweep(m.host.treeRoot()), m.host.sweepImports(db))
	items, e := db.Sites()
	if e != nil {
		return errors.Join(err, e)
	}
	for _, s := range items {
		if s.ServerID == h.ID && s.Container() && !busy.has(s.Domain) {
			err = errors.Join(err, m.sweepTemporary(ctx, db, s))
			for _, store := range []string{keptFolders, madeFolders} {
				err = errors.Join(err, sweepDrafts(ctx, filepath.Join(m.host.sites, s.ApplicationID, s.ID, store)))
			}
		}
	}
	return err
}

func (m SiteManager) sweepTemporary(ctx context.Context, db *inventory.Store, s site.Site) error {
	dir, err := os.Open(filepath.Join(m.host.sites, s.ApplicationID, s.ID, temporaries))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	defer dir.Close()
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
	return eachName(ctx, dir, func(name string) error {
		if !slices.Contains(used, name) {
			m.host.dropTemporary(s, name)
		}
		return nil
	})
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
	if err := m.sweepVersions(ctx, db, h, busy); err != nil {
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
	if c.Tree.Start != "" {
		parts = append(parts, "start", c.Tree.Start)
	}
	if c.Tree.WordPress != "" {
		parts = append(parts, "wordpress", c.Tree.WordPress)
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

// addition is the one place where a version gets more than its code and its
// writable folders: a read-only file, variables and a temporary folder. These
// are its PHP settings, or the address of a Node.js program.
func (m SiteManager) addition(s site.Site, c site.Candidate) (a site.Addition, err error) {
	add := m.ownAddition
	if m.tools.additions != nil {
		add = m.tools.additions
	}
	if a, err = add(s, c); err == nil {
		err = a.Validate()
	}
	return
}

// addToVersion writes what an addition has beside its variables.
func (m SiteManager) addToVersion(s site.Site, c site.Candidate, a site.Addition, out *site.Contents) error {
	for _, f := range a.All() {
		dir, err := m.host.addedFile(s, f)
		if err != nil {
			return err
		}
		out.Mounts = append(out.Mounts, site.Mount{Source: dir, Target: f.Folder})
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
		if err = errors.Join(putAway(dir), os.Mkdir(dir, 0700), os.Lchown(dir, siteUser, -1)); err != nil {
			return err
		}
		out.Mounts = append(out.Mounts, site.Mount{Source: dir, Target: a.Temporary, Writable: true})
	}
	return nil
}

// addedFile writes the file once. Its folder is named by its name and text, so
// it never changes under a container that runs.
func (l layout) addedFile(s site.Site, a site.AddedFile) (string, error) {
	mode := os.FileMode(0444)
	if a.Program {
		mode = 0555
	}
	parent, err := l.siteStore(s, addedFiles)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(parent, fmt.Sprintf("%x", sha256.Sum256(append([]byte(a.Name+"\n"), a.Text...))))
	file := filepath.Join(dir, a.Name)
	if _, err = os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		draft := filepath.Join(parent, unmade+uuid.NewString())
		err = errors.Join(os.Mkdir(draft, 0755), os.Chmod(draft, 0755), os.WriteFile(filepath.Join(draft, a.Name), a.Text, mode), os.Chmod(filepath.Join(draft, a.Name), mode))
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
	if err != nil || len(entries) != 1 || info.Mode() != mode || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() || string(text) != string(a.Text) {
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
	err = private(filepath.Join(dir, madeReady), false)
	if errors.Is(err, os.ErrNotExist) && key == x.site.Active.Tree.Key {
		// The version online went there without its commands. It can start again.
		err = private(filepath.Join(dir, madeEmpty), false)
	}
	if errors.Is(err, os.ErrNotExist) {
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
	if err = sweepDrafts(ctx, parent); err != nil {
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
		return errors.Join(err, putAway(draft))
	}
	// Nothing runs with an incomplete one, so nobody uses what goes away.
	dir := filepath.Join(parent, key)
	if err = putAway(dir); err != nil {
		return err
	}
	if err = os.Rename(draft, dir); err != nil {
		return err
	}
	return syncFile(parent)
}

// ready marks the folders of a key as complete.
func (x folderMaker) ready(key, mark string) error {
	dir, err := x.host.siteStore(x.site, madeFolders, key)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, mark), os.O_CREATE|os.O_EXCL|os.O_WRONLY|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close(), syncFile(dir))
}

// sweepDrafts puts away what a stopped program left. The caller is the only
// writer of the site.
func sweepDrafts(ctx context.Context, parent string) error {
	dir, err := os.Open(parent)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	defer dir.Close()
	return eachName(ctx, dir, func(name string) error {
		if strings.HasPrefix(name, unmade) {
			return putAway(filepath.Join(parent, name))
		}
		return nil
	})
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

// dropUnowned puts away the kept folders of an earlier version that never got
// online and that this one does not have. Nobody wrote there, and a later version
// would take its files for data of the site.
func (x folderMaker) dropUnowned(ctx context.Context, db *inventory.Store, folders []site.Folder) error {
	if owned, err := db.OwnsFolders(x.site.ID); err != nil || owned {
		return err
	}
	list, err := db.Folders(x.site.ID)
	if err != nil {
		return err
	}
	stay := map[string]bool{}
	for _, f := range folders {
		stay[f.Name()] = f.Kept
	}
	for _, f := range list {
		stay[f.Name()] = stay[f.Name()] || f.Made
	}
	parent, err := x.host.siteStore(x.site, keptFolders)
	if err != nil {
		return err
	}
	dir, err := os.Open(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	return eachName(ctx, dir, func(name string) error {
		if stay[name] || strings.HasPrefix(name, ".") {
			return nil
		}
		return putAway(filepath.Join(parent, name))
	})
}

// fillKept puts the files that were sent in place of what an earlier version
// brought. That version is gone, so nothing has the old folder open. Killed
// between the two moves, the next start fills the folder again.
func (x folderMaker) fillKept(ctx context.Context, parent, dir string, f site.Folder, there bool) error {
	if err := sweepDrafts(ctx, parent); err != nil {
		return err
	}
	draft := filepath.Join(parent, unmade+uuid.NewString())
	if err := written(parent, func() error { return x.fill(ctx, draft, f) }); err != nil {
		return errors.Join(err, putAway(draft))
	}
	if there {
		if err := putAway(dir); err != nil {
			return errors.Join(err, putAway(draft))
		}
	}
	return errors.Join(os.Rename(draft, dir), syncFile(parent))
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
	return putFile(from, to, mode, func(dst, src *os.File) error {
		_, err := dst.ReadFrom(src)
		return err
	})
}

func putFile(from, to string, mode os.FileMode, fill func(dst, src *os.File) error) error {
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
	if err = fill(dst, src); err != nil {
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
		if int(st.Uid) == os.Geteuid() && (made || leftByStop(next, st)) {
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

// leftByStop finds a folder that addFolder made before it was stopped: still of
// root, and empty, because nobody else can write there. inspect.Child refuses a
// mount point. Anything else of root is not from Keelstead and stays as it is.
func leftByStop(dir *os.File, st unix.Stat_t) bool {
	if st.Mode&07777&^0755 != 0 {
		return false
	}
	_, err := dir.Readdirnames(1)
	return err == io.EOF
}
