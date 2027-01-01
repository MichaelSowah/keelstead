// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
	"github.com/keelstead/keelstead/internal/tree"
)

// The working copy of a static site is where its files can be changed, on the
// page Files and with SFTP. Visitors see nothing of it. Publishing goes through
// a check and a review like a ZIP and makes a new version, so going back always
// brings exactly what was online.
//
//	<site>/working/copy/files      belongs to the site
//	<site>/working/copy/base.json  the version it began with
//
// The copy is replaced as one folder, so a stop leaves either a complete copy or
// none. No backup has it.
const (
	workingFolder = "working"
	workingCopy   = "copy"
	workingFiles  = "files"
	workingBase   = "base.json"
	// workingHome is what an SFTP account and the page call it.
	workingHome = "/site"
	// editedName stands where a version shows the name of its ZIP.
	editedName = "Edited files"
	// checksKept is more than a site has checks that can still be deployed.
	checksKept = 4
)

// compareTime is the longest that reading the whole copy may take.
var compareTime = 5 * time.Minute

var errSlowCopy = errors.New("comparing the working copy was stopped")

// workingRecord says which version the copy began with. Start is the digest of
// the copy before anybody changed it. It is empty if those files could not be
// published again as they are.
type workingRecord struct {
	Release  string `json:"release"`
	Revision int64  `json:"revision"`
	Start    string `json:"start"`
	// Checked are the digests of the checks since then. A version online with one
	// of them came from here, also if somebody has gone on since. That counts once:
	// going back to it later is a change from elsewhere.
	Checked []string `json:"checked,omitempty"`
}

// from reports that the version online came from this copy, and what the copy
// began with from then on.
func (r workingRecord) from(s site.Site) (workingRecord, bool) {
	if r.Release == s.Active.Digest || !slices.Contains(r.Checked, s.Active.Digest) {
		return r, false
	}
	return workingRecord{Release: s.Active.Digest, Revision: s.Revision, Start: s.Active.Digest}, true
}

// leftWork reports files that publishing leaves out and that somebody may still
// need. The files that file managers drop everywhere are not among them.
func leftWork(files static.Manifest) bool {
	return slices.ContainsFunc(files.LeftOut(), func(path string) bool {
		name := filepath.Base(path)
		return files.LeftFolder(path) || name != ".DS_Store" && !strings.HasPrefix(name, "._") && !strings.EqualFold(name, "thumbs.db")
	})
}

// canWork reports a site that has a working copy as soon as somebody wants one.
// A staging copy gets its files from the production site.
func canWork(s site.Site) bool {
	return s.Type == "static" && s.EnvironmentName != "staging" && s.Revision > 0 && s.Active.Digest != ""
}

func workingReady(db *inventory.Store, s site.Site) error {
	switch ready, err := db.StaticFilesReady(); {
	case err != nil:
		return err
	case !ready:
		return agent.Refusal("upgrade_needed")
	case s.Revision == 0:
		return agent.Refusal("deployment_required")
	case !canWork(s):
		return agent.Refusal("invalid")
	}
	return nil
}

func (l layout) openWorking(s site.Site) (*os.File, error) {
	return l.siteHandle(s, workingFolder, workingCopy, workingFiles)
}

func (l layout) hasWorking(s site.Site) (bool, error) {
	if !canWork(s) {
		return false, nil
	}
	f, err := l.openWorking(s)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, f.Close()
}

func (l layout) workingRecord(s site.Site) (r workingRecord, err error) {
	dir, err := l.siteHandle(s, workingFolder, workingCopy)
	if err != nil {
		return r, err
	}
	defer dir.Close()
	f, err := inspect.Child(dir, workingBase)
	if err != nil {
		return r, err
	}
	defer f.Close()
	raw, err := inspect.ReadFile(f, 4<<10)
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(raw, &r)
}

// startWorking makes the copy unless it is there.
func (m SiteManager) startWorking(ctx context.Context, s site.Site) error {
	if there, err := m.host.hasWorking(s); err != nil || there {
		return err
	}
	done, err := m.holdFiles(ctx, holdFolder, s)
	if err != nil {
		return err
	}
	defer done()
	if there, err := m.host.hasWorking(s); err != nil || there {
		return err
	}
	// followOnce takes this folder for a sign that there was a copy.
	f, err := m.host.siteHandle(s, workingFolder)
	if err == nil {
		f.Close()
		return m.newWorking(ctx, s)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = m.newWorking(ctx, s); err != nil {
		if parent, e := m.host.siteStore(s, workingFolder); e == nil {
			_ = os.RemoveAll(parent) // Nobody else has reached it yet.
		}
	}
	return err
}

// newWorking puts the files of the version online in place of the copy. The
// caller holds the files of the site.
func (m SiteManager) newWorking(ctx context.Context, s site.Site) error {
	l := m.host
	parent, err := l.siteStore(s, workingFolder)
	if err != nil {
		return err
	}
	if err = sweepDrafts(ctx, parent); err != nil {
		return err
	}
	online, err := static.Read(l.publicRoot(), s.ID, s.Active.Digest)
	if err != nil {
		return err
	}
	if err = roomFor(ctx, parent, online.Bytes+int64(len(online.Files))*fileCost); err != nil {
		return checkRefusal(err)
	}
	release, err := static.Directory(l.publicRoot(), s.ID, s.Active.Digest)
	if err != nil {
		return err
	}
	draft := filepath.Join(parent, unmade+uuid.NewString())
	err = written(parent, func() error {
		return fillWorking(ctx, filepath.Join(release, "public"), draft, s)
	})
	if err != nil {
		return errors.Join(err, putAway(draft))
	}
	now := filepath.Join(parent, workingCopy)
	if err = putAway(now); err != nil {
		return errors.Join(err, putAway(draft))
	}
	return errors.Join(os.Rename(draft, now), syncFile(parent))
}

// fillWorking copies a release. Nobody else reaches the draft yet, because its
// parent belongs to root.
func fillWorking(ctx context.Context, release, draft string, s site.Site) error {
	files := filepath.Join(draft, workingFiles)
	if err := errors.Join(os.Mkdir(draft, 0700), os.Mkdir(files, 0700)); err != nil {
		return err
	}
	src, err := inspect.Open(release)
	if err != nil {
		return err
	}
	defer src.Close()
	made := map[string]bool{".": true}
	var folder func(string) error
	folder = func(name string) error {
		if made[name] {
			return nil
		}
		if err := folder(filepath.Dir(name)); err != nil {
			return err
		}
		made[name] = true
		at := filepath.Join(files, name)
		return errors.Join(os.Mkdir(at, 0750), os.Lchown(at, siteUser, siteGroup))
	}
	copied, err := static.Walk(ctx, src, staticRule(s.Active), func(name string, _ int64, src io.Reader) error {
		if err := folder(filepath.Dir(name)); err != nil {
			return err
		}
		at := filepath.Join(files, name)
		out, err := os.OpenFile(at, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0640)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, src)
		return errors.Join(err, out.Chown(siteUser, siteGroup), out.Close())
	})
	if err != nil {
		return err
	}
	if copied.Digest() != s.Active.Digest {
		return errors.New("the files of the version online do not match their record")
	}
	r := workingRecord{Release: s.Active.Digest, Revision: s.Revision}
	dir, err := inspect.Open(files)
	if err != nil {
		return err
	}
	defer dir.Close()
	// Files from the terminal can have some that the page and SFTP cannot publish.
	if start, err := static.Walk(ctx, dir, site.UploadRule, nil); err == nil {
		r.Start = start.Digest()
	} else if ctx.Err() != nil {
		return err
	}
	return errors.Join(r.save(draft), os.Lchown(files, siteUser, siteGroup))
}

func (r workingRecord) save(dir string) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return publishWith(filepath.Join(dir, workingBase), func(tmp string) error { return os.WriteFile(tmp, raw, 0600) }, os.Rename)
}

// workingNow compares the copy with the version online. The caller keeps others
// from replacing the copy meanwhile.
func (m SiteManager) workingNow(ctx context.Context, s site.Site) (out management.WorkingCopy, err error) {
	out.State, out.Online = management.WorkingNone, s.Revision
	r, err := m.host.workingRecord(s)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	} else if err != nil {
		return out, err
	}
	dir, err := m.host.openWorking(s)
	if err != nil {
		return out, err
	}
	defer dir.Close()
	if next, ours := r.from(s); ours {
		if err = next.save(filepath.Dir(dir.Name())); err != nil {
			return out, err
		}
		r = next
	}
	out.Revision = r.Revision
	ctx, cancel := context.WithTimeout(ctx, compareTime)
	defer cancel()
	files, err := static.Walk(ctx, dir, site.UploadRule, nil)
	var bad *static.Refused
	switch {
	case ctx.Err() != nil:
		return out, errors.Join(checkRefusal(ctx.Err()), errSlowCopy)
	case errors.As(err, &bad):
		out.Entry = shownName(bad.Path)
	case err != nil: // Somebody writes right now.
	case files.Digest() == s.Active.Digest, files.Digest() == r.Start && r.Release == s.Active.Digest:
		out.State, out.Revision = management.WorkingSame, s.Revision
		if r.Release != s.Active.Digest {
			// The same files came from elsewhere. From here on the copy began with them.
			next := workingRecord{Release: s.Active.Digest, Revision: s.Revision, Start: files.Digest()}
			return out, next.save(filepath.Dir(dir.Name()))
		}
		return out, nil
	case files.Digest() == r.Start && !leftWork(files):
		out.State = management.WorkingBehind
		return out, nil
	}
	out.State = management.WorkingChanged
	if r.Release != s.Active.Digest {
		out.State = management.WorkingOutdated
	}
	return out, nil
}

// followWorking brings a copy without unpublished changes to the version online. A copy
// with changes stays as it is, however many versions come.
func (m SiteManager) followWorking(ctx context.Context, s site.Site) (management.WorkingCopy, error) {
	free, err := m.shareFiles(s)
	if err != nil {
		return management.WorkingCopy{}, err
	}
	now, err := m.workingNow(ctx, s)
	free()
	if err != nil || now.State != management.WorkingBehind {
		return now, err
	}
	done, err := m.holdFiles(ctx, holdFolder, s)
	if err != nil {
		return now, err
	}
	defer done()
	// The accounts are out now, but one could have written until then.
	if now, err = m.workingNow(ctx, s); err != nil || now.State != management.WorkingBehind {
		return now, err
	}
	if err = m.newWorking(ctx, s); err != nil {
		return now, err
	}
	return m.workingNow(ctx, s)
}

// followOnce looks at a copy one time for each version online, because it reads
// all of its files.
func (m SiteManager) followOnce(ctx context.Context, s site.Site) {
	r, err := m.host.workingRecord(s)
	d := m.disks()
	d.mu.Lock()
	seen := d.followed[s.ID] == s.Active.Digest
	d.mu.Unlock()
	if errors.Is(err, os.ErrNotExist) {
		// A stop between two renames left none. Its folder says that there was one.
		if f, err := m.host.siteHandle(s, workingFolder); err == nil {
			f.Close()
			_ = m.startWorking(ctx, s) // The next round tries again.
		}
		return
	}
	if err != nil || seen || r.Release == s.Active.Digest {
		return
	}
	if _, err = m.followWorking(ctx, s); err != nil && (ctx.Err() != nil || !errors.Is(err, errSlowCopy)) {
		return // The next round tries again.
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.followed == nil {
		d.followed = map[string]string{}
	}
	d.followed[s.ID] = s.Active.Digest
}

// changeWorking begins a copy, or takes one with the files online in its place.
func (d siteDisk) changeWorking(ctx context.Context, verb string) (out management.DiskAnswer, err error) {
	if !canWork(d.site) {
		return out, agent.Refusal("invalid")
	}
	if verb == management.DiskEdit {
		err = d.startWorking(ctx, d.site)
	} else {
		var done func()
		if done, err = d.holdFiles(ctx, holdFolder, d.site); err == nil {
			err = d.newWorking(ctx, d.site)
			done()
		}
	}
	if errors.Is(err, errFilesBusy) {
		err = &management.CheckRefusal{Code: "files_busy", Reason: holdWork}
	}
	if err != nil {
		return out, err
	}
	out.Event = "disk." + verb
	out.Value, err = d.followWorking(ctx, d.site)
	return out, err
}

// takeWorking makes checked files from the copy, as unpack does from a ZIP.
func (r *checkRun) takeWorking(ctx context.Context) error {
	if err := r.step("unpack"); err != nil {
		return err
	}
	limit, cancel := context.WithTimeout(ctx, unpackTime)
	defer cancel()
	free, err := r.m.shareFiles(r.site)
	if err != nil {
		return err
	}
	defer free()
	dir, err := r.m.host.openWorking(r.site)
	if errors.Is(err, os.ErrNotExist) {
		return agent.Refusal("folder_gone")
	} else if err != nil {
		return err
	}
	defer dir.Close()
	first, err := static.Walk(limit, dir, site.UploadRule, nil)
	if err != nil {
		return timed(limit, ctx, workingRefusal(err), unpackTime)
	}
	if err = fitsUpload(first); err != nil {
		return err
	}
	if err = roomFor(ctx, filepath.Dir(r.dir), first.Bytes+int64(len(first.Files))*fileCost); err != nil {
		return err
	}
	if err = r.room(ctx, first.Bytes); err != nil {
		return err
	}
	draft, err := tree.Begin(r.m.host.treeRoot())
	if err != nil {
		return err
	}
	defer func() { _ = draft.Discard() }()
	if _, err = dir.Seek(0, io.SeekStart); err != nil {
		return err
	}
	copied, err := static.Walk(limit, dir, site.UploadRule, func(name string, size int64, src io.Reader) error { return draft.File(name, false, size, src) })
	if err == nil && copied.Digest() != first.Digest() {
		err = static.ErrChanged
	}
	if err != nil {
		return timed(limit, ctx, workingRefusal(err), unpackTime)
	}
	r.rec.Size, r.rec.SHA256 = copied.Bytes, copied.Digest()
	v := &r.rec.View
	v.Files, v.Bytes, v.Packages = len(copied.Files), copied.Bytes, &management.Packages{State: "none"}
	r.notice("left_out", copied.LeftOut())
	base, err := r.m.host.workingRecord(r.site)
	if err != nil {
		return err
	}
	base, _ = base.from(r.site)
	if base.Release != r.site.Active.Digest && copied.Digest() != r.site.Active.Digest {
		r.notice("replaces_newer", []string{fmt.Sprintf("r%d", r.site.Revision)})
	}
	// The review counts for this version online, see checkRecord.changed.
	r.rec.Online = r.site.Active.Digest
	base.Checked = append(slices.DeleteFunc(base.Checked, func(d string) bool { return d == copied.Digest() }), copied.Digest())
	base.Checked = base.Checked[max(0, len(base.Checked)-checksKept):]
	if err = base.save(filepath.Dir(dir.Name())); err != nil {
		return err
	}
	return r.publish(ctx, draft)
}

func workingRefusal(err error) error {
	if errors.Is(err, static.ErrChanged) || errors.Is(err, os.ErrNotExist) {
		return errors.Join(&management.CheckRefusal{Code: "files_changing", Text: "a file changed while Keelstead read it; wait until every upload has ended, then try again"}, err)
	}
	if errors.Is(err, static.ErrTooLarge) {
		return errors.Join(checkRefusal(&archive.Refusal{Code: archive.TooLarge, Reason: archive.UnpackedBytes, Limit: tree.MaxBytes}), err)
	}
	return staticRefusal(err)
}

// fitsUpload applies the limits of a ZIP, so that a working copy never makes a
// version that could not be sent.
func fitsUpload(files static.Manifest) error {
	refuse := func(code, reason, entry string, limit, found int64) error {
		return checkRefusal(&archive.Refusal{Code: code, Reason: reason, Entry: archive.Shown(entry), Limit: limit, Found: found})
	}
	switch {
	case len(files.Files) == 0:
		return refuse(archive.Refused, archive.NoFiles, "", 0, 0)
	case files.Bytes > tree.MaxBytes:
		return refuse(archive.TooLarge, archive.UnpackedBytes, "", tree.MaxBytes, files.Bytes)
	}
	names := map[string]string{}
	for _, f := range files.Files {
		if tree.ValidName(f.Path) != nil {
			return refuse(archive.Refused, archive.UnsafeName, f.Path, 0, 0)
		}
		for name := f.Path; name != "."; name = filepath.Dir(name) {
			small := strings.ToLower(name)
			if other, ok := names[small]; ok && other != name {
				return refuse(archive.Refused, archive.Capitals, name, 0, 0)
			}
			names[small] = name
		}
	}
	if len(names) > tree.MaxFiles {
		return refuse(archive.TooLarge, archive.Files, "", tree.MaxFiles, int64(len(names)))
	}
	return nil
}
