// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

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

type uploadRoots struct {
	source, stage, parent *os.File
	production            site.Site
	from, to              uploadEntry
}

func (r *uploadRoots) close() {
	for _, f := range []*os.File{r.source, r.stage, r.parent} {
		if f != nil {
			f.Close()
		}
	}
}

func (l layout) uploadHandles(s site.Site) (*os.File, *os.File, error) {
	if _, e := l.uploadDir(s, false, uploadUID); e != nil {
		return nil, nil, e
	}
	f, e := inspect.Open(l.sites)
	if e != nil {
		return nil, nil, e
	}
	for _, part := range []string{s.ApplicationID, s.ID} {
		next, err := inspect.Child(f, part)
		f.Close()
		if err != nil {
			return nil, nil, err
		}
		f = next
	}
	uploads, e := inspect.Child(f, "uploads")
	if e != nil {
		f.Close()
		return nil, nil, e
	}
	return f, uploads, nil
}
func (m SiteManager) uploadReview(ctx context.Context, db *inventory.Store, st site.Site, b agent.Binding, p *management.DeploymentPlan) (r uploadRoots, err error) {
	defer func() {
		if err != nil {
			r.close()
		}
	}()
	prod, pair, e := stagePair(ctx, db, st, "stage-retire")
	if e != nil || !st.Container() || !prod.Uploads || !st.Uploads || st.Revision != 0 || st.Active.ID != "" || !db.UnusedStage(ctx, st.ID) || st.Candidate.Open() || st.Stopped || prod.Candidate.Open() || !prod.Stopped || registrationReady(db) != nil {
		return r, agent.Refusal("unavailable")
	}
	if b.Source == nil || pair.Production != b.Source.Production || pair.Baseline != b.Source.Baseline || prod.Revision != b.Source.ProductionRevision {
		return r, agent.Refusal("stale_plan")
	}
	r.production = prod
	parent, source, e := m.host.uploadHandles(prod)
	if e != nil {
		return r, agent.Refusal("storage")
	}
	parent.Close()
	r.source = source
	r.parent, r.stage, e = m.host.uploadHandles(st)
	if e != nil {
		return r, agent.Refusal("storage")
	}
	r.from, e = uploadStat(r.source)
	if e != nil {
		return r, agent.Refusal("storage")
	}
	r.to, e = uploadStat(r.stage)
	if e != nil || r.from.Dev == r.to.Dev && r.from.Inode == r.to.Inode {
		return r, agent.Refusal("storage")
	}
	if _, e = r.stage.Readdirnames(1); e != io.EOF {
		return r, agent.Refusal("storage")
	}
	if e = checkUploadWriters(ctx, prod.ID, st.ID, prod.Active.ContainerID, r.source.Name(), r.stage.Name()); e != nil {
		return r, agent.Refusal("unavailable")
	}
	p.StageDomain, p.StageRevision, p.Baseline, p.Protected = prod.Domain, prod.Revision, pair.Baseline, true
	p.Plan = planHash("upload/v1", b.Server, b.Inventory, pair, st.Config, prod.Config, r.from, r.to)
	return r, nil
}

// Only remove a private, identity-checked tree. Never descend into mounts.
func eraseUpload(dir *os.File, depth int) error {
	if depth > uploadDepth+1 {
		return errUpload
	}
	if _, e := dir.Seek(0, 0); e != nil {
		return e
	}
	names, e := dir.Readdirnames(uploadCount + 2)
	if e != nil && e != io.EOF || len(names) > uploadCount+1 {
		return errUpload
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
	return nil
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

func (m SiteManager) uploadRequest(parent context.Context, db *inventory.Store, j agent.Job, r agent.Request) agent.Result {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 30*time.Minute)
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
	var p management.DeploymentPlan
	roots, e := m.uploadReview(ctx, db, stage, j.Binding, &p)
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
	uploadCheckpoint("copy")
	first, e := treePass(ctx, roots.source, scratch)
	uploadCheckpoint("verify")
	if errors.Is(e, backup.ErrSpace) {
		failed.Info = "storage"
	}
	if e != nil || first[""] != roots.from || verifyUpload(ctx, roots.source, scratch, first) != nil {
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
	end, e := m.uploadReview(ctx, db, fresh, j.Binding, &p)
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
	fd := int(end.parent.Fd())
	uploadCheckpoint("publish")
	if !watch.unchanged() || unix.Renameat(fd, name, fd, "uploads") != nil {
		return abort()
	}
	uploadCheckpoint("published")
	if end.parent.Sync() != nil {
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
		parent, live, e := m.host.uploadHandles(st)
		if e != nil {
			return e
		}
		defer parent.Close()
		defer live.Close()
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
			if tree.name(j.ID) != name || tree.matches(live) {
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
