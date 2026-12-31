// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"golang.org/x/sys/unix"
)

const copyAction = "stage-copy-uploads"

var uploadCheckpoint = func(string) {}
var checkUploadWriters = engine.UploadsIdle

// uploadRoots are the open folders of one copy. The new tree goes from parent,
// the closed folder of the staging site, to its name in place. For the uploads
// that is the same folder, and stage is the empty tree that it replaces. For a
// kept folder there is none, and folder and leaveOut are its settings.
type uploadRoots struct {
	source, stage, parent, place *os.File
	production                   site.Site
	from, to                     uploadEntry
	name, folder                 string
	leaveOut                     []string
}

func (r *uploadRoots) close() {
	for _, f := range []*os.File{r.source, r.stage, r.parent, r.place} {
		if f != nil {
			f.Close()
		}
	}
}

// siteHandle opens a folder below the closed one of a site, without a link.
func (l layout) siteHandle(s site.Site, parts ...string) (*os.File, error) {
	f, e := inspect.Open(l.sites)
	if e != nil {
		return nil, e
	}
	for _, part := range append([]string{s.ApplicationID, s.ID}, parts...) {
		next, err := inspect.Child(f, part)
		f.Close()
		if err != nil {
			return nil, err
		}
		f = next
	}
	return f, nil
}

func (l layout) uploadHandles(s site.Site) (*os.File, *os.File, error) {
	if _, e := l.uploadDir(s, false, uploadUID); e != nil {
		return nil, nil, e
	}
	f, e := l.siteHandle(s)
	if e != nil {
		return nil, nil, e
	}
	uploads, e := inspect.Child(f, "uploads")
	if e != nil {
		f.Close()
		return nil, nil, e
	}
	return f, uploads, nil
}

// uploadReview checks and opens what a copy needs: the uploads, or with a path
// one kept folder. With look it says of that folder whether a copy would work,
// also while production still runs, so that nobody stops it for nothing.
func (m SiteManager) uploadReview(ctx context.Context, db *inventory.Store, st site.Site, b agent.Binding, p *management.DeploymentPlan, path string, look bool) (r uploadRoots, err error) {
	look = look && path != ""
	defer func() {
		if err != nil {
			r.close()
		}
	}()
	prod, pair, e := stagePair(ctx, db, st, "stage-retire")
	if e != nil || !st.Container() || path == "" && (!prod.Uploads || !st.Uploads) || st.Revision != 0 || st.Active.ID != "" || !db.UnusedStage(ctx, st.ID) || st.Candidate.Open() || st.Stopped || prod.Candidate.Open() || !prod.Stopped && !look || registrationReady(db) != nil {
		return r, agent.Refusal("unavailable")
	}
	if b.Source == nil || pair.Production != b.Source.Production || pair.Baseline != b.Source.Baseline || prod.Revision != b.Source.ProductionRevision {
		return r, agent.Refusal("stale_plan")
	}
	r.production = prod
	if path != "" {
		if e = m.openKeptFolders(db, st, path, &r); e != nil {
			return r, e
		}
	} else {
		parent, source, e := m.host.uploadHandles(prod)
		if e != nil {
			return r, agent.Refusal("storage")
		}
		parent.Close()
		r.source, r.name = source, "uploads"
		if r.parent, r.stage, e = m.host.uploadHandles(st); e != nil {
			return r, agent.Refusal("storage")
		}
		r.to, e = uploadStat(r.stage)
		if e != nil {
			return r, agent.Refusal("storage")
		}
		if _, e = r.stage.Readdirnames(1); e != io.EOF {
			return r, agent.Refusal("storage")
		}
		if r.place, e = m.host.siteHandle(st); e != nil {
			return r, agent.Refusal("storage")
		}
	}
	r.from, e = uploadStat(r.source)
	if e != nil || r.from.Dev == r.to.Dev && r.from.Inode == r.to.Inode {
		return r, agent.Refusal("storage")
	}
	if !prod.Stopped {
		// Nobody can copy yet.
	} else if e = checkUploadWriters(ctx, prod.ID, st.ID, prod.Active.ContainerID, r.source.Name(), filepath.Join(r.place.Name(), r.name)); e != nil {
		return r, agent.Refusal("unavailable")
	}
	p.StageDomain, p.StageRevision, p.Baseline = prod.Domain, prod.Revision, pair.Baseline
	if path == "" {
		p.Plan = planHash("upload/v1", b.Server, b.Inventory, pair, st.Config, prod.Config, r.from, r.to)
		return r, nil
	}
	p.Folders = []management.FolderRow{{WritableFolder: management.WritableFolder{Path: path, Kind: management.KeptFolder, LeaveOut: r.leaveOut}, Used: true}}
	p.Plan = planHash("kept/v1", b.Server, b.Inventory, pair, st.Config, prod.Config, r.from, path, r.leaveOut)
	if look {
		found, e := reviewCopy(ctx, keptLimits, r.source, r.parent.Name(), r.leaveOut)
		if e != nil {
			return r, agent.Refusal("storage")
		}
		if found.Refusal == "" && !prod.Stopped {
			found.Refusal = string(site.FoldersRunning)
		}
		p.Copy = &found
	}
	return r, nil
}

// openKeptFolders does so for one kept folder. The staging copy must have it on
// its list, and no data for it yet.
func (m SiteManager) openKeptFolders(db *inventory.Store, st site.Site, path string, r *uploadRoots) error {
	kept := func(s site.Site) (f inventory.SiteFolder, err error) {
		list, err := db.Folders(s.ID)
		i := slices.IndexFunc(list, func(f inventory.SiteFolder) bool { return f.Path == path && f.Kept && f.Listed })
		if err == nil && i < 0 {
			err = agent.Refusal("unavailable")
		} else if err == nil {
			f = list[i]
		}
		return
	}
	live, e := kept(r.production)
	if e != nil {
		return e
	}
	empty, e := kept(st)
	if e != nil {
		return e
	}
	if !r.production.Active.HasContents() || !live.Made || empty.Made {
		return agent.Refusal("unavailable")
	}
	const storage = agent.Refusal("storage")
	r.folder, r.leaveOut, r.name = path, live.LeaveOut, live.Name()
	if _, e = m.host.siteStore(st, keptFolders); e != nil {
		return storage
	}
	if r.source, e = m.host.siteHandle(r.production, keptFolders, r.name); e != nil {
		return storage
	}
	if r.parent, e = m.host.siteHandle(st); e != nil {
		return storage
	}
	if r.place, e = m.host.siteHandle(st, keptFolders); e != nil {
		return storage
	}
	return nil
}

// makeRoom moves away what a copy left that stopped before its record. No version
// ever ran in this staging site, so it is nobody's data. removeAway removes it.
func (r *uploadRoots) makeRoom() error {
	if r.folder == "" {
		return nil
	}
	fd := int(r.place.Fd())
	err := unix.Renameat(fd, r.name, fd, away+uuid.NewString())
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}

// Only remove a private, identity-checked tree. Never descend into mounts.
func eraseUpload(dir *os.File, depth int) error {
	if depth > uploadDepth+1 {
		return errUpload
	}
	for {
		// What was read is removed, so every part starts at the beginning.
		if _, e := dir.Seek(0, 0); e != nil {
			return e
		}
		names, e := dir.Readdirnames(readNames)
		if len(names) == 0 {
			if e == io.EOF {
				return nil
			}
			return errors.Join(errUpload, e)
		}
		for _, name := range names {
			f, err := inspect.Child(dir, name)
			if err != nil {
				return err
			}
			st, err := checkedUploadStat(f, true)
			flags := 0
			if err == nil && st.Mode&unix.S_IFMT == unix.S_IFDIR {
				flags = unix.AT_REMOVEDIR
				err = eraseUpload(f, depth+1)
			}
			f.Close()
			if err != nil {
				return err
			}
			if err = unix.Unlinkat(int(dir.Fd()), name, flags); err != nil {
				return err
			}
		}
	}
}

func (t privateTree) name(id string) string {
	return fmt.Sprintf(".upload-%s-%x-%x", id, t.Dev, t.Inode)
}

type privateTree struct{ Dev, Inode uint64 }

func (t privateTree) matches(f *os.File) bool {
	st, e := uploadStat(f)
	return e == nil && st.Dev == t.Dev && st.Inode == t.Inode && st.Mode == unix.S_IFDIR|0700
}
func (t privateTree) clean(parent *os.File, name string) error {
	d, e := inspect.Child(parent, name)
	if e != nil {
		return e
	}
	defer d.Close()
	if !t.matches(d) {
		return errUpload
	}
	if e = eraseUpload(d, 0); e != nil {
		return e
	}
	if e = unix.Unlinkat(int(parent.Fd()), name, unix.AT_REMOVEDIR); e != nil {
		return e
	}
	return parent.Sync()
}

// holdPair keeps the files of a staging copy and of its production as they are.
func (m SiteManager) holdPair(ctx context.Context, db *inventory.Store, stage site.Site) (func(), error) {
	prod, _, err := stagePair(ctx, db, stage, "stage-retire")
	if err != nil {
		return nil, err
	}
	return m.holdFiles(ctx, holdStaging, prod, stage)
}

func (m SiteManager) uploadRequest(parent context.Context, db *inventory.Store, j agent.Job, r agent.Request) agent.Result {
	path, limits := "", uploadLimits
	if r.Selection != nil && r.Selection.Path != "" {
		path, limits = r.Selection.Path, keptLimits
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), limits.time)
	defer cancel()
	guard := ctx.Value(captureKey{}).(*captureOwner).guard
	failed := agent.Result{State: agent.Failed, Info: "unavailable"}
	finish := func(res agent.Result) agent.Result {
		if guard.writer == nil {
			guard.writer, _ = gateLock(context.Background(), m.host.data)
			if guard.writer == nil {
				return interrupted
			}
		}
		if db.FinishRequest(res.State, res.Info) != nil {
			return interrupted
		}
		return res
	}
	stage, e := db.ActiveEnvironment(ctx, j.Environment)
	if e != nil {
		return finish(failed)
	}
	free, e := m.holdPair(ctx, db, stage)
	if errors.Is(e, errFilesBusy) {
		return finish(agent.Result{State: agent.Failed, Info: "files_busy"})
	} else if e != nil {
		return finish(failed)
	}
	defer free()
	var p management.DeploymentPlan
	roots, e := m.uploadReview(ctx, db, stage, j.Binding, &p, path, false)
	if e != nil {
		return finish(failed)
	}
	defer roots.close()
	if p.Plan != r.PlanDigest || !backup.ValidID(r.ID) {
		return finish(failed)
	}
	dir := int(roots.parent.Fd())
	name := ".upload-" + r.ID
	if backup.CheckSpace(ctx, backup.SpaceNeed{Path: roots.parent.Name(), Bytes: 8192}) != nil || unix.Mkdirat(dir, name, 0700) != nil {
		return finish(agent.Result{State: agent.Failed, Info: "storage"})
	}
	scratch, e := inspect.Child(roots.parent, name)
	if e != nil {
		return finish(interrupted)
	}
	defer scratch.Close()
	if scratch.Chown(uploadUID, uploadUID) != nil {
		return finish(interrupted)
	}
	st, e := uploadStat(scratch)
	if e != nil {
		return finish(interrupted)
	}
	tree := privateTree{st.Dev, st.Inode}
	// The job and inode identify scratch without a new journal or ticket field.
	owned := tree.name(r.ID)
	if unix.Renameat(dir, name, dir, owned) != nil {
		return finish(interrupted)
	}
	name = owned
	scratch, e = inspect.Child(roots.parent, name)
	if e != nil {
		return finish(interrupted)
	}
	defer scratch.Close()
	if !tree.matches(scratch) {
		return finish(interrupted)
	}
	if roots.parent.Sync() != nil {
		return finish(interrupted)
	}

	abort := func() agent.Result {
		// The two-site work ticket outlives cleanup. Never sweep a full
		// scratch tree under the writer, even after a late publication veto.
		if guard.writer != nil && strings.HasSuffix(guard.path, ".work") {
			err := guard.writer.Close()
			guard.writer = nil
			if err != nil {
				return finish(interrupted)
			}
		}
		if tree.clean(roots.parent, name) != nil {
			return finish(interrupted)
		}
		return finish(failed)
	}
	if guard.handoff(ctx, []site.Site{stage, roots.production}, ".work") != nil {
		return abort()
	}
	watch, e := watchUploads()
	if e != nil {
		return abort()
	}
	defer watch.close()
	ctx = context.WithValue(ctx, watchKey{}, watch)
	if path != "" {
		// Production is stopped, so what is wrong comes out before a long copy.
		if _, e = limits.check(ctx, roots.source, roots.parent.Name(), roots.leaveOut); e != nil {
			failed.Info = copyFailure(e)
			return abort()
		}
	}
	uploadCheckpoint("copy")
	first, e := limits.copyTree(ctx, roots.source, scratch, roots.leaveOut)
	uploadCheckpoint("verify")
	if e == nil && first[""] != roots.from {
		e = refuseCopy(site.FoldersChanged, "")
	}
	if e == nil {
		e = limits.verify(ctx, roots.source, scratch, first, roots.leaveOut)
	}
	if path != "" {
		failed.Info = copyFailure(e)
	} else if errors.Is(e, backup.ErrSpace) {
		failed.Info = "storage"
	}
	if e != nil {
		return abort()
	}
	guard.writer, e = gateLock(ctx, m.host.data)
	if e != nil {
		return abort()
	}
	fresh, e := db.ActiveEnvironment(ctx, stage.ID)
	if e != nil {
		return abort()
	}
	end, e := m.uploadReview(ctx, db, fresh, j.Binding, &p, path, false)
	if e != nil {
		return abort()
	}
	defer end.close()
	check, e := inspect.Child(end.parent, name)
	if e != nil {
		return abort()
	}
	defer check.Close()
	if p.Plan != r.PlanDigest || !tree.matches(check) || backup.CheckSpace(ctx, backup.SpaceNeed{Path: end.parent.Name()}) != nil || ctx.Err() != nil {
		return abort()
	}
	uploadCheckpoint("publish")
	if !watch.unchanged() {
		if path != "" {
			failed.Info = string(site.FoldersChanged)
		}
		return abort()
	}
	if end.makeRoom() != nil || unix.Renameat(int(end.parent.Fd()), name, int(end.place.Fd()), end.name) != nil {
		return abort()
	}
	uploadCheckpoint("published")
	if errors.Join(end.place.Sync(), end.parent.Sync()) != nil {
		return finish(interrupted)
	}
	// Without this record the first version would put its own files in place.
	if path != "" && db.RecordKeptFolder(stage.ID, path) != nil {
		return finish(interrupted)
	}
	return finish(agent.Result{State: agent.Success, Info: "complete"})
}

// A locked two-site ticket survives the copy. After a crash leave the
// reservation visible until the matching job has inspected its scratch.
// Never infer success from a directory name, or remove the published tree.
func (m SiteManager) recoverUpload(j agent.Job) error {
	if j.Source == nil || !backup.ValidID(j.ID) {
		return errUpload
	}
	dir := filepath.Join(m.host.data, ".admission")
	gate, e := gateLock(context.Background(), dir)
	if e != nil {
		return e
	}
	tickets, e := liveTickets(dir)
	gate.Close()
	if e != nil {
		return e
	}
	for _, t := range tickets {
		if !t.working || t.scope.Request != j.ID {
			continue
		}
		if len(t.scope.IDs) != 2 || t.scope.IDs[0] != j.Environment || t.scope.IDs[1] != j.Source.Production {
			return errUpload
		}
		path := filepath.Join(dir, t.name)
		f, e := lock(path)
		if e != nil {
			return e
		}
		defer f.Close()
		st := site.Site{ID: j.Environment, ApplicationID: j.Source.Production, EnvironmentName: "staging"}
		parent, e := m.host.siteHandle(st)
		if e != nil {
			return e
		}
		defer parent.Close()
		names, e := parent.Readdirnames(128)
		if (e != nil && e != io.EOF) || len(names) == 128 {
			return errUpload
		}
		for _, name := range names {
			if !strings.HasPrefix(name, ".upload-"+j.ID+"-") {
				continue
			}
			dir, e := inspect.Child(parent, name)
			if e != nil {
				return e
			}
			stat, e := uploadStat(dir)
			dir.Close()
			if e != nil {
				return e
			}
			tree := privateTree{stat.Dev, stat.Inode}
			if tree.name(j.ID) != name {
				return errUpload
			}
			if e = tree.clean(parent, name); e != nil {
				return e
			}
		}
		return os.Remove(path)
	}
	return nil
}
