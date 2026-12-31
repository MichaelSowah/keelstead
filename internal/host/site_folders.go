// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// nextTree returns the folders and the commands that create files for the next
// version of a site, as they are saved now. The saved commands of a site that was
// restored need their password first.
func nextTree(db *inventory.Store, s site.Site) (folders, commands string, err error) {
	if err = db.CanSaveFiles(s); err != nil {
		return "", "", folderRefusal(err)
	}
	list, err := db.Folders(s.ID)
	if err != nil {
		return "", "", err
	}
	set, err := db.Commands(s.ID)
	if err != nil {
		return "", "", err
	}
	if len(set.Files) > 0 && !set.Approved {
		return "", "", errUnapproved
	}
	return site.EncodeFolders(inventory.ListedFolders(list)), site.EncodeCommands(set.Files), nil
}

func folderSetting(f inventory.SiteFolder) management.WritableFolder {
	return management.NewFolder(f.Folder, f.LeaveOut)
}

func siteFolders(rows []management.WritableFolder) (list []inventory.SiteFolder) {
	for _, r := range rows {
		list = append(list, inventory.SiteFolder{Folder: site.Folder{Path: r.Path, Kept: r.Kind == management.KeptFolder}, LeaveOut: r.LeaveOut, Listed: true})
	}
	return
}

// checkFolders compares a new list with the version that is online. A later one
// can have other files, and its start checks them again.
func (m SiteManager) checkFolders(s site.Site, list []inventory.SiteFolder) (rows []management.FolderRow, err error) {
	var folders []site.Folder
	for _, f := range list {
		if err = site.ValidLeaveOut(f.LeaveOut); err != nil || !f.Kept && len(f.LeaveOut) > 0 {
			return nil, site.FoldersInvalid
		}
		folders = append(folders, f.Folder)
	}
	if err = s.Active.TakesFolders(folders); err != nil {
		return nil, err
	}
	files, err := m.activeFiles(s)
	if err != nil {
		return nil, err
	}
	for _, f := range folders {
		if slices.ContainsFunc(files.Entries, func(e tree.Entry) bool {
			return e.Kind != tree.Folder && (e.Path == f.Path || strings.HasPrefix(f.Path, e.Path+"/"))
		}) {
			return nil, site.FoldersFile
		}
	}
	return folderRows(s, files, list), nil
}

// activeFiles is the list of the version online, and empty if there is none.
func (m SiteManager) activeFiles(s site.Site) (tree.List, error) {
	if !s.Active.FromFiles() {
		return tree.List{}, nil
	}
	list, err := tree.Read(m.host.treeRoot(), s.Active.Tree.Files)
	if errors.Is(err, os.ErrNotExist) {
		return list, site.FilesMissing
	}
	return list, err
}

// folderRows are the folders as the page shows them, without their sizes.
func folderRows(s site.Site, files tree.List, list []inventory.SiteFolder) []management.FolderRow {
	now, _ := s.Active.WritableFolders()
	rows := []management.FolderRow{}
	for _, f := range list {
		row := management.FolderRow{WritableFolder: folderSetting(f), Used: slices.Contains(now, f.Folder)}
		if s.Active.FromFiles() {
			// An address that cannot be protected is public too. The next start
			// refuses it.
			root := s.Active.Served()
			addresses, err := files.Visitors(root, []string{f.Path})
			row.Public = err != nil || len(addresses) > 0 || strings.HasPrefix(f.Path, root+"/") || root == "."
		}
		rows = append(rows, row)
	}
	return rows
}

func (m SiteManager) foldersPlan(_ context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	if in.Folders == nil {
		return p, agent.Refusal("invalid")
	}
	if err := db.CanSaveFiles(s); err != nil {
		return p, folderRefusal(err)
	}
	if mode := s.WordPress.Mode; (mode == wordpress.Standard || mode == wordpress.Managed) && !hasFoldersOf(in.Folders, mode) {
		return p, agent.Refusal("managed_setting")
	}
	list := siteFolders(in.Folders)
	rows, err := m.checkFolders(s, list)
	if err != nil {
		return p, folderRefusal(err)
	}
	old, err := db.Folders(s.ID)
	if err != nil {
		return p, err
	}
	if err = inventory.FitsWaiting(s, old, list); err != nil {
		return p, folderRefusal(err)
	}
	p.Scope, p.Folders = s.EnvironmentName, rows
	for _, f := range old {
		if f.Kept && f.Made && !slices.ContainsFunc(list, func(n inventory.SiteFolder) bool { return n.Folder == f.Folder }) {
			p.Unused = append(p.Unused, management.UnusedFolder{Path: f.Path, Used: f.Listed})
		}
	}
	p.Plan = planHash("folders/v1", b.Server, b.Inventory, s.ID, s.Revision, s.Active.Tree.Files, old, in.Folders)
	return p, nil
}

func (m SiteManager) saveFolders(ctx context.Context, r agent.Request) error {
	return m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error {
		return db.SaveFolders(s, siteFolders(r.Selection.Folders))
	})
}

// folderFinder is the part of Docker that knows every mount on the server.
type folderFinder interface {
	Mounted(ctx context.Context, folder string) (bool, error)
}

// folderNeeded reports whether something can still need a kept folder: the list,
// a version that is online, waits or can come back, or any container that has it,
// such as a cron job or a worker that still ends.
func (m SiteManager) folderNeeded(ctx context.Context, db *inventory.Store, s site.Site, f inventory.SiteFolder) (bool, error) {
	if f.Listed {
		return true, nil
	}
	versions := []site.Candidate{s.Active}
	if s.Candidate.Open() {
		versions = append(versions, s.Candidate)
	}
	switch prior, err := previousRelease(db, s); {
	case err == nil:
		versions = append(versions, prior)
	case !errors.Is(err, errNoPrevious):
		return false, err
	}
	for _, c := range versions {
		if !c.FromFiles() {
			continue
		}
		list, err := c.WritableFolders()
		if err != nil {
			return false, err
		}
		if slices.Contains(list, f.Folder) {
			return true, nil
		}
	}
	d, err := m.connect()
	if err != nil {
		return false, err
	}
	defer d.Close()
	finder, ok := d.(folderFinder)
	if !ok {
		return false, errors.New("cannot see which containers use a folder")
	}
	return finder.Mounted(ctx, m.keptPath(s, f.Folder))
}

func (m SiteManager) keptPath(s site.Site, f site.Folder) string {
	return filepath.Join(m.host.sites, s.ApplicationID, s.ID, keptFolders, f.Name())
}

func (m SiteManager) deleteFolderPlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	f, err := m.unusedFolder(ctx, db, s, in.Path)
	if err != nil {
		return p, folderRefusal(err)
	}
	dir := m.keptPath(s, f.Folder)
	id := uploadEntry{}
	if dir, err := inspect.Open(dir); err == nil {
		id, _ = folderIdentity(dir)
		dir.Close()
	}
	p.Scope = s.EnvironmentName
	p.Unused = []management.UnusedFolder{{Path: f.Path, Bytes: measured(ctx, reviewBudget, dir)[0]}}
	// Not its content: a size is no promise.
	p.Plan = planHash("folder-delete/v1", b.Server, b.Inventory, s.ID, f.Path, id)
	return p, nil
}

func folderIdentity(f *os.File) (uploadEntry, error) {
	var st unix.Stat_t
	err := unix.Fstat(int(f.Fd()), &st)
	return uploadEntry{Dev: uint64(st.Dev), Inode: st.Ino}, err
}

// unusedFolder finds a kept folder whose data can go away.
func (m SiteManager) unusedFolder(ctx context.Context, db *inventory.Store, s site.Site, path string) (f inventory.SiteFolder, err error) {
	list, err := db.Folders(s.ID)
	if err != nil {
		return f, err
	}
	i := slices.IndexFunc(list, func(f inventory.SiteFolder) bool { return f.Path == path && f.Kept && f.Made })
	if i < 0 {
		return f, agent.Refusal("not_found")
	}
	needed, err := m.folderNeeded(ctx, db, s, list[i])
	if err == nil && needed {
		err = site.FoldersUsed
	}
	return list[i], err
}

// deleteFolder puts the data away and forgets it. The caller removes it once the
// lock is free, because that can take long. After a stop at any point the same
// deletion works again.
func (m SiteManager) deleteFolder(ctx context.Context, db *inventory.Store, r agent.Request) agent.Result {
	moved := false
	finish := func(res agent.Result) agent.Result {
		if db.FinishRequest(res.State, res.Info) != nil {
			return interrupted
		}
		return res
	}
	err := m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error {
		f, err := m.unusedFolder(ctx, db, s, r.Selection.Path)
		if err != nil {
			return folderRefusal(err)
		}
		free, err := m.holdFiles(ctx, holdFolder, s)
		if errors.Is(err, errFilesBusy) {
			return agent.Refusal("files_busy")
		} else if err != nil {
			return err
		}
		defer free()
		dir := m.keptPath(s, f.Folder)
		if err = putAway(dir); err != nil {
			return err
		}
		moved = true
		if err = syncFile(filepath.Dir(dir)); err != nil {
			return err
		}
		return db.ForgetFolder(s, f.Path)
	})
	if err != nil {
		if !moved {
			return finish(deploymentRefusal(err))
		}
		return interrupted // The data is out of the site's way. Do not guess.
	}
	return finish(agent.Result{State: agent.Success, Info: "complete"})
}

const (
	reviewBudget = 1500 * time.Millisecond
	// measureDepth keeps a site from using up the open files of the agent.
	measureDepth = 128
	// measureNames is for its memory: files with several names count once.
	measureNames = 100_000
)

// measured returns the size of each folder, all within one time limit. Nil means
// that nobody knows it, as for an empty name.
func measured(ctx context.Context, limit time.Duration, folders ...string) []*int64 {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out := make([]*int64, len(folders))
	for i, name := range folders {
		if name == "" {
			continue
		}
		if n, err := folderBytes(ctx, name); err == nil {
			out[i] = &n
		}
	}
	return out
}

// folderBytes sums the files of a folder that a site can change at the same time.
// Every step is taken from an open folder, so no link leads it elsewhere.
func folderBytes(ctx context.Context, name string) (int64, error) {
	if _, err := os.Lstat(name); errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	dir, err := inspect.Open(name)
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	return bytesBelow(ctx, dir, 0, map[uint64]bool{})
}

func bytesBelow(ctx context.Context, dir *os.File, depth int, seen map[uint64]bool) (total int64, err error) {
	if depth > measureDepth {
		return 0, errors.New("too many folders inside each other")
	}
	err = eachName(ctx, dir, func(name string) error {
		var st unix.Stat_t
		if unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return nil // It is gone.
		}
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFREG:
			if st.Nlink > 1 {
				if seen[st.Ino] {
					return nil
				}
				if len(seen) == measureNames {
					return errors.New("too many files with several names")
				}
				seen[st.Ino] = true
			}
			total += int64(st.Blocks) * 512
		case unix.S_IFDIR:
			next, err := inspect.Child(dir, name)
			if err != nil {
				return nil // The site moved it in this moment.
			}
			defer next.Close()
			n, err := bytesBelow(ctx, next, depth+1, seen)
			total += n
			return err
		}
		return nil
	})
	return total, err
}

// ManagementFolders reads the writable folders of a site with their sizes.
func (m SiteManager) ManagementFolders(ctx context.Context, id string) (out management.FolderState, err error) {
	out.Folders, out.Unused = []management.FolderRow{}, []management.UnusedFolder{}
	var list []inventory.SiteFolder
	var s site.Site
	err = m.deploymentRead(ctx, id, func(db *inventory.Store, found site.Site) error {
		s = found
		if !s.Container() {
			return agent.Refusal("invalid")
		}
		var e error
		if e = db.CanSaveFiles(s); e != nil {
			var code site.FilesError
			if !errors.As(e, &code) {
				return e
			}
			out.Reason, e = string(code), nil
			if code.Upgrade() {
				out.Upgrade, e = db.NextStep()
			}
			return e
		}
		out.Root = s.Active.Folder
		if list, e = db.Folders(s.ID); e != nil {
			return e
		}
		for _, f := range list {
			if f.Kept && f.Made && !f.Listed {
				// Docker is asked when somebody wants to delete it.
				now, _ := s.Active.WritableFolders()
				out.Unused = append(out.Unused, management.UnusedFolder{Path: f.Path, Used: slices.Contains(now, f.Folder)})
			}
		}
		return nil
	})
	if err != nil || out.Reason != "" {
		return
	}
	files, err := m.activeFiles(s)
	if err != nil && !errors.Is(err, site.FilesMissing) {
		return out, err
	}
	list = slices.DeleteFunc(list, func(f inventory.SiteFolder) bool { return !f.Listed })
	out.Folders = folderRows(s, files, list)
	var places []string
	for _, f := range list {
		if f.Kept {
			places = append(places, m.keptPath(s, f.Folder))
		} else if key := s.Active.Tree.Key; key == "" {
			places = append(places, "") // Restored, or no version yet.
		} else {
			places = append(places, filepath.Join(m.host.sites, s.ApplicationID, s.ID, madeFolders, key, f.Name()))
		}
	}
	for _, f := range out.Unused {
		places = append(places, m.keptPath(s, site.Folder{Path: f.Path, Kept: true}))
	}
	sizes := measured(ctx, measureBudget, places...)
	for i := range out.Folders {
		out.Folders[i].Bytes = sizes[i]
	}
	for i := range out.Unused {
		out.Unused[i].Bytes = sizes[len(out.Folders)+i]
	}
	return out, nil
}
