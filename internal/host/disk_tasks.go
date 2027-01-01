// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sitefiles"
)

const (
	// maxDiskUploads and maxWorks are for the whole server.
	maxDiskUploads = 6
	maxWorks       = 20
	// diskIdle is how long an upload waits for its next piece.
	diskIdle = 10 * time.Minute
	// taskMemory is how long the page can still see how a task ended.
	taskMemory = time.Hour
	uploadFile = "file"
)

// siteDisks is what the agent remembers of the page Files while it runs. An
// upload or a copy that a stopped agent leaves behind is gone.
type siteDisks struct {
	mu      sync.Mutex
	tasks   []*diskTask
	holds   []*diskHold
	base    context.Context
	works   chan struct{}
	pending sync.WaitGroup
	sftp    sftpState
	wake    chan struct{} // See wakeSFTP.
	// followed has the version for which a working copy was looked at last.
	followed map[string]string
}

type diskHold struct{ site, reason string }

type diskTask struct {
	mu     sync.Mutex
	site   site.Site
	view   management.DiskTask
	shown  atomic.Pointer[management.DiskTask] // See show.
	last   time.Time
	stop   context.CancelFunc
	upload *diskUpload
}

type diskUpload struct {
	place        diskPlace
	folder, name string
	how, version string
	work         *os.File
	session      *sitefiles.Session
	pieces       int64
}

var allDisks sync.Map

func (m SiteManager) disks() *siteDisks {
	v, _ := allDisks.LoadOrStore(m.host.sites, &siteDisks{base: context.Background(), works: make(chan struct{}, 2), wake: make(chan struct{}, 1)})
	return v.(*siteDisks)
}

// The reasons why the files of a site cannot be changed now.
const (
	holdStaging = "staging"
	holdFolder  = "folder"
	holdRetire  = "retire"
	holdWork    = "work" // Another program.
)

// shareFiles lets a change of files begin, unless something needs them alone.
// Many changes can go on at once.
func (m SiteManager) shareFiles(s site.Site) (done func(), err error) {
	busy := &management.CheckRefusal{Code: "files_busy", Reason: holdWork}
	if r := m.disks().held(s.ID); r != "" {
		busy.Reason = r
		return nil, busy
	}
	f, err := m.host.siteHandle(s)
	if errors.Is(err, os.ErrNotExist) {
		return func() {}, nil // Without uploads there is no such folder.
	} else if err != nil {
		return nil, err
	}
	for try := 0; ; try++ {
		if err = unix.Flock(descriptor(f), unix.LOCK_SH|unix.LOCK_NB); err == nil {
			return func() { f.Close() }, nil
		}
		if try == 20 {
			f.Close()
			return nil, busy
		}
		time.Sleep(50 * time.Millisecond) // settleDisks needs only a moment.
	}
}

// holdTime is how long something waits for the last change to end.
var holdTime = 30 * time.Second

var errFilesBusy = errors.New("files of this site are still copied, packed or unpacked. Wait until that ends, or cancel it on the page Files")

// holdFiles keeps every change of files away. New ones are refused with the
// reason from now on, and those that go on have some time to end.
func (m SiteManager) holdFiles(ctx context.Context, reason string, sites ...site.Site) (_ func(), err error) {
	var undo []func()
	done := func() {
		for _, fn := range slices.Backward(undo) {
			fn()
		}
	}
	defer func() {
		if err != nil {
			done()
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, holdTime)
	defer cancel()
	d := m.disks()
	if reason != holdWork {
		undo = append(undo, m.wakeSFTP) // This runs last, when the files are free.
	}
	for _, s := range sites {
		h := &diskHold{s.ID, reason}
		d.mu.Lock()
		d.holds = append(d.holds, h)
		d.mu.Unlock()
		undo = append(undo, func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.holds = slices.DeleteFunc(d.holds, func(o *diskHold) bool { return o == h })
		})
		f, err := m.host.siteHandle(s)
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		undo = append(undo, func() { f.Close() })
		for unix.Flock(descriptor(f), unix.LOCK_EX|unix.LOCK_NB) != nil {
			select {
			case <-ctx.Done():
				return nil, errFilesBusy
			case <-time.After(50 * time.Millisecond):
			}
		}
		if reason != holdWork {
			if err = m.endSFTP(ctx, s); err != nil {
				return nil, err
			}
		}
	}
	return done, nil
}

func (d *siteDisks) held(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, h := range d.holds {
		if h.site == id {
			return h.reason
		}
	}
	return ""
}

// reason is for the page: why files cannot be changed now.
func (d *siteDisks) reason(l layout, s site.Site) string {
	if r := d.held(s.ID); r != "" {
		return r
	}
	f, err := l.siteHandle(s)
	if err != nil {
		return ""
	}
	defer f.Close()
	if unix.Flock(descriptor(f), unix.LOCK_SH|unix.LOCK_NB) != nil {
		return holdWork
	}
	return ""
}

func (d *siteDisks) find(site, id string) (*diskTask, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, t := range d.tasks {
		if t.site.ID == site && t.view.ID == id {
			return t, nil
		}
	}
	return nil, agent.Refusal("not_found")
}

func (d *siteDisks) has(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.ContainsFunc(d.tasks, func(t *diskTask) bool { return t.view.ID == id })
}

// show publishes the view after each change, so that nobody who only reads it
// waits for a piece that a slow disk holds up. The caller has the lock.
func (t *diskTask) show() {
	v := t.view
	t.shown.Store(&v)
}

func (t *diskTask) now() management.DiskTask { return *t.shown.Load() }

func (d *siteDisks) list(site string) management.DiskTaskList {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := management.DiskTaskList{Items: []management.DiskTask{}}
	for _, t := range slices.Backward(d.tasks) {
		if t.site.ID == site {
			out.Items = append(out.Items, t.now())
		}
	}
	return out
}

func (d *siteDisks) clear(site string) management.DiskTaskList {
	d.mu.Lock()
	d.tasks = slices.DeleteFunc(d.tasks, func(t *diskTask) bool { return t.site.ID == site && t.now().State != "running" })
	d.mu.Unlock()
	return d.list(site)
}

// add takes a new task, unless there are too many of its kind.
func (d *siteDisks) add(t *diskTask) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	uploads, works := 0, 0
	for _, o := range d.tasks {
		if o.now().State != "running" {
			continue
		}
		if o.upload != nil {
			uploads++
		} else {
			works++
		}
	}
	now, most := works, maxWorks
	if t.upload != nil {
		now, most = uploads, maxDiskUploads
	}
	if now >= most {
		return &management.CheckRefusal{Code: "task_limit", Limit: int64(most)}
	}
	t.last = time.Now()
	t.show()
	d.tasks = append(d.tasks, t)
	return nil
}

// stop cancels a task and answers when nothing of it is left.
func (d *siteDisks) stop(site, id string) (management.DiskTask, error) {
	t, err := d.find(site, id)
	if err != nil {
		return management.DiskTask{}, err
	}
	t.stop()
	return t.now(), nil
}

func (t *diskTask) end(state string, item *management.DiskItem, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.endLocked(state, item, err)
}

func (t *diskTask) endLocked(state string, item *management.DiskItem, err error) {
	if t.view.State != "running" {
		return
	}
	defer t.show()
	t.view.State, t.view.Item, t.last = state, item, time.Now()
	if err != nil {
		t.view.Refusal = &management.CheckRefusal{Code: "unavailable"}
		var known *management.CheckRefusal
		var code agent.Refusal
		if err = diskRefusal(err); errors.As(err, &known) {
			t.view.Refusal = known
		} else if errors.As(err, &code) {
			t.view.Refusal.Code = string(code)
		}
	}
}

// beginUpload checks what it can before the first piece is sent.
func (d siteDisk) beginUpload(ctx context.Context, in management.DiskInput) (none management.DiskTask, err error) {
	p, folder, err := d.writableAt(in.To)
	if err != nil {
		return none, err
	}
	limit := int64(management.MaxDiskFile)
	name, rel := in.Name, path.Join(folder, in.Name)
	if in.How == management.HowEdit {
		var at diskPlace
		if at, rel, err = d.writableAt(in.ID); err != nil {
			return none, err
		}
		if name = path.Base(rel); rel == "" || at.id(aboveOf(rel)) != in.To {
			return none, agent.Refusal("invalid")
		}
		limit = management.MaxDiskText
	} else if !management.DiskName(name) {
		return none, agent.Refusal("invalid")
	}
	if in.Size > limit {
		return none, &sitefiles.Refusal{Code: sitefiles.TooLarge, Reason: sitefiles.ManyBytes, Limit: limit, Found: in.Size}
	}
	dir, err := d.folderAt(p, folder)
	if err != nil {
		return none, err
	}
	defer dir.Close()
	old, err := sitefiles.Look(dir, name)
	switch code := sitefiles.CodeOf(err); {
	case err != nil && (code != sitefiles.NotFound || in.How == management.HowEdit):
		return none, err
	case err != nil:
	case in.How == management.HowNew:
		return none, &sitefiles.Refusal{Code: sitefiles.Exists, Name: []byte(name)}
	case in.How == management.HowEdit && old.Version != in.Version:
		return none, &sitefiles.Refusal{Code: sitefiles.Changed, Name: []byte(name)}
	}
	if room, err := freeRoom(ctx, filepath.Join(d.host.sites, d.site.ApplicationID, d.site.ID)); err != nil {
		return none, err
	} else if room < in.Size {
		return none, &sitefiles.Refusal{Code: sitefiles.DiskFull, Limit: room, Found: in.Size}
	}
	if in.How != management.HowEdit {
		// Saving a text goes on, because that can be what makes room.
		if err = d.siteRoom(ctx, d.site.ID, in.Size); err != nil {
			return none, err
		}
	}
	u := &diskUpload{place: p, folder: folder, name: name, how: in.How, version: in.Version}
	u.pieces = (in.Size + management.PieceSize - 1) / management.PieceSize
	t := &diskTask{site: d.site, upload: u, view: management.DiskTask{ID: uuid.NewString(), Kind: "upload", Name: shownName(name), State: "running", Bytes: in.Size, Folder: p.id(folder)}}
	t.stop = func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.endLocked("cancelled", nil, nil)
		t.dropUpload(d.host)
	}
	if err = d.disks().add(t); err != nil {
		return none, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if u.work, err = d.host.workFolder(d.site, t.view.ID); err == nil {
		err = t.writePiece(ctx, d.SiteManager, 0, nil)
	}
	if err != nil {
		t.endLocked("failed", nil, err)
		t.dropUpload(d.host)
		return none, err
	}
	return t.view, nil
}

// freeRoom is what files can take until only the reserve for backups is left.
// aboveOf is the folder of an entry inside its place, or empty for the top.
func aboveOf(rel string) string {
	if dir := path.Dir(rel); dir != "." {
		return dir
	}
	return ""
}

func freeRoom(ctx context.Context, dir string) (int64, error) {
	free, err := backup.Room(ctx, dir)
	return int64(min(free, 1<<62)), err
}

// dropUpload removes what was sent. The caller has the lock of the task.
func (t *diskTask) dropUpload(l layout) {
	u := t.upload
	if u.session != nil {
		u.session.Close()
		u.session = nil
	}
	if u.work != nil {
		u.work.Close()
		u.work = nil
		l.dropWork(t.site, t.view.ID)
	}
}

// writePiece keeps its helper for the next piece. If that one ended meanwhile,
// another goes on.
func (t *diskTask) writePiece(ctx context.Context, m SiteManager, at int64, data []byte) (err error) {
	u := t.upload
	for try := 0; ; try++ {
		if u.session == nil {
			place := sitefiles.Place{Dir: u.work, Owner: siteUser}
			if u.session, err = m.connectFiles(ctx, place, place); err != nil {
				return err
			}
		}
		if err = u.session.Write(ctx, uploadFile, at, data); sitefiles.CodeOf(err) != sitefiles.Stopped && ctx.Err() == nil {
			return err
		}
		u.session.Close()
		if u.session = nil; try == 1 || ctx.Err() != nil {
			return err
		}
	}
}

// ManagementDiskPiece takes the next piece of an upload. The last one can come
// again, because its answer can get lost.
func (m SiteManager) ManagementDiskPiece(ctx context.Context, id, task string, number int64, data []byte) (out management.DiskAnswer, err error) {
	defer func() { err = diskRefusal(err) }()
	t, err := m.disks().find(id, task)
	if err != nil {
		return out, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	u := t.upload
	if u == nil || t.view.State != "running" {
		return out, agent.Refusal("not_found")
	}
	at := number * management.PieceSize
	if number != t.view.Next && number != t.view.Next-1 || number >= u.pieces {
		return out, agent.Refusal("piece_order")
	}
	if int64(len(data)) != min(management.PieceSize, t.view.Bytes-at) {
		return out, agent.Refusal("wrong_size")
	}
	if u.how != management.HowEdit {
		// Something else may have filled the site since this upload began.
		if err = m.siteRoom(ctx, id, t.view.Bytes); err != nil {
			t.endLocked("failed", nil, err)
			t.dropUpload(m.host)
			return out, err
		}
	}
	if err = t.writePiece(ctx, m, at, data); err != nil {
		if sitefiles.CodeOf(err) == sitefiles.DiskFull {
			t.endLocked("failed", nil, err)
			t.dropUpload(m.host)
		}
		return out, err
	}
	t.last, t.view.Next, t.view.Done = time.Now(), number+1, at+int64(len(data))
	t.show()
	out.Value = t.view
	return out, nil
}

// finishUpload gives the file its name.
func (d siteDisk) finishUpload(ctx context.Context, id string) (none management.DiskTask, err error) {
	t, err := d.disks().find(d.site.ID, id)
	if err != nil {
		return none, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	u := t.upload
	if u != nil && t.view.State == "done" {
		return t.view, nil // The answer got lost.
	}
	if u == nil || t.view.State != "running" {
		return none, agent.Refusal("not_found")
	}
	if t.view.Next != u.pieces {
		return none, agent.Refusal("piece_order")
	}
	item, err := d.placeUpload(ctx, t)
	if err != nil {
		t.endLocked("failed", nil, err)
	} else {
		t.endLocked("done", &item, nil)
	}
	t.dropUpload(d.host)
	return t.view, err
}

func (d siteDisk) placeUpload(ctx context.Context, t *diskTask) (item management.DiskItem, err error) {
	u := t.upload
	if _, _, err = d.writableAt(u.place.id(u.folder)); err != nil {
		return item, err
	}
	place := sitefiles.Place{Dir: u.work, Owner: siteUser}
	if u.session == nil {
		if u.session, err = d.connectFiles(ctx, place, place); err != nil {
			return item, err
		}
	}
	if err = u.session.End(ctx, uploadFile); err != nil {
		return item, err
	}
	dir, err := d.folderAt(u.place, u.folder)
	if err != nil {
		return item, err
	}
	defer dir.Close()
	name := u.name
	switch u.how {
	case management.HowNew:
		err = moveNew(u.work, uploadFile, dir, name)
	case management.HowBoth:
		name, err = numbered(name, func(as string) error { return moveNew(u.work, uploadFile, dir, as) })
	default:
		reason := "replaced"
		if u.how == management.HowEdit {
			reason = "edited"
		}
		err = d.replaceFile(ctx, u.place, path.Join(u.folder, name), u.version, reason, u.work, uploadFile, func(mode uint32) error { return u.session.SetMode(ctx, uploadFile, mode) })
	}
	if err != nil {
		return item, err
	}
	e, err := sitefiles.Look(dir, name)
	return u.place.item(path.Join(u.folder, name), e), errors.Join(err, dir.Sync())
}

// workSource are the entries of one place that a task reads.
type workSource struct {
	place diskPlace
	sitefiles.Batch
}

type diskJob struct {
	verb, name string
	sources    []workSource
	to         diskPlace
	folder     string
}

// beginWork starts a copy or a ZIP that goes on without the page. It keeps the
// files of the site until its end.
func (d siteDisk) beginWork(ctx context.Context, verb string, in management.DiskInput, done func()) (none management.DiskTask, err error) {
	j := diskJob{verb: verb, name: in.Name}
	if verb == management.DiskExtract {
		var rel string
		if j.to, rel, err = d.writableAt(in.ID); err != nil {
			return none, err
		}
		base := path.Base(rel)
		if len(base) < 5 || !strings.EqualFold(path.Ext(base), ".zip") {
			return none, &sitefiles.Refusal{Code: sitefiles.BadArchive, Reason: sitefiles.BadFormat, Name: []byte(base)}
		}
		j.name, j.folder = base[:len(base)-4], aboveOf(rel)
		j.sources = []workSource{{j.to, sitefiles.Batch{Paths: []string{rel}}}}
	} else {
		if j.to, j.folder, err = d.writableAt(in.To); err != nil {
			return none, err
		}
		if verb == management.DiskCompress && (!management.DiskName(in.Name) || !strings.HasSuffix(in.Name, ".zip")) {
			return none, agent.Refusal("invalid")
		}
		if j.sources, err = d.sources(in.IDs); err != nil {
			return none, err
		}
	}
	dir, err := d.folderAt(j.to, j.folder)
	if err != nil {
		return none, err
	}
	dir.Close()
	base := d.disks().base
	work, cancel := context.WithCancel(base)
	first := j.sources[0].Paths[0]
	t := &diskTask{site: d.site, stop: cancel, view: management.DiskTask{ID: uuid.NewString(), Kind: verb, Name: shownName(cmp.Or(in.Name, path.Base(first))), State: "running", Folder: j.to.id(j.folder)}}
	if err = d.disks().add(t); err != nil {
		cancel()
		return none, err
	}
	d.disks().pending.Go(func() {
		defer done()
		defer cancel()
		item, skipped, err := d.runWork(work, t, j)
		d.host.dropWork(d.site, t.view.ID)
		t.mu.Lock()
		defer t.mu.Unlock()
		t.view.Skipped = skipped
		switch {
		case err == nil:
			t.view.Done = t.view.Bytes
			t.endLocked("done", &item, nil)
		case work.Err() != nil:
			t.endLocked("cancelled", nil, nil)
		default:
			t.endLocked("failed", nil, err)
		}
	})
	return t.now(), nil
}

// sources sorts entries by their place. Two with the same name get a number.
func (d siteDisk) sources(ids []string) (out []workSource, err error) {
	used := map[string]bool{}
	for _, id := range ids {
		p, rel, err := d.find(id)
		if err != nil {
			return nil, err
		}
		if rel == "" {
			return nil, agent.Refusal("read_only")
		}
		name, _ := numbered(path.Base(rel), func(as string) error {
			if used[as] {
				return &sitefiles.Refusal{Code: sitefiles.Exists}
			}
			used[as] = true
			return nil
		})
		i := slices.IndexFunc(out, func(s workSource) bool { return s.place.kind == p.kind && s.place.path == p.path })
		if i < 0 {
			i = len(out)
			out = append(out, workSource{place: p})
		}
		out[i].Paths, out[i].Names = append(out[i].Paths, rel), append(out[i].Names, name)
	}
	return out, nil
}

func (d siteDisk) runWork(ctx context.Context, t *diskTask, j diskJob) (item management.DiskItem, skipped int, err error) {
	disks := d.disks()
	select {
	case disks.works <- struct{}{}:
		defer func() { <-disks.works }()
	case <-ctx.Done():
		return item, 0, ctx.Err()
	}
	work, err := d.host.workFolder(d.site, t.view.ID)
	if err != nil {
		return item, 0, err
	}
	defer work.Close()
	before := int64(0)
	run := func(p diskPlace, from *os.File, b sitefiles.Batch, fn func(*sitefiles.Session, sitefiles.Batch) (sitefiles.Done, error)) error {
		room, err := freeRoom(ctx, work.Name())
		if err != nil {
			return err
		}
		b.Room = min(room, sitefiles.MaxBytes)
		b.Report = func(now, all int64) {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.view.Done, t.view.Bytes = before+now, before+all
			t.show()
		}
		var s *sitefiles.Session
		if from != nil {
			place := sitefiles.Place{Dir: from, Owner: siteUser}
			s, err = d.connectFiles(ctx, place, place)
		} else {
			s, err = d.session(ctx, p, work)
		}
		if err != nil {
			return err
		}
		defer s.Close()
		done, err := fn(s, b)
		before += done.Bytes
		skipped += done.Skipped
		return err
	}
	copyAll := func(s *sitefiles.Session, b sitefiles.Batch) (sitefiles.Done, error) { return s.Copy(ctx, b) }
	var made []string
	switch {
	case j.verb == management.DiskExtract:
		made = []string{j.name}
		err = run(j.sources[0].place, nil, j.sources[0].Batch, func(s *sitefiles.Session, b sitefiles.Batch) (sitefiles.Done, error) {
			return s.Unzip(ctx, b, b.Paths[0], j.name)
		})
	case j.verb == management.DiskCompress && len(j.sources) == 1:
		made = []string{j.name}
		err = run(j.sources[0].place, nil, j.sources[0].Batch, func(s *sitefiles.Session, b sitefiles.Batch) (sitefiles.Done, error) {
			return s.Zip(ctx, b, j.name)
		})
	default:
		for _, s := range j.sources {
			made = append(made, s.Names...)
			if err = run(s.place, nil, s.Batch, copyAll); err != nil {
				return item, skipped, err
			}
		}
		if j.verb == management.DiskCompress {
			// One helper sees one place, so what comes from several is first
			// copied together.
			zip := uuid.NewString() + ".zip"
			err = run(diskPlace{}, work, sitefiles.Batch{Paths: made, Names: made}, func(s *sitefiles.Session, b sitefiles.Batch) (sitefiles.Done, error) {
				return s.Zip(ctx, b, zip)
			})
			made = []string{zip}
		}
	}
	if err = errors.Join(err, ctx.Err(), diskCheckpoint("made")); err != nil {
		return item, skipped, err
	}
	dir, err := d.folderAt(j.to, j.folder)
	if err != nil {
		return item, skipped, err
	}
	defer dir.Close()
	for i, name := range made {
		want := name
		if j.verb == management.DiskCompress {
			want = j.name
		}
		as, err := numbered(want, func(as string) error { return moveNew(work, name, dir, as) })
		if err != nil {
			return item, skipped, err
		}
		if i == 0 {
			e, _ := sitefiles.Look(dir, as)
			item = j.to.item(path.Join(j.folder, as), e)
		}
	}
	return item, skipped, dir.Sync()
}

// serveDisks looks after the files of all sites for as long as the agent runs.
func (m SiteManager) serveDisks(ctx context.Context, tick <-chan time.Time) {
	d := m.disks()
	d.mu.Lock()
	d.base = ctx
	d.mu.Unlock()
	defer d.pending.Wait()
	m.settleDisks(ctx, time.Now())
	m.followAll(ctx)
	for n := 1; ; n++ {
		select {
		case <-ctx.Done():
			return
		case now := <-tick:
			d.forget(now)
			if n%60 == 0 {
				m.settleDisks(ctx, now)
			}
			m.followAll(ctx)
		}
	}
}

// forget ends uploads that nobody sends any more, and drops old tasks.
func (d *siteDisks) forget(now time.Time) {
	d.mu.Lock()
	var idle []*diskTask
	d.tasks = slices.DeleteFunc(d.tasks, func(t *diskTask) bool {
		if !t.mu.TryLock() {
			return false // It works right now.
		}
		defer t.mu.Unlock()
		if t.view.State == "running" {
			if t.upload != nil && now.Sub(t.last) > diskIdle {
				idle = append(idle, t)
			}
			return false
		}
		return now.Sub(t.last) > taskMemory
	})
	d.mu.Unlock()
	for _, t := range idle {
		t.stop()
	}
}

// changeable are the sites whose files somebody can change here.
func (m SiteManager) changeable(ctx context.Context) (sites []site.Site, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		if ready, err := db.ProtectionReady(); err != nil || !ready {
			return err
		}
		all, err := db.Sites()
		sites = slices.DeleteFunc(all, func(s site.Site) bool { return s.ServerID != h.ID || !s.Container() && !canWork(s) })
		return err
	})
	return
}

// followAll keeps the working copies that nobody changed at the version online.
func (m SiteManager) followAll(ctx context.Context) {
	sites, err := m.changeable(ctx)
	for _, s := range sites {
		if err == nil && ctx.Err() == nil && canWork(s) {
			m.followOnce(ctx, s)
		}
	}
}

// settleDisks does settleTrash for every site whose files nobody changes.
func (m SiteManager) settleDisks(ctx context.Context, now time.Time) {
	sites, err := m.changeable(ctx)
	if err != nil {
		return
	}
	defer m.wakeSFTP() // It may have waited in vain for one of them.
	for _, s := range sites {
		if ctx.Err() != nil {
			return
		}
		f, err := m.host.siteHandle(s)
		if err != nil {
			continue
		}
		err = unix.Flock(descriptor(f), unix.LOCK_EX|unix.LOCK_NB)
		for n := 0; err != nil && n < 40; n++ {
			time.Sleep(50 * time.Millisecond) // syncSFTP needs only a moment.
			err = unix.Flock(descriptor(f), unix.LOCK_EX|unix.LOCK_NB)
		}
		if err == nil {
			_ = m.settleTrash(ctx, s, now)
		}
		f.Close()
	}
}
